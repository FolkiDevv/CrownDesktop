package connection

import (
	"encoding/json"
	"log"
	"sync"
	"time"

	"ThroneCore/crown/selector/crownauto"
	"ThroneCore/crown/telemetry"
)

// Plan is what the client told of one Start in CrownPrepareStart (core/crown/api start.go).
type Plan struct {
	// Own are the outbounds of own servers by tag, with the name their subscription gave them; every other outbound is
	// foreign.
	Own map[string]string
	// ServerTag is the outbound the connection runs: its server, or the managed «Авто» selector.
	ServerTag string
	// Auto: ServerTag is a managed «Авто» selector; the server is the member it runs.
	Auto bool
	// Restart: this Start brings back the connection the Stop before it took down (an «Авто» rebuild, a change of the
	// settings); it is no new attempt and the session goes on.
	Restart bool
	// Rebuild is the trigger of the «Авто» rebuild this Start is, "" for none.
	Rebuild string
}

// Listen hears the events of the auto-selectors of the running core until stop (crownauto.Listen).
type Listen func(f func(crownauto.Event)) (stop func())

// The timings of a Tracker.
const (
	// RestartGrace is how long a stopped session waits for its Start of a restart before its session_end leaves.
	RestartGrace = 30 * time.Second
	// changedEvery bounds how often a new measurement alone asks the client to store the state again.
	changedEvery = time.Minute
	// SectionName is the section of this package in the telemetry state blob.
	SectionName = "connection"
)

type sessionState int

const (
	// running: the core of the session runs.
	running sessionState = iota
	// stopped: Stop took the core down; the session ends unless a Start of a restart comes within RestartGrace.
	stopped
	// restarting: the Start of a restart runs; it continues the session or, failed, ends it with start_failed.
	restarting
)

// attempt is a Start not connected yet.
type attempt struct {
	plan      Plan
	startedAt time.Time
}

// session is a connection from its first Connected until a Stop that no restart follows.
type session struct {
	plan        Plan
	startedAt   time.Time
	connectedAt time.Time
	state       sessionState
	stoppedAt   time.Time
	restarts    int
	reported    bool
	firstOK     *time.Timer
	end         *time.Timer
	// stopListen stops hearing the events of the «Авто» selector of the session's core; listener names the listener
	// that runs, so an event a stopped one still delivers (the core before a restart) is not heard.
	stopListen func()
	listener   *int
	// member is the member the «Авто» selector runs now, "" until an event of the core told it; works is what the
	// last check of each member found, for the counts of an exhausted pool.
	member string
	works  map[string]bool
}

// Tracker turns the Starts and Stops of the core, the «Авто» selector, the checks of the Network verdict and the
// delays measured into the connection events (Crown S/telemetry/ConnectionTelemetry.kt). Its methods never block on
// I/O and never fail into their caller; in a build without the telemetry backend they return at once.
type Tracker struct {
	now        func() time.Time
	emit       func(eventType string, fields any)
	configured func() bool
	enabled    func() bool
	changed    func()

	grace         time.Duration
	firstOKWindow time.Duration

	access      sync.Mutex
	attempt     *attempt
	session     *session
	latency     LatencyStore
	lastChanged time.Time
}

func newTracker(tm *telemetry.Telemetry) *Tracker {
	return &Tracker{
		now:           time.Now,
		emit:          tm.Emit,
		configured:    func() bool { return tm.Config().Configured() },
		enabled:       tm.Enabled,
		changed:       tm.Changed,
		grace:         RestartGrace,
		firstOKWindow: FirstOKWindowMs * time.Millisecond,
	}
}

var std = newTracker(telemetry.Std())

func init() {
	telemetry.RegisterSection(SectionName, telemetry.Section{Save: std.save, Load: std.load})
}

// Std is the process's tracker.
func Std() *Tracker { return std }

// Starting: Start began with plan; a Start while a session's core runs is refused and no attempt.
func (t *Tracker) Starting(plan Plan) {
	if !t.configured() {
		return
	}
	t.access.Lock()
	defer t.access.Unlock()
	if s := t.session; s != nil {
		switch s.state {
		case running, restarting:
			return
		case stopped:
			// A restart continues the session only within the grace after its Stop, also one restored from the state.
			if plan.Restart && !t.now().After(s.stoppedAt.Add(t.grace)) {
				stopTimer(s.end)
				s.state, s.plan = restarting, plan
				s.restarts++
				t.rebuildLocked(plan.Rebuild, s.works)
				// The new core's selector starts over: the member it runs is unknown until it tells.
				s.member, s.works = "", nil
				t.changedLocked(true)
				return
			}
			t.endLocked(s, EndUser, s.stoppedAt)
		}
	}
	t.rebuildLocked(plan.Rebuild, nil)
	t.attempt = &attempt{plan: plan, startedAt: t.now()}
}

// StartFailed: the Start failed with err. A failed restart ends its session with start_failed; a failed attempt is a
// connect_attempt of the err's kind.
func (t *Tracker) StartFailed(err error) {
	if !t.configured() {
		return
	}
	t.access.Lock()
	defer t.access.Unlock()
	if s := t.session; s != nil && s.state == restarting {
		t.endLocked(s, EndStartFailed, t.now())
		return
	}
	a := t.attempt
	if a == nil {
		return
	}
	t.attempt = nil
	server, auto := serverOf(a.plan, "")
	connectMs := t.now().Sub(a.startedAt).Milliseconds()
	t.emit(ConnectAttemptType, ConnectAttempt(false, &connectMs, nil, StartErrorKind(err), auto, server, false))
}

// Connected: the Start's core runs. listen hears the events of its auto-selectors, nil for none. The attempt is
// reported once a check succeeds, the first-check window is over or the session stops.
func (t *Tracker) Connected(listen Listen) {
	if !t.configured() {
		return
	}
	t.access.Lock()
	defer t.access.Unlock()
	now := t.now()
	if s := t.session; s != nil {
		if s.state == restarting {
			s.state = running
			t.listenLocked(s, listen)
		}
		return
	}
	a := t.attempt
	if a == nil {
		return
	}
	t.attempt = nil
	s := &session{plan: a.plan, startedAt: a.startedAt, connectedAt: now}
	t.session = s
	s.firstOK = time.AfterFunc(t.firstOKWindow, func() {
		t.access.Lock()
		defer t.access.Unlock()
		if t.session == s {
			t.reportLocked(s, nil)
		}
	})
	t.listenLocked(s, listen)
	t.closeDueLocked(now)
}

// Stopped: Stop takes the core down. The session waits RestartGrace for a Start of a restart, then ends as the
// user's; the client keeps the state meanwhile, so an exit within it ends the session in the next process.
func (t *Tracker) Stopped() {
	if !t.configured() {
		return
	}
	t.access.Lock()
	defer t.access.Unlock()
	t.attempt = nil
	s := t.session
	if s == nil || s.state == stopped {
		return
	}
	now := t.now()
	stopListening(s)
	if !s.reported {
		t.reportLocked(s, nil)
	}
	s.state, s.stoppedAt = stopped, now
	t.armEndLocked(s)
	t.closeDueLocked(now)
	t.changedLocked(true)
}

// Tested: a URL test of the running connection measured the outbound tag: ms the delay, or failed with errText. A
// success is the first good check; an own server's result counts for server_latency.
func (t *Tracker) Tested(tag string, ms int, errText string) {
	if !t.configured() {
		return
	}
	t.access.Lock()
	defer t.access.Unlock()
	s := t.session
	if s == nil || s.state != running {
		return
	}
	now := t.now()
	ok := errText == "" && ms >= 0
	if ok && !s.reported {
		t.reportLocked(s, &now)
	}
	member := tag
	if s.plan.Auto && tag == s.plan.ServerTag {
		// A test of the running «Авто» measures the member it runs now, unknown until an event of its core told it.
		member = s.member
	}
	name, own := s.plan.Own[member]
	if member == "" || !own {
		return
	}
	row := LatencyRow{Window: WindowStart(now.UnixMilli()), Server: name, Source: SourceCurrentConnection, Ms: -1}
	if ok {
		row.Ms = min(ms, maxMs)
	} else {
		row.ErrorKind = ProbeErrorKind(errText)
	}
	t.addLatencyLocked([]LatencyRow{row}, now)
}

// RegimeChanged: a check changed the Network verdict the traffic mode follows.
func (t *Tracker) RegimeChanged(from, to string) {
	if from == to || !t.configured() {
		return
	}
	t.emit(RegimeChangeType, RegimeChange(from, to))
}

// serverOf is the server of a connection of plan and whether it is «Авто»: for «Авто» the member it runs (foreign
// while it has none), else the server itself.
func serverOf(plan Plan, member string) (Server, bool) {
	tag := plan.ServerTag
	if plan.Auto {
		tag = member
	}
	if name, own := plan.Own[tag]; tag != "" && own {
		return OwnServer(name), plan.Auto
	}
	return Foreign, plan.Auto
}

// reportLocked queues the connect_attempt of the session once; okAt is its first good check, nil for none.
func (t *Tracker) reportLocked(s *session, okAt *time.Time) {
	if s.reported {
		return
	}
	s.reported = true
	stopTimer(s.firstOK)
	server, auto := serverOf(s.plan, s.member)
	connectMs := s.connectedAt.Sub(s.startedAt).Milliseconds()
	var okMs *int64
	if okAt != nil {
		ms := okAt.Sub(s.connectedAt).Milliseconds()
		okMs = FirstOK(0, &ms)
	}
	t.emit(ConnectAttemptType, ConnectAttempt(true, &connectMs, okMs, "", auto, server, false))
}

// endLocked ends the session at at for reason.
func (t *Tracker) endLocked(s *session, reason string, at time.Time) {
	stopTimer(s.end)
	stopListening(s)
	t.reportLocked(s, nil)
	restarts := s.restarts
	t.emit(SessionEndType, SessionEnd(int64(at.Sub(s.connectedAt)/time.Second), reason, &restarts))
	if t.session == s {
		t.session = nil
	}
	t.changedLocked(true)
}

func (t *Tracker) armEndLocked(s *session) {
	stopTimer(s.end)
	// A session restored from the state waits the whole grace too, so its end leaves after the client's SetDevice.
	s.end = time.AfterFunc(t.grace, func() {
		t.access.Lock()
		defer t.access.Unlock()
		if t.session == s && s.state == stopped {
			t.endLocked(s, EndUser, s.stoppedAt)
		}
	})
}

// rebuildLocked queues the auto_rebuild of trigger, "" for none; an exhausted pool takes its counts from what the
// last checks of the members found (works).
func (t *Tracker) rebuildLocked(trigger string, works map[string]bool) {
	if !RebuildTriggers[trigger] {
		return
	}
	var counts *RebuildCounts
	var hasNetwork *bool
	if trigger == RebuildExhausted {
		if works != nil {
			c := RebuildCounts{Probed: len(works)}
			for _, ok := range works {
				if ok {
					c.Alive++
					c.Qualified++
				}
			}
			counts = &c
		}
		// The client rebuilds an exhausted pool only while the network check finds internet (KeepForNoInternet).
		yes := true
		hasNetwork = &yes
	}
	t.emit(AutoRebuildType, AutoRebuild(trigger, counts, hasNetwork))
}

// listenLocked starts hearing the events of the session's «Авто» selector.
func (t *Tracker) listenLocked(s *session, listen Listen) {
	if !s.plan.Auto || listen == nil {
		return
	}
	stopListening(s)
	listener := new(int)
	s.listener = listener
	s.stopListen = listen(func(ev crownauto.Event) {
		t.access.Lock()
		defer t.access.Unlock()
		if s.listener == listener {
			t.hearLocked(s, ev)
		}
	})
}

func stopListening(s *session) {
	if s.stopListen != nil {
		s.stopListen()
		s.stopListen = nil
	}
	s.listener = nil
}

// switchReasons are the reasons of crown-auto-selector (selector.Reason) in the words of the contract's auto_switch
// (SwitchReasons), whose values the backend knows.
var switchReasons = map[string]string{
	"failover": "failover succeeded",
	"stalls":   "failover succeeded",
	"up":       "back to a higher priority",
	"failback": "back to a higher priority",
	"faster":   "faster member",
	"better":   "best available",
	"steadier": "best available",
	"known":    "best available",
}

// hear takes an event of the running «Авто» selector (Crown onAutoSample): the member it runs, a switch, a check of
// an own member for server_latency, and a working selection as the first good check.
func (t *Tracker) hear(s *session, ev crownauto.Event) {
	t.access.Lock()
	defer t.access.Unlock()
	t.hearLocked(s, ev)
}

func (t *Tracker) hearLocked(s *session, ev crownauto.Event) {
	if t.session != s || s.state != running || ev.Policy != s.plan.ServerTag {
		return
	}
	now := t.now()
	switch ev.Kind {
	case crownauto.EventSelected:
		s.member = ev.Server
		// The first selection of a core is no switch.
		if ev.From == "" || ev.From == ev.Server {
			return
		}
		from, _ := serverOf(Plan{Own: s.plan.Own, Auto: true}, ev.From)
		to, _ := serverOf(Plan{Own: s.plan.Own, Auto: true}, ev.Server)
		ms := int(ev.FromLatency / time.Millisecond)
		stats := &NodeStats{AvgMs: ms, MinMs: ms, MaxMs: ms, Failures: ev.FromFailures, DialFail: ev.FromDialFail}
		reason, known := switchReasons[ev.Reason]
		if !known {
			reason = ev.Reason
		}
		t.emit(AutoSwitchType, AutoSwitch(from, to, reason, stats))
	case crownauto.EventChecked:
		if s.works == nil {
			s.works = map[string]bool{}
		}
		s.works[ev.Server] = ev.OK
		if ev.Selected {
			s.member = ev.Server
			if ev.OK && !s.reported {
				t.reportLocked(s, &now)
			}
		}
		name, own := s.plan.Own[ev.Server]
		if !own {
			return
		}
		row := LatencyRow{Window: WindowStart(now.UnixMilli()), Server: name, Source: SourceAutoCore, Ms: -1}
		if ev.OK {
			row.Ms = min(max(int(ev.Latency/time.Millisecond), 0), maxMs)
		} else {
			row.ErrorKind = ProbeErrorKind(ev.Error)
		}
		t.addLatencyLocked([]LatencyRow{row}, now)
	}
}

// addLatencyLocked keeps rows while telemetry is on, after closing the windows that are over.
func (t *Tracker) addLatencyLocked(rows []LatencyRow, now time.Time) {
	if len(rows) == 0 || !t.enabled() {
		return
	}
	t.closeDueLocked(now)
	if t.latency.Add(rows) > 0 {
		t.changedLocked(false)
	}
}

// closeDueLocked turns the windows that are over at now into server_latency events.
func (t *Tracker) closeDueLocked(now time.Time) {
	if t.latency.Close(WindowStart(now.UnixMilli()), func(fields Fields) { t.emit(ServerLatencyType, fields) }) > 0 {
		t.changedLocked(true)
	}
}

// changedLocked asks the client to store the state again; a new measurement alone at most every changedEvery.
func (t *Tracker) changedLocked(force bool) {
	now := t.now()
	if !force && now.Sub(t.lastChanged) < changedEvery {
		return
	}
	t.lastChanged = now
	t.changed()
}

func stopTimer(timer *time.Timer) {
	if timer != nil {
		timer.Stop()
	}
}

// storedSection is the section of this package in the state blob: the windows not closed and a stopped session
// whose session_end has not left yet.
type storedSection struct {
	Latency []storedBucket `json:"latency,omitempty"`
	Pending *storedPending `json:"pending_end,omitempty"`
}

// maxRestarts bounds the restarts a stored session brings back, far over any real one.
const maxRestarts = 1 << 20

type storedPending struct {
	ConnectedT int64 `json:"connected_t"`
	StoppedT   int64 `json:"stopped_t"`
	Restarts   int   `json:"restarts"`
}

func (t *Tracker) save() (json.RawMessage, error) {
	t.access.Lock()
	section := storedSection{Latency: t.latency.save()}
	// A restart in flight that the process does not live through ends where the core stopped.
	if s := t.session; s != nil && s.state != running {
		section.Pending = &storedPending{ConnectedT: s.connectedAt.UnixMilli(), StoppedT: s.stoppedAt.UnixMilli(),
			Restarts: s.restarts}
	}
	t.access.Unlock()
	if section.Latency == nil && section.Pending == nil {
		return nil, nil
	}
	return json.Marshal(section)
}

// load takes the section of a stored blob, nil to start empty. A stopped session in it ends as the user's after
// RestartGrace, unless a Start of a restart within the grace of its Stop comes first.
func (t *Tracker) load(raw json.RawMessage) error {
	var section storedSection
	if len(raw) > 0 {
		if err := decodeStrict(raw, &section); err != nil {
			return err
		}
	}
	latency, err := loadLatency(section.Latency)
	if err != nil {
		return err
	}
	if p := section.Pending; p != nil && (p.ConnectedT <= 0 || p.StoppedT < p.ConnectedT || p.Restarts < 0 || p.Restarts > maxRestarts) {
		return errBadLatency
	}
	t.access.Lock()
	defer t.access.Unlock()
	t.latency = latency
	if p := section.Pending; p != nil && t.session == nil {
		connected := time.UnixMilli(p.ConnectedT)
		s := &session{
			startedAt: connected, connectedAt: connected, state: stopped, stoppedAt: time.UnixMilli(p.StoppedT),
			restarts: p.Restarts, reported: true,
		}
		t.session = s
		t.armEndLocked(s)
		log.Println("connection telemetry: the session the core before stopped ends unless it restarts")
	}
	return nil
}
