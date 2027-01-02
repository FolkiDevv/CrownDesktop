package selector

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// Strategy is how a policy orders the servers.
type Strategy uint8

const (
	// ByTier: the preferred tier first, the lower latency within a tier («по уровням»).
	ByTier Strategy = iota
	// ByLatency: the lower latency over all servers, tiers ignored («по задержке»).
	ByLatency
)

// PolicyConfig is one auto-selector over the shared health.
type PolicyConfig struct {
	// Tag names the policy in events and actions.
	Tag string
	// Tiers are the servers in the order of the config: tier 0 first. A server is in one tier of a policy; the first
	// listing wins.
	Tiers [][]string
	// Strategy orders the servers; ByLatency ignores the tiers.
	Strategy Strategy
	// Preferred is the tier that goes first (PreferTier); 0 keeps the order of Tiers.
	Preferred int
	// Selected is the selection to start with (the one saved by the last run); "" or a server outside Tiers means the
	// best by the order and the prior latencies.
	Selected string
}

// Config is a machine: the servers of its policies share one health.
type Config struct {
	Params   Params
	Policies []PolicyConfig
	// Latencies are the latencies from before (the last run), to order untested servers.
	Latencies map[string]time.Duration
	// Failed are the servers whose last check before the start failed, or gave no latency: the memory does not start with
	// them.
	Failed []string
	// Experience is what is remembered of the servers in this network, and Traits what each of them shares with others,
	// any words: its protocol, transport, host, address block (policy.unlike). Without an Experience the machine learns
	// nothing, and the traits do not count: it is «Авто» without the learning.
	Experience Experience
	Traits     map[string][]string
}

// class is how a check competes for the slots in flight.
type class uint8

const (
	background class = iota
	watch
	urgent
)

type probe struct {
	id      ProbeID
	server  *server
	started time.Time
	class   class
	timeout time.Duration // the deadline of the check (Machine.deadline)
	prev    time.Time     // lastProbe of the server before this check, restored when it is cancelled
	extra   bool          // policy.unlike asked for it: it gives its slot to the checks of the waves
}

// want is a check a part of the model asks for.
type want struct {
	server  *server
	class   class
	episode *episode // the wave the check belongs to, if any
	extra   bool     // policy.unlike
}

// Machine is the auto-select model of ADR 0013: the health of a set of servers and the policies over it. It has no
// clock and no network: the driver passes every event with its time to Handle and carries out the actions it returns,
// in order, and sends Tick at Next. It is not safe for concurrent use.
type Machine struct {
	p        Params
	servers  []*server
	byTag    map[string]*server
	policies []*policy
	byPolicy map[string]*policy
	probes   map[ProbeID]*probe
	lastID   ProbeID
	now      time.Time
	// down: the network is unavailable. upAt is when it last became available (or changed): a bad result of a check
	// that started before then says nothing about the server.
	down bool
	upAt time.Time
	// starts are the times of the checks started within the last minute, for Params.SilentChecksPerMinute; capped:
	// the cap held a check back in the last plan.
	starts []time.Time
	capped bool
	// unanswered: nothing answered since the device came to this network.
	unanswered bool
	// slowedAt is the last time a server confirmed that the network grew slower (server.slowedAt).
	slowedAt time.Time
	out      []Action

	experience Experience
	// learnedAt and weighedAt are the last learn and weigh; both are zero before the first event. first: the machine is
	// in the network it started in, and has not lost it since.
	learnedAt, weighedAt time.Time
	// arrivedAt is when the device came to this network, or this network came back.
	arrivedAt time.Time
	first     bool
	// departures wait for blame. frozeAt is when the network itself last froze the traffic (stallsToo).
	departures []departure
	frozeAt    time.Time
	// traits is how many different traits the servers have (server.traits).
	traits int
	// failedLast are the servers of Config.Failed.
	failedLast []*server
}

// New builds a machine in «Старт». Send it an event (Tick) at once: the first actions check the selected servers and
// their backups. It fails on a config without policies or servers, with an empty tag, or with a policy tag twice.
func New(cfg Config) (*Machine, error) {
	m := &Machine{
		unanswered: true,
		p:          cfg.Params.withDefaults(),
		byTag:      map[string]*server{},
		byPolicy:   map[string]*policy{},
		probes:     map[ProbeID]*probe{},

		experience: cfg.Experience,
	}
	traits := map[string]int{}
	for _, pc := range cfg.Policies {
		if pc.Tag == "" {
			return nil, fmt.Errorf("selector: a policy without a tag")
		}
		if _, twice := m.byPolicy[pc.Tag]; twice {
			return nil, fmt.Errorf("selector: policy %q twice", pc.Tag)
		}
		p := &policy{m: m, tag: pc.Tag, latency: pc.Strategy == ByLatency, tierOf: map[*server]int{}}
		for i, tier := range pc.Tiers {
			p.tiers = append(p.tiers, nil)
			for _, tag := range tier {
				if tag == "" {
					return nil, fmt.Errorf("selector: policy %q has a server without a tag", pc.Tag)
				}
				s := m.byTag[tag]
				if s == nil {
					s = &server{tag: tag, index: len(m.servers), latency: cfg.Latencies[tag], given: cfg.Latencies[tag] > 0}
					if m.experience != nil {
						for _, trait := range cfg.Traits[tag] {
							id, seen := traits[trait]
							if !seen {
								id = len(traits)
								traits[trait] = id
							}
							if !slices.Contains(s.traits, id) {
								s.traits = append(s.traits, id)
							}
						}
					}
					m.servers = append(m.servers, s)
					m.byTag[tag] = s
				}
				if _, listed := p.tierOf[s]; listed {
					continue
				}
				p.tierOf[s] = i
				p.tiers[i] = append(p.tiers[i], s)
				p.members = append(p.members, s)
			}
		}
		if len(p.members) == 0 {
			return nil, fmt.Errorf("selector: policy %q has no servers", pc.Tag)
		}
		if pc.Preferred > 0 && pc.Preferred < len(p.tiers) {
			p.preferred = pc.Preferred
		}
		p.selected = m.byTag[pc.Selected]
		if _, member := p.tierOf[p.selected]; !member {
			p.selected = p.best(p.members, func(*server) bool { return true }, p.order)
		}
		p.start()
		p.udpTarget = p.selected
		m.policies = append(m.policies, p)
		m.byPolicy[p.tag] = p
	}
	if len(m.policies) == 0 {
		return nil, fmt.Errorf("selector: no policies")
	}
	m.traits = len(traits)
	for _, tag := range cfg.Failed {
		if s := m.byTag[tag]; s != nil && s.latency == 0 {
			m.failedLast = append(m.failedLast, s)
		}
	}
	return m, nil
}

// Handle applies ev at now and returns the actions to carry out. Time never goes back: an earlier now counts as the
// last one.
func (m *Machine) Handle(now time.Time, ev Event) []Action {
	if now.After(m.now) {
		m.now = now
	}
	m.out = nil
	switch ev.(type) {
	case NetworkChanged, Woke, Returned:
		// The experience is of the new network already, and the time since the last step was in the old one. As the first
		// event it is the arrival (below).
	case Placed:
		if m.learnedAt.IsZero() {
			m.first = true // nothing answered yet, so it is the arrival too
		}
	default:
		if m.learnedAt.IsZero() {
			m.arrive(true)
		}
		m.learn()
	}
	switch e := ev.(type) {
	case ProbeDone:
		if pr := m.probes[e.ID]; pr != nil {
			m.finish(pr)
			if !e.OK {
				m.failed(pr, !m.now.Before(pr.started.Add(pr.timeout)))
				break
			}
			m.record(pr.server, result{good: true, latency: e.Latency, took: m.now.Sub(pr.started), started: pr.started})
		}
	case DialFailed:
		if s := m.byTag[e.Server]; s != nil {
			// A timed-out dial whose start is unknown cannot be placed against the proof: it confirms nothing.
			m.record(s, result{started: m.started(e.Started), sure: !e.TimedOut, missed: e.TimedOut && !e.Started.IsZero()})
		}
	case ConnAnswered:
		if s := m.byTag[e.Server]; s != nil {
			// An answer to what was sent while there was no network, before it came back or changed, or no later than the
			// last bad result of the server may have come from before them: it says nothing.
			sent := m.started(e.Sent)
			if !m.countsBad(sent) || (!s.lastBad.IsZero() && !sent.After(s.lastBad)) {
				break
			}
			at := m.started(e.At)
			if at.After(m.now) {
				at = m.now
			}
			if at.After(s.lastTraffic) {
				s.lastTraffic = at
			}
			m.helps(s, sent, at)
			lastGood := s.lastGood
			m.record(s, result{good: true, started: sent})
			// The result is from when the answer came, not from when the driver reported it (up to a scan later): the
			// last answer before a hang must not look newer than the silence that followed it (ConnStalled).
			s.lastGood = later(lastGood, at)
		}
	case ConnStalled:
		// Traffic of a failed server that was silent already when its checks began to fail, while the failure is not sure
		// yet: the server is checked now, with the whole ProbeTimeout of a failed one, instead of after its pause. A hung
		// server is sure then, and its connections close; a healthy one answers (a long upload, a UDP flow into a dead
		// address also go silent). A sure failure is not checked again for it, nor one whose attempt with the whole time
		// already missed in it (missedAt): the rounds of a whole outage keep the cap.
		if s := m.byTag[e.Server]; s != nil && m.silentBeforeFailure(s, m.started(e.Since)) {
			s.stalled = true
		}
		// A failed server whose failure is sure waits for its pause (the block above checks one that is not sure). A
		// result after the silence began says what the check would. The silence is kept for the failure that may follow
		// (silentSince).
		if s := m.byTag[e.Server]; s != nil && !m.down && s.state != Down {
			since := m.started(e.Since)
			if !s.lastGood.After(since) && !s.lastBad.After(since) {
				s.stalled = true
			}
			if !s.lastGood.After(since) && (s.silentSince.IsZero() || since.Before(s.silentSince)) {
				s.silentSince = since
			}
			if e.UDP {
				s.udpStallAt = m.now
				if !s.udpAt.After(since) {
					s.udpWanted = true
				}
			}
			if !e.Since.IsZero() && m.countsBad(since) && (s.state == Working || s.state == Recovering) {
				m.trafficStalled(s, since, e)
			}
		}
	case ConnRetried:
		if s := m.byTag[e.Server]; s != nil {
			s.suspicion.silence(m.now, e.Brought)
			m.suspect(s, true)
		}
	case SiteSilent:
		m.siteSilent(e)
	case SiteChecked:
		m.siteChecked(e)
	case DownloadChecked:
		if s := m.byTag[e.Server]; s != nil {
			m.downloadChecked(s, e.Found, e.Started)
		}
	case UDPChecked:
		if s := m.byTag[e.Server]; s != nil {
			m.udpChecked(s, e.Works, m.started(e.Started))
		}
	case NetworkLost:
		m.cancelAll()
		m.forgive()
		m.down = true
		for _, p := range m.policies {
			p.ep, p.held = nil, nil
		}
		// The Crown core reports the loss late: the bad results of the moments before it are the network's.
		for _, s := range m.servers {
			s.tcpStalls, s.udpStalls, s.suspicion = stallHistory{}, stallHistory{}, suspicion{}
			if from := s.state; s.takeBack(m.now, m.p.LossWindow) && s.state != from {
				m.changed(s)
			}
		}
	case NetworkBack:
		m.learnedAt, m.arrivedAt, m.first = m.now, m.now, false // also when a Recheck has ended the loss before
		m.arrived()
		if m.down {
			m.down = false
			m.upAt = m.now
			for _, p := range m.policies {
				p.start()
			}
		}
	case NetworkChanged, Woke, Returned:
		m.startOver()
		m.arrived()
		m.forgive()
		m.arrive(false)
	case Placed:
		for _, p := range m.policies {
			p.forget() // the one before
		}
		switch {
		case m.down:
		case m.unanswered:
			// Nothing answered here yet: it is as good as an arrival, and what failed may have failed for want of the
			// address that came.
			m.startOver()
			m.arrived()
			m.arrive(m.first)
		case m.now.Sub(m.arrivedAt) <= placedWithin:
			// The servers answer sooner than the driver looks at the name again. The selection is the one the device came
			// with: it works here, which is not yet a reason to prefer it. Later the checks know better than the memory.
			// A better name may follow this one (the driver looks for it for as long).
			m.recall()
			m.arrivedAt = m.now
		}
		m.weighedAt = time.Time{}
	case Recheck:
		if m.down || !m.quiet() {
			m.startOver()
			break
		}
		for _, p := range m.policies {
			p.silentAt = m.now
		}
	case PreferTier:
		if p := m.byPolicy[e.Policy]; p != nil {
			p.prefer(e.Tier)
		}
	}
	m.expire()
	m.settle()
	return m.out
}

// arrived: the device came to a network, or its network came back: nothing answered or failed here yet, and what froze
// did so before.
func (m *Machine) arrived() {
	m.unanswered = true
	for _, p := range m.policies {
		p.frozen = nil
	}
	for _, s := range m.servers {
		s.failedHere, s.frozeHere = false, false
	}
}

// startOver: a new network, every server untested.
func (m *Machine) startOver() {
	m.cancelAll()
	m.down = false
	m.upAt = m.now
	for _, s := range m.servers {
		s.reset(m.now)
	}
	for _, p := range m.policies {
		p.pending, p.udpPending = nil, nil
		p.start()
	}
}

// Next is when the machine wants a Tick; ok is false when it waits for events only.
func (m *Machine) Next() (at time.Time, ok bool) {
	consider := func(t time.Time) {
		if t.After(m.now) && (!ok || t.Before(at)) {
			at, ok = t, true
		}
	}
	for _, pr := range m.probes {
		consider(pr.started.Add(pr.timeout + probeGrace))
	}
	for _, s := range m.servers {
		if !s.udpCheck.IsZero() {
			consider(s.udpCheck.Add(m.p.UDPTimeout + probeGrace))
		}
		if c := s.suspicion; !c.check.IsZero() {
			consider(c.check.Add(m.p.DownloadTimeout + probeGrace))
		} else if !c.at.IsZero() {
			consider(c.due())
		}
	}
	if m.down {
		return at, ok
	}
	retry := m.udpRetry()
	for _, s := range m.servers {
		if due, has := m.udpDue(s, retry); has {
			consider(due)
		}
	}
	for _, p := range m.policies {
		if !p.udpRetryAt.IsZero() && len(p.udpRetry()) > 0 {
			consider(p.udpRetryAt)
		}
	}
	if m.capped && len(m.starts) > 0 {
		consider(m.starts[0].Add(time.Minute))
	}
	for _, s := range m.servers {
		if due, has := m.backgroundDue(s); has {
			consider(due)
		}
	}
	for _, p := range m.policies {
		p.timers(consider)
		if p.site.host != "" {
			consider(p.site.due())
		}
	}
	return at, ok
}

// Selected is the server the policy sends new connections through; "" for an unknown policy.
func (m *Machine) Selected(policy string) string {
	if p := m.byPolicy[policy]; p != nil {
		return p.selected.tag
	}
	return ""
}

// Fallback is the server to retry a failed dial of policy through: the best one, not in exclude, that works, recovers
// or is untested; "" when there is none.
func (m *Machine) Fallback(policy string, exclude ...string) string {
	p := m.byPolicy[policy]
	if p == nil {
		return ""
	}
	s := p.best(p.members, func(s *server) bool {
		return !slices.Contains(exclude, s.tag) && (s.state == Working || s.state == Recovering || s.state == Untested)
	}, p.choiceOrder)
	if s == nil {
		return ""
	}
	return s.tag
}

// ForUDP is the server a new UDP flow of policy goes through: the selected one while its UDP is not known broken;
// otherwise the best working or recovering server whose UDP works, then one whose UDP is not checked yet; the selected
// one when there is none.
func (m *Machine) ForUDP(policy string) string {
	if p := m.byPolicy[policy]; p != nil {
		return p.udpTarget.tag
	}
	return ""
}

// record applies a result to s. While the network is unavailable, and for checks that started before it came back, bad
// results do not count.
func (m *Machine) record(s *server, r result) {
	if !r.good && !m.countsBad(r.started) {
		return
	}
	if !r.good && !r.started.Before(s.changedAt) {
		s.failedHere = true
		s.remember(m.now, m.p.LossWindow)
	}
	if r.good {
		m.unanswered = false
	}
	from := s.record(&m.p, m.now, r)
	if s.state != from {
		m.changed(s)
	}
	// A Recheck forgets the failure of a server, and one answer is then enough for it to work, but not to have recovered.
	if s.state == Working && (from == Doubtful || from == Recovering || !m.now.Before(s.changedAt.Add(m.p.Settle))) {
		s.failedHere = false
	}
	if !r.good && s.lastBad.Equal(m.now) { // it counted
		m.acquit(s)
	}
	// A server whose traffic went silent before it failed is checked now, as a ConnStalled after the failure would have
	// it: traffic that answered until the hang put its watch off, so the silence was reported first (#222).
	if !r.good && !s.silentSince.IsZero() && m.silentBeforeFailure(s, s.silentSince) {
		s.stalled = true
	}
	if s.slowedAt.After(m.slowedAt) {
		m.slowedAt = s.slowedAt
	}
	// A check that answered shows the path worked when it started: the proof for the misses of the failed servers.
	if r.good && r.took > 0 {
		for _, x := range m.servers {
			if x != s {
				x.answered(r.started, m.now)
			}
		}
	}
}

// udpChecked applies the result of a UDP check of s that started at started. A check from before the network came
// back or changed says nothing, and a failed one says nothing new after a later check found the UDP working.
func (m *Machine) udpChecked(s *server, works bool, started time.Time) {
	if !s.udpCheck.IsZero() && !started.Before(s.udpCheck) {
		s.udpCheck = time.Time{}
	}
	if started.Before(m.upAt) || (!s.udpStalls.avoidAt.IsZero() && !started.After(s.udpStalls.avoidAt)) {
		return
	}
	if works {
		s.udp = UDPWorks
		s.udpGood = later(s.udpGood, started)
		return
	}
	if m.down || started.Before(s.udpGood) {
		return
	}
	m.udpBroken(s)
}

func (m *Machine) udpBroken(s *server) {
	// Every failed check, not only the first, moves the UDP flows still on s: a flow may have come back to it while it
	// was the only choice (a failover of another server).
	s.udp = UDPBroken
	for _, p := range m.policies {
		if _, member := p.tierOf[s]; member {
			p.udpBroke(s)
		}
	}
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// changed tells the policies over s that its state changed.
func (m *Machine) changed(s *server) {
	for _, p := range m.policies {
		if _, member := p.tierOf[s]; member {
			p.changed(s)
		}
	}
}

// silentBeforeFailure reports whether s failed, with the failure not sure yet and no attempt with the whole time missed
// in it, while its traffic had been silent since since: it is to be checked now, with the whole time of a failed
// server (ConnStalled).
func (m *Machine) silentBeforeFailure(s *server, since time.Time) bool {
	return !m.down && s.state == Down && s.sureAt.Before(s.failedAt) && s.missedAt.IsZero() && !since.After(s.failedAt)
}

func (m *Machine) countsBad(started time.Time) bool {
	return !m.down && !started.Before(m.upAt)
}

func (m *Machine) started(t time.Time) time.Time {
	if t.IsZero() {
		return m.now
	}
	return t
}

// expire counts the checks silent past their timeout as failed.
func (m *Machine) expire() {
	var late []*probe
	for _, pr := range m.probes {
		if !m.now.Before(pr.started.Add(pr.timeout + probeGrace)) {
			late = append(late, pr)
		}
	}
	slices.SortFunc(late, func(a, b *probe) int { return cmp.Compare(a.id, b.id) })
	for _, pr := range late {
		m.finish(pr)
		m.emit(Cancel{ID: pr.id})
		m.failed(pr, true)
	}
	// A UDP check is to be reported within its timeout: one silent past it is lost, and found nothing.
	for _, s := range m.servers {
		if !s.udpCheck.IsZero() && !m.now.Before(s.udpCheck.Add(m.p.UDPTimeout+probeGrace)) {
			s.udpCheck = time.Time{}
		}
		if c := s.suspicion.check; !c.IsZero() && !m.now.Before(c.Add(m.p.DownloadTimeout+probeGrace)) {
			m.downloadChecked(s, DownloadUnknown, c)
		}
	}
}

// udpDue is when the UDP of s is to be checked, and whether it is to be: at once after a silent UDP flow or while the
// server for UDP of a policy has an unknown UDP; every UDPInterval for the server for UDP of a policy, and for a selected
// server whose UDP is broken. A stalled stream also gets a check while TCP is being confirmed: otherwise
// missing a watch just before the stall delays UDP until the full TCP failure is proven.
func (m *Machine) udpDue(s *server, retry map[*server][]*policy) (time.Time, bool) {
	if !s.udpCheck.IsZero() {
		return time.Time{}, false
	}
	if s.state != Working && s.state != Recovering && !(s.state == Doubtful && s.udpWanted) {
		return time.Time{}, false
	}
	if s.udpWanted {
		return m.now, true
	}
	due, has := time.Time{}, false
	at := func(t time.Time) {
		if !has || t.Before(due) {
			due, has = t, true
		}
	}
	if s.watchUDP {
		if s.udp == UDPUnknown {
			return m.now, true
		}
		interval := m.p.UDPInterval
		if s.udp == UDPBroken && s.udpStalls.evictions > 1 {
			interval = s.udpStalls.avoidFor(m.p.UDPInterval)
		}
		at(s.udpAt.Add(interval))
	}
	// UDP flows wait on a broken server with nowhere to go: the best backups found broken before are checked again
	// sooner, since their UDP may be back (a broken flag is not checked again otherwise).
	if len(retry[s]) > 0 {
		at(s.udpAt.Add(m.p.UDPRecheck))
	}
	return due, has
}

// udpRetry are the servers of the policies' policy.udpRetry whose round is due (one round of WaveSize checks per
// UDPRecheck), taken once before the checks start: a check moves its server to the end of the list, and the next one
// must not take its place in the same pass.
func (m *Machine) udpRetry() map[*server][]*policy {
	var retry map[*server][]*policy
	for _, p := range m.policies {
		if m.now.Before(p.udpRetryAt) {
			continue
		}
		for _, s := range p.udpRetry() {
			if retry == nil {
				retry = make(map[*server][]*policy)
			}
			retry[s] = append(retry[s], p)
		}
	}
	return retry
}

// planUDP starts the UDP checks that are due.
func (m *Machine) planUDP() {
	retry := m.udpRetry()
	for _, s := range m.servers {
		if due, has := m.udpDue(s, retry); has && !m.now.Before(due) {
			s.udpCheck, s.udpAt, s.udpWanted = m.now, m.now, false
			m.emit(CheckUDP{Server: s.tag, Timeout: m.p.UDPTimeout})
			for _, p := range retry[s] {
				p.udpRetryAt = m.now.Add(m.p.UDPRecheck)
			}
		}
	}
}

// failed records a check of pr that failed; timedOut: it did not answer within its deadline. A doubtful server that
// missed a deadline of its own is not failed by it unless another server answered quickly since the doubt: with no
// such proof the whole network may only have grown slower, so the server is checked once more with the whole
// ProbeTimeout.
func (m *Machine) failed(pr *probe, timedOut bool) {
	s := pr.server
	if timedOut && s.state == Doubtful && pr.timeout < m.p.ProbeTimeout && !m.quickSince(s, s.failedAt) {
		s.slow = true
		return
	}
	m.record(s, result{started: pr.started, sure: !timedOut, missed: timedOut && pr.timeout >= m.p.ProbeTimeout})
}

// quickSince reports whether a server other than s answered a check quickly after t.
func (m *Machine) quickSince(s *server, t time.Time) bool {
	for _, x := range m.servers {
		if x != s && x.lastQuick.After(t) {
			return true
		}
	}
	return false
}

// settle lets the policies react until nothing changes, then starts the checks they and the health want.
func (m *Machine) settle() {
	for range 8 {
		changed := false
		for _, p := range m.policies {
			if p.evaluate() {
				changed = true
			}
		}
		if !changed && !m.remind() {
			break
		}
	}
	// Choosing a UDP backup can scan the whole group. Do it once for both the checks and Next,
	// after any TCP selection changes, instead of repeating it for each server in udpDue.
	for _, s := range m.servers {
		s.watchUDP = false
	}
	for _, p := range m.policies {
		p.udpTarget = p.forUDP()
		p.udpTarget.watchUDP = true
		p.selected.watchUDP = true
		if !m.down {
			p.flushUDP()
		}
		p.watchTiers()
	}
	m.blame()
	m.weigh()
	m.plan()
}

// plan starts the checks: urgent first, then the watch, then the background, within the slots. An urgent check that
// finds no slot takes one from a background check in flight.
func (m *Machine) plan() {
	m.capped = false
	if m.down {
		return
	}
	var wants []want
	for _, s := range m.servers {
		// A check that started before the doubt cannot confirm the failure: the check again must not wait for it.
		if s.state == Doubtful && s.probe != nil && s.probe.started.Before(s.changedAt) {
			m.cancel(s.probe)
		}
		switch {
		case s.stalled:
			wants = append(wants, want{server: s, class: urgent})
			// Nobody seeks a server when the memory has moved the selection (ReasonKnown), so no wave brings the proof. A check
			// later than the one of s would be none.
			if s.state == Down && s.proofAt.IsZero() && s.probe == nil {
				for _, p := range m.policies {
					if x := p.witness(s); x != nil {
						wants = append(wants, want{server: x, class: urgent})
					}
				}
			}
		case (s.state == Untested || s.state == Doubtful) && m.selectedByAny(s):
			wants = append(wants, want{server: s, class: urgent})
		}
	}
	for _, p := range m.policies {
		wants = p.plan(wants)
	}
	quiet := m.quiet()
	var due []*server
	for _, s := range m.servers {
		if at, has := m.backgroundDue(s); has && !m.now.Before(at) {
			due = append(due, s)
		}
	}
	// The server checked longest ago first (never checked: before all): when the slots or the cap hold some back, the
	// servers at the head of the list do not take every free one.
	slices.SortStableFunc(due, func(a, b *server) int { return a.lastProbe.Compare(b.lastProbe) })
	for _, s := range due {
		wants = append(wants, want{server: s, class: background})
	}
	slices.SortStableFunc(wants, func(a, b want) int { return int(b.class) - int(a.class) })
	var waved []*episode
	for _, w := range wants {
		// Nor does it wait for one when it compares servers: it would take a lower tier meanwhile.
		// Another policy that waits for that check waits for the new one then.
		var instead *probe
		if ep := w.episode; ep != nil && ep.stalls && w.server.probe != nil && w.server.probe.started.Before(ep.at) {
			instead = w.server.probe
			m.cancel(instead)
		}
		if w.server.probe == nil {
			// While nobody answers, the background checks (the retries of the failed servers) take half the cap at most:
			// the rest is for the rounds, which check the selected server and the first servers of each tier.
			if quiet && (!m.underCap() || (w.class == background && 2*len(m.starts) >= m.p.SilentChecksPerMinute)) {
				m.capped = true
				continue
			}
			if !m.slot(w.class) && !(w.class == urgent && !w.extra && m.yield()) {
				continue
			}
			m.start(w.server, w.class, w.extra)
			for _, p := range m.policies {
				for _, ep := range []*episode{p.ep, p.held} {
					if instead != nil && ep != nil && ep.tried[w.server] == instead {
						ep.tried[w.server] = w.server.probe
					}
				}
			}
		} else if w.class == urgent && !w.extra {
			w.server.probe.extra = false // a wave wants it now
		}
		// A check from before the episode says nothing about it: the server stays to be tried.
		if ep := w.episode; ep != nil && !w.server.probe.started.Before(ep.at) {
			ep.tried[w.server] = w.server.probe
			if w.extra {
				ep.extras = append(ep.extras, w.server)
			} else if !slices.Contains(waved, ep) {
				waved = append(waved, ep)
			}
		}
	}
	// A wave counts once a check of it runs: one the slots held back is asked for again.
	for _, ep := range waved {
		ep.waves++
		ep.waveAt = m.now
		ep.extras = nil
	}
	m.planUDP()
	m.planDownloads()
	m.planSites()
}

// slot reports whether a check of class c may start now.
func (m *Machine) slot(c class) bool {
	if len(m.probes) >= m.p.MaxInFlight {
		return false
	}
	if c != background {
		return true
	}
	n := 0
	for _, pr := range m.probes {
		if pr.class == background {
			n++
		}
	}
	return n < m.p.BackgroundInFlight
}

// yield cancels the oldest background check, or else the last extra one, the furthest from its answer, to free a slot for
// an urgent one. It reports false when there is none.
func (m *Machine) yield() bool {
	var extra *probe
	for _, pr := range m.sortedProbes() {
		if pr.class == background {
			m.cancel(pr)
			return true
		}
		if pr.extra {
			extra = pr
		}
	}
	if extra == nil {
		return false
	}
	m.cancel(extra)
	// Not tried after all: the wave of its rank checks it.
	for _, p := range m.policies {
		if p.ep != nil && p.ep.tried[extra.server] == extra {
			delete(p.ep.tried, extra.server)
		}
	}
	return true
}

// backgroundDue is when s is due for a background check: a failed server at the end of its pause, a recovering one
// every RecoverInterval, a doubtful one no policy selects at once, the others every RefreshInterval.
func (m *Machine) backgroundDue(s *server) (time.Time, bool) {
	if s.probe != nil {
		return time.Time{}, false
	}
	switch s.state {
	case Down:
		return s.retryAt, true
	case Recovering:
		return s.lastProbe.Add(m.p.RecoverInterval), true
	case Doubtful:
		return m.now, true
	default:
		if s.lastProbe.IsZero() {
			return m.now, true
		}
		return s.lastProbe.Add(m.p.RefreshInterval), true
	}
}

func (m *Machine) selectedByAny(s *server) bool {
	for _, p := range m.policies {
		if p.selected == s {
			return true
		}
	}
	return false
}

func (m *Machine) start(s *server, c class, extra bool) {
	m.lastID++
	pr := &probe{id: m.lastID, server: s, started: m.now, class: c, timeout: m.deadline(s, c), prev: s.lastProbe, extra: extra}
	m.trimStarts()
	if !extra { // the cap is for the rounds, which have none
		m.starts = append(m.starts, m.now)
	}
	m.probes[pr.id] = pr
	s.probe = pr
	s.lastProbe = m.now
	s.stalled = false
	m.emit(Probe{ID: pr.id, Server: s.tag, Timeout: pr.timeout, Urgent: c == urgent})
}

// finish forgets a check whose result came.
func (m *Machine) finish(pr *probe) {
	delete(m.probes, pr.id)
	pr.server.probe = nil
}

// cancel stops a check whose result is not wanted.
func (m *Machine) cancel(pr *probe) {
	m.finish(pr)
	pr.server.lastProbe = pr.prev
	m.emit(Cancel{ID: pr.id})
}

func (m *Machine) cancelAll() {
	for _, pr := range m.sortedProbes() {
		m.cancel(pr)
	}
}

func (m *Machine) sortedProbes() []*probe {
	list := make([]*probe, 0, len(m.probes))
	for _, pr := range m.probes {
		list = append(list, pr)
	}
	slices.SortFunc(list, func(a, b *probe) int { return cmp.Compare(a.id, b.id) })
	return list
}

func (m *Machine) emit(a Action) { m.out = append(m.out, a) }

// deadline is how long a check of s may take. A server that works or is doubtful, and whose checks answered in this
// network, gets ProbeTimeoutFactor times how long they take, within ProbeTimeoutMin and ProbeTimeout: a hung server is
// noticed in its own deadline. The others get ProbeTimeout: a server never measured here, and a failed or recovering
// one, so a network that grew slower as a whole is not taken for dead servers and their checks still answer. A doubtful
// server whose short check timed out without proof that the network answers (slow) gets ProbeTimeout too, and so does
// a server that last answered before the network grew slower (Machine.slowedAt): its took is from before. A check
// of a doubtful server and the urgent backups get at least ConfirmTimeoutMin. Silence brings the first
// watch forward, with the same deadline it would have had on its regular timer.
func (m *Machine) deadline(s *server, c class) time.Duration {
	if s.took <= 0 || s.slow || s.lastGood.Before(m.slowedAt) || (s.state != Working && s.state != Doubtful) {
		return m.p.ProbeTimeout
	}
	floor := m.p.ProbeTimeoutMin
	earlyWatch := s.stalled && m.selectedByAny(s)
	if s.state == Doubtful || (c == urgent && !earlyWatch) {
		floor = m.p.ConfirmTimeoutMin
	}
	return min(max(time.Duration(m.p.ProbeTimeoutFactor)*s.took, floor), m.p.ProbeTimeout)
}

// quiet reports whether every policy is in Silent: then the checks keep within Params.SilentChecksPerMinute.
func (m *Machine) quiet() bool {
	for _, p := range m.policies {
		if p.state != Silent {
			return false
		}
	}
	return true
}

// underCap reports whether another check fits in Params.SilentChecksPerMinute.
func (m *Machine) underCap() bool {
	m.trimStarts()
	return len(m.starts) < m.p.SilentChecksPerMinute
}

// trimStarts forgets the starts older than a minute.
func (m *Machine) trimStarts() {
	cut := 0
	for cut < len(m.starts) && !m.now.Before(m.starts[cut].Add(time.Minute)) {
		cut++
	}
	m.starts = m.starts[cut:]
}
