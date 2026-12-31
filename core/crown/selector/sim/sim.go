// Package sim drives a selector.Machine on a fake clock, for tests: servers answer the checks by a script, the network
// goes and comes, connections open and close, and every event and action goes to a journal. Nothing sleeps: the clock
// jumps to the next thing that happens.
package sim

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"ThroneCore/crown/selector"
)

// Reply is how a server answers one check, or one dial, at some moment.
type Reply struct {
	// OK: it answers, after Latency. A latency past the check's timeout is a failed check.
	OK      bool
	Latency time.Duration
	// Hang: it stays silent; the check fails at its timeout. Otherwise a failure is a refusal, at once.
	Hang bool
}

// Behavior is a server's reply to a check that starts at the time at, from the start of the simulation.
type Behavior func(at time.Duration) Reply

// Answers: the server answers every check after latency.
func Answers(latency time.Duration) Behavior {
	return func(time.Duration) Reply { return Reply{OK: true, Latency: latency} }
}

// Hangs: the server never answers.
func Hangs() Behavior { return func(time.Duration) Reply { return Reply{Hang: true} } }

// Refuses: the server fails every check at once.
func Refuses() Behavior { return func(time.Duration) Reply { return Reply{} } }

// Flaps: the server answers after latency and hangs by turns, check by check, starting with an answer.
func Flaps(latency time.Duration) Behavior {
	n := 0
	return func(time.Duration) Reply {
		n++
		if n%2 == 1 {
			return Reply{OK: true, Latency: latency}
		}
		return Reply{Hang: true}
	}
}

// Sequence: the server replies with replies, one per check, then as then.
func Sequence(then Behavior, replies ...Reply) Behavior {
	n := 0
	return func(at time.Duration) Reply {
		if n < len(replies) {
			n++
			return replies[n-1]
		}
		return then(at)
	}
}

// Phase is a behavior from From on.
type Phase struct {
	From time.Duration
	Then Behavior
}

// Phases: first, then each phase from its time on.
func Phases(first Behavior, phases ...Phase) Behavior {
	return func(at time.Duration) Reply {
		b := first
		for _, ph := range phases {
			if at >= ph.From {
				b = ph.Then
			}
		}
		return b(at)
	}
}

// Conn is a connection of a policy through a server.
type Conn struct {
	Policy, Server string
	Opened         time.Duration
	// Closed is when a CloseConns closed it; ClosedAt is valid only when Closed.
	Closed   bool
	ClosedAt time.Duration
	// UDP: a UDP flow. CloseConns and MoveUDP move it to the server for UDP instead of closing it; Moves are the times
	// it moved, From the servers it left.
	UDP   bool
	Moves []time.Duration
	From  []string
}

// Entry is one line of the journal.
type Entry struct {
	At time.Duration
	// Event or Action; State is a policy's state after the event, when it changed.
	Event  selector.Event
	Action selector.Action
	Policy string
	State  selector.State
}

func (e Entry) String() string {
	switch {
	case e.Action != nil:
		return fmt.Sprintf("%9.3fs   %s", e.At.Seconds(), e.Action)
	case e.Event != nil:
		return fmt.Sprintf("%9.3fs %s", e.At.Seconds(), eventText(e.Event))
	default:
		return fmt.Sprintf("%9.3fs   state %s: %s", e.At.Seconds(), e.Policy, e.State)
	}
}

func eventText(ev selector.Event) string {
	name := strings.TrimPrefix(fmt.Sprintf("%T", ev), "selector.")
	return fmt.Sprintf("%s %+v", name, ev)
}

type pending struct {
	at  time.Duration
	seq int
	run func()
}

// Sim is one simulation. Its zero time is Start.
type Sim struct {
	M       *selector.Machine
	Journal []Entry
	Conns   []*Conn

	start   time.Time
	now     time.Duration
	servers map[string]Behavior
	udp     map[string]Behavior
	// downloads are the replies of SetDownload; froze are the servers whose TCP traffic was reported silent.
	downloads map[string]Behavior
	froze     map[string]bool
	networkUp bool
	queue     []pending
	seq       int
	probes    map[selector.ProbeID]bool // the checks whose result is still to come
	states    map[string]selector.State
}

// FreezeFound is how long a download check takes to find that the data stopped.
const FreezeFound = 4 * time.Second

// Start is the wall time of the simulation's zero.
var Start = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

// New builds the machine of cfg over a copy of servers (a server without a behavior answers in 100 ms) and sends it
// its first Tick.
func New(cfg selector.Config, servers map[string]Behavior) (*Sim, error) {
	m, err := selector.New(cfg)
	if err != nil {
		return nil, err
	}
	if servers = maps.Clone(servers); servers == nil {
		servers = map[string]Behavior{}
	}
	s := &Sim{
		M: m, start: Start, servers: servers, udp: map[string]Behavior{}, networkUp: true,
		downloads: map[string]Behavior{}, froze: map[string]bool{},
		probes: map[selector.ProbeID]bool{}, states: map[string]selector.State{},
	}
	for _, p := range cfg.Policies {
		s.states[p.Tag] = selector.Start
	}
	s.handle(selector.Tick{})
	return s, nil
}

// Now is the simulation time.
func (s *Sim) Now() time.Duration { return s.now }

// Time is the wall time of the simulation time at.
func (s *Sim) Time(at time.Duration) time.Time { return s.start.Add(at) }

// At sends ev to the machine at the time at.
func (s *Sim) At(at time.Duration, ev selector.Event) {
	s.Do(at, func() { s.handle(ev) })
}

// Do runs f at the time at, after what is already queued for that time.
func (s *Sim) Do(at time.Duration, f func()) {
	s.seq++
	s.queue = append(s.queue, pending{at: max(at, s.now), seq: s.seq, run: f})
}

// SetBehavior changes how server answers from now on.
func (s *Sim) SetBehavior(server string, b Behavior) { s.servers[server] = b }

// SetUDP sets how the UDP of server answers the UDP checks from now on; without it the UDP answers in 50 ms.
func (s *Sim) SetUDP(server string, b Behavior) { s.udp[server] = b }

// SetDownload sets how a download through server goes from now on: Answers lets it through, Hangs freezes it, Refuses
// gives no verdict. Without it a download comes through in 50 ms until the traffic of server is reported silent
// (ConnStalled over TCP), and freezes from then on: the tests of a frozen server say no more than that.
func (s *Sim) SetDownload(server string, b Behavior) { s.downloads[server] = b }

// Downloads counts the download checks of server started in [from, to); "" counts every server.
func (s *Sim) Downloads(server string, from, to time.Duration) int {
	n := 0
	for _, e := range s.Journal {
		if a, ok := e.Action.(selector.CheckDownload); ok && (server == "" || a.Server == server) && e.At >= from && e.At < to {
			n++
		}
	}
	return n
}

// Blip: the physical network drops at from and comes back at to; the Crown core reports each lag later. While it is
// down, every check and dial fails at once.
func (s *Sim) Blip(from, to, lag time.Duration) {
	s.Do(from, func() { s.networkUp = false })
	s.At(from+lag, selector.NetworkLost{})
	s.Do(to, func() { s.networkUp = true })
	s.At(to+lag, selector.NetworkBack{})
}

// Run moves the clock to until, handling everything due on the way.
func (s *Sim) Run(until time.Duration) {
	for steps := 0; ; steps++ {
		if steps > 1_000_000 {
			panic("sim: the machine does not settle")
		}
		next, ok := s.next()
		if !ok || next > until {
			break
		}
		s.now = next
		if i := s.due(); i >= 0 {
			p := s.queue[i]
			s.queue = slices.Delete(s.queue, i, i+1)
			p.run()
			continue
		}
		s.handle(selector.Tick{})
	}
	s.now = max(s.now, until)
}

// next is the time of the next thing to happen.
func (s *Sim) next() (time.Duration, bool) {
	var at time.Duration
	ok := false
	for _, p := range s.queue {
		if !ok || p.at < at {
			at, ok = p.at, true
		}
	}
	if t, has := s.M.Next(); has {
		if d := t.Sub(s.start); !ok || d < at {
			at, ok = max(d, s.now), true
		}
	}
	return at, ok
}

// due is the index of the first queued thing due now, -1 for none.
func (s *Sim) due() int {
	best := -1
	for i, p := range s.queue {
		if p.at <= s.now && (best < 0 || cmp.Or(cmp.Compare(p.at, s.queue[best].at), cmp.Compare(p.seq, s.queue[best].seq)) < 0) {
			best = i
		}
	}
	return best
}

// handle sends ev to the machine now and carries out its actions.
func (s *Sim) handle(ev selector.Event) {
	if _, tick := ev.(selector.Tick); !tick {
		s.Journal = append(s.Journal, Entry{At: s.now, Event: ev})
	}
	if e, ok := ev.(selector.ConnStalled); ok && !e.UDP {
		s.froze[e.Server] = true
	}
	for _, a := range s.M.Handle(s.Time(s.now), ev) {
		s.Journal = append(s.Journal, Entry{At: s.now, Action: a})
		s.apply(a)
	}
	snap := s.M.Snapshot()
	for _, p := range snap.Policies {
		if s.states[p.Tag] != p.State {
			s.states[p.Tag] = p.State
			s.Journal = append(s.Journal, Entry{At: s.now, Policy: p.Tag, State: p.State})
		}
	}
}

func (s *Sim) apply(a selector.Action) {
	switch a := a.(type) {
	case selector.Probe:
		r := s.reply(a.Server)
		done := selector.ProbeDone{ID: a.ID, OK: r.OK && r.Latency <= a.Timeout, Latency: r.Latency}
		after := r.Latency
		if r.Hang || (r.OK && r.Latency > a.Timeout) {
			after, done.OK, done.Latency = a.Timeout, false, 0
		} else if !r.OK {
			after, done.Latency = time.Millisecond, 0
		}
		s.Do(s.now+after, func() {
			if _, live := s.probes[a.ID]; live {
				delete(s.probes, a.ID)
				s.handle(done)
			}
		})
		s.probes[a.ID] = true
	case selector.Cancel:
		delete(s.probes, a.ID)
	case selector.CloseConns:
		for _, c := range s.Conns {
			if c.Policy == a.Policy && c.Server == a.Server && !c.Closed {
				if !c.UDP || !s.move(c) {
					c.Closed, c.ClosedAt = true, s.now
				}
			}
		}
	case selector.MoveUDP:
		for _, c := range s.Conns {
			if c.UDP && c.Policy == a.Policy && c.Server == a.Server && !c.Closed {
				s.move(c)
			}
		}
	case selector.CheckUDP:
		r := s.udpReply(a.Server)
		done := selector.UDPChecked{Server: a.Server, Works: r.OK && r.Latency <= a.Timeout, Started: s.Time(s.now)}
		after := r.Latency
		if r.Hang || (r.OK && r.Latency > a.Timeout) {
			after, done.Works = a.Timeout, false
		} else if !r.OK {
			after = time.Millisecond
		}
		s.Do(s.now+after, func() { s.handle(done) })
	case selector.CheckDownload:
		done := selector.DownloadChecked{Server: a.Server, Started: s.Time(s.now)}
		after := 50 * time.Millisecond
		if b := s.downloads[a.Server]; !s.networkUp {
			after = time.Millisecond
		} else if b == nil {
			done.Found = selector.DownloadCame
			if s.froze[a.Server] {
				done.Found = selector.DownloadFroze
			}
		} else if r := b(s.now); r.Hang {
			done.Found, after = selector.DownloadFroze, FreezeFound
		} else if r.OK {
			done.Found, after = selector.DownloadCame, r.Latency
		}
		s.Do(s.now+after, func() { s.handle(done) })
	}
}

// move moves the UDP flow c to the server for UDP of its policy; false when that is its own server.
func (s *Sim) move(c *Conn) bool {
	to := s.M.ForUDP(c.Policy)
	if to == c.Server || to == "" {
		return false
	}
	c.From = append(c.From, c.Server)
	c.Moves = append(c.Moves, s.now)
	c.Server = to
	return true
}

func (s *Sim) udpReply(server string) Reply {
	if !s.networkUp {
		return Reply{}
	}
	if b := s.udp[server]; b != nil {
		return b(s.now)
	}
	return Reply{OK: true, Latency: 50 * time.Millisecond}
}

// UDPChecks counts the UDP checks of server started in [from, to); "" counts every server.
func (s *Sim) UDPChecks(server string, from, to time.Duration) int {
	n := 0
	for _, e := range s.Journal {
		if a, ok := e.Action.(selector.CheckUDP); ok && (server == "" || a.Server == server) && e.At >= from && e.At < to {
			n++
		}
	}
	return n
}

func (s *Sim) reply(server string) Reply {
	if !s.networkUp {
		return Reply{}
	}
	if b := s.servers[server]; b != nil {
		return b(s.now)
	}
	return Reply{OK: true, Latency: 100 * time.Millisecond}
}

// Open opens a connection of policy through its selected server, now.
func (s *Sim) Open(policy string) *Conn { return s.OpenOn(policy, s.M.Selected(policy)) }

// OpenOn opens a connection of policy through server, now: one a retry left on a backup.
func (s *Sim) OpenOn(policy, server string) *Conn {
	c := &Conn{Policy: policy, Server: server, Opened: s.now}
	s.Conns = append(s.Conns, c)
	return c
}

// OpenUDP opens a UDP flow of policy through its server for UDP, now.
func (s *Sim) OpenUDP(policy string) *Conn {
	c := &Conn{Policy: policy, Server: s.M.ForUDP(policy), Opened: s.now, UDP: true}
	s.Conns = append(s.Conns, c)
	return c
}

// Dial opens a connection of policy the way the core dials: through the selected server, and when that fails, through
// Machine.Fallback, the failure reported as DialFailed. It returns nil when no server took it.
func (s *Sim) Dial(policy string) *Conn {
	var tried []string
	server := s.M.Selected(policy)
	for server != "" {
		if r := s.reply(server); r.OK {
			c := &Conn{Policy: policy, Server: server, Opened: s.now}
			s.Conns = append(s.Conns, c)
			return c
		}
		s.handle(selector.DialFailed{Server: server, Started: s.Time(s.now)})
		tried = append(tried, server)
		server = s.M.Fallback(policy, tried...)
	}
	return nil
}

// Closed are the connections closed so far.
func (s *Sim) Closed() []*Conn {
	var list []*Conn
	for _, c := range s.Conns {
		if c.Closed {
			list = append(list, c)
		}
	}
	return list
}

// Selections are the Select actions of policy so far.
func (s *Sim) Selections(policy string) []selector.Select {
	var list []selector.Select
	for _, e := range s.Journal {
		if a, ok := e.Action.(selector.Select); ok && a.Policy == policy {
			list = append(list, a)
		}
	}
	return list
}

// Probes counts the checks started in [from, to).
func (s *Sim) Probes(from, to time.Duration) int {
	n := 0
	for _, e := range s.Journal {
		if _, ok := e.Action.(selector.Probe); ok && e.At >= from && e.At < to {
			n++
		}
	}
	return n
}

// Notifies are the Notify actions of policy so far.
func (s *Sim) Notifies(policy string) []selector.Notify {
	var list []selector.Notify
	for _, e := range s.Journal {
		if a, ok := e.Action.(selector.Notify); ok && a.Policy == policy {
			list = append(list, a)
		}
	}
	return list
}

// States are the states policy went through, with the times it entered them; the first is Start at 0.
func (s *Sim) States(policy string) []StateAt {
	list := []StateAt{{At: 0, State: selector.Start}}
	for _, e := range s.Journal {
		if e.Action == nil && e.Event == nil && e.Policy == policy {
			list = append(list, StateAt{At: e.At, State: e.State})
		}
	}
	return list
}

// StateAt is a state a policy entered at At.
type StateAt struct {
	At    time.Duration
	State selector.State
}

// Dump is the journal, a line per entry, for a failed test.
func (s *Sim) Dump() string {
	var b strings.Builder
	for _, e := range s.Journal {
		b.WriteString(e.String())
		b.WriteByte('\n')
	}
	return b.String()
}
