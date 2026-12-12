package connection

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	"ThroneCore/crown/telemetry"

	"github.com/sagernet/sing-box/protocol/group"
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

// Selector reads the running «Авто» selector; ok is false while the core has none of its tag.
type Selector func() (status group.AutoSelectorStatus, ok bool)

// The timings of a Tracker.
const (
	// PollEvery is how often a connected «Авто» is read (Crown polls 2–10 s).
	PollEvery = 5 * time.Second
	// RestartGrace is how long a stopped session waits for its Start of a restart before its session_end leaves.
	RestartGrace = 30 * time.Second
	// changedEvery bounds how often a new measurement alone asks the client to store the state again.
	changedEvery = time.Minute
	// maxRowsPerPoll: one member cannot have probed more often than this between two polls; more is a counter jump.
	maxRowsPerPoll = 20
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
	stopPoll    context.CancelFunc
	// member is the member the «Авто» selector runs now, "" for none; poll is its last reading.
	member string
	poll   *autoPoll
}

// autoPoll is one reading of the running «Авто» selector.
type autoPoll struct {
	// tag is the selector read: «Авто» or, while the whitelist rules run, its copy.
	tag      string
	selected string
	members  map[string]group.AutoSelectorMemberStatus
	counts   RebuildCounts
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

	pollEvery     time.Duration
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
		pollEvery:     PollEvery,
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
				t.rebuildLocked(plan.Rebuild, s.poll)
				// The new core's selector starts over: its first reading is no switch and its counters no probes.
				s.poll = nil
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

// Connected: the Start's core runs. selector reads its «Авто» selector, nil for none. The attempt is reported once a
// check succeeds, the first-check window is over or the session stops.
func (t *Tracker) Connected(selector Selector) {
	if !t.configured() {
		return
	}
	t.access.Lock()
	defer t.access.Unlock()
	now := t.now()
	if s := t.session; s != nil {
		if s.state == restarting {
			s.state = running
			t.pollLocked(s, selector)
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
	t.pollLocked(s, selector)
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
	if s.stopPoll != nil {
		s.stopPoll()
		s.stopPoll = nil
	}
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
		// A test of the running «Авто» measures the member it runs now, unknown until the first reading of its core.
		if s.poll == nil {
			return
		}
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
	if s.stopPoll != nil {
		s.stopPoll()
		s.stopPoll = nil
	}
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

// rebuildLocked queues the auto_rebuild of trigger, "" for none; an exhausted pool takes its counts from the last
// reading of the selector.
func (t *Tracker) rebuildLocked(trigger string, last *autoPoll) {
	if !RebuildTriggers[trigger] {
		return
	}
	var counts *RebuildCounts
	var hasNetwork *bool
	if trigger == RebuildExhausted {
		if last != nil {
			c := last.counts
			counts = &c
		}
		// The client rebuilds an exhausted pool only while the network check finds internet (KeepForNoInternet).
		yes := true
		hasNetwork = &yes
	}
	t.emit(AutoRebuildType, AutoRebuild(trigger, counts, hasNetwork))
}

// pollLocked starts reading the session's «Авто» selector.
func (t *Tracker) pollLocked(s *session, selector Selector) {
	if !s.plan.Auto || selector == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.stopPoll = cancel
	go func() {
		ticker := time.NewTicker(t.pollEvery)
		defer ticker.Stop()
		for {
			if status, ok := selector(); ok {
				t.sample(ctx, s, status)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func usable(member group.AutoSelectorMemberStatus) bool {
	return member.State == "ok" || member.State == "degraded"
}

// sample is one reading of the running selector (Crown onAutoSample): the member it runs, a switch since the last
// reading, the probes of own members since then for server_latency, and a working member as the first good check.
func (t *Tracker) sample(ctx context.Context, s *session, status group.AutoSelectorStatus) {
	t.access.Lock()
	defer t.access.Unlock()
	if ctx.Err() != nil || t.session != s || s.state != running {
		return
	}
	now := t.now()
	members := make(map[string]group.AutoSelectorMemberStatus, len(status.Members))
	working := false
	for _, member := range status.Members {
		members[member.Tag] = member
		working = working || (member.Selected && usable(member))
	}
	previous := s.poll
	s.poll = &autoPoll{
		tag: status.Tag, selected: status.Selected, members: members,
		counts: RebuildCounts{Probed: status.MembersProbed, Alive: status.MembersAlive, Qualified: status.MembersQualified},
	}
	s.member = status.Selected
	if working && !s.reported {
		t.reportLocked(s, &now)
	}
	// Another selector (the whitelist rules went on or off) counts its own probes and switches: a new start.
	if previous == nil || previous.tag != status.Tag {
		return
	}
	// One event per switch of the TCP member; a switch to a member that does not work either (every member dead: the
	// core goes on switching between them) is none.
	if previous.selected != "" && status.Selected != "" && previous.selected != status.Selected &&
		usable(members[status.Selected]) {
		from, _ := serverOf(Plan{Own: s.plan.Own, Auto: true}, previous.selected)
		to, _ := serverOf(Plan{Own: s.plan.Own, Auto: true}, status.Selected)
		left, found := members[previous.selected]
		if !found {
			left, found = previous.members[previous.selected]
		}
		var stats *NodeStats
		if found {
			stats = &NodeStats{AvgMs: left.AverageMs, MinMs: left.MinMs, MaxMs: left.MaxMs, Failures: left.Failures,
				DialFail: left.DialFail}
		}
		t.emit(AutoSwitchType, AutoSwitch(from, to, status.LastSwitchReason, stats))
	}
	// The core's probes since the last reading: successes at the member's average, failures by their error.
	window := WindowStart(now.UnixMilli())
	var rows []LatencyRow
	for tag, member := range members {
		before, found := previous.members[tag]
		name, own := s.plan.Own[tag]
		if !found || !own {
			continue
		}
		successes, failures := NewProbes(member.Probes-before.Probes, member.LastOK.After(before.LastOK),
			member.LastFailure.After(before.LastFailure), member.Streak)
		for range min(successes, maxRowsPerPoll) {
			rows = append(rows, LatencyRow{Window: window, Server: name, Source: SourceAutoCore, Ms: min(max(member.AverageMs, 0), maxMs)})
		}
		kind := ProbeErrorKind(member.LastError)
		for range min(failures, maxRowsPerPoll) {
			rows = append(rows, LatencyRow{Window: window, Server: name, Source: SourceAutoCore, Ms: -1, ErrorKind: kind})
		}
	}
	t.addLatencyLocked(rows, now)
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
