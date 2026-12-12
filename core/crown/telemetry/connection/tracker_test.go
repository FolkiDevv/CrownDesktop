package connection

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sagernet/sing-box/protocol/group"
)

// The connection events the Tracker makes of the core's Starts and Stops, the «Авто» selector and the tests of the
// running connection (Crown S/telemetry/ConnectionTelemetry.kt; Crown tests it through its pure parts only).

type event struct {
	Type   string
	Fields map[string]any
	JSON   string
}

type recorder struct {
	access sync.Mutex
	events []event
	clock  time.Time
	// changed counts the requests to store the state again.
	changed int
}

func (r *recorder) emit(eventType string, fields any) {
	raw, err := json.Marshal(fields)
	if err != nil {
		panic(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		panic(err)
	}
	r.access.Lock()
	defer r.access.Unlock()
	r.events = append(r.events, event{eventType, decoded, string(raw)})
}

func (r *recorder) now() time.Time {
	r.access.Lock()
	defer r.access.Unlock()
	return r.clock
}

func (r *recorder) advance(d time.Duration) {
	r.access.Lock()
	defer r.access.Unlock()
	r.clock = r.clock.Add(d)
}

func (r *recorder) all() []event {
	r.access.Lock()
	defer r.access.Unlock()
	return append([]event(nil), r.events...)
}

func (r *recorder) types() []string {
	var types []string
	for _, e := range r.all() {
		types = append(types, e.Type)
	}
	return types
}

// testTracker is a tracker of a build with the backend, telemetry on, on a clock the test moves; the first-check
// window and the restart grace are long unless a test shortens them.
func testTracker(t *testing.T) (*Tracker, *recorder) {
	t.Helper()
	r := &recorder{clock: time.UnixMilli(t0 + 10*60*1000)}
	tr := &Tracker{
		now:           r.now,
		emit:          r.emit,
		configured:    func() bool { return true },
		enabled:       func() bool { return true },
		changed:       func() { r.access.Lock(); r.changed++; r.access.Unlock() },
		pollEvery:     time.Hour,
		grace:         time.Hour,
		firstOKWindow: time.Hour,
	}
	t.Cleanup(func() {
		tr.access.Lock()
		if s := tr.session; s != nil {
			stopTimer(s.firstOK)
			stopTimer(s.end)
			if s.stopPoll != nil {
				s.stopPoll()
			}
		}
		tr.access.Unlock()
	})
	return tr, r
}

func waitEvents(t *testing.T, r *recorder, n int) []event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(r.all()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("events %v, want %d", r.types(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return r.all()
}

func assertTypes(t *testing.T, r *recorder, want ...string) {
	t.Helper()
	if got := strings.Join(r.types(), ","); got != strings.Join(want, ",") {
		t.Fatalf("events %s, want %s", got, strings.Join(want, ","))
	}
}

var manualOwn = Plan{Own: map[string]string{"proxy": "Own A"}, ServerTag: "proxy"}

func TestAConnectedStartIsReportedAtItsFirstGoodCheck(t *testing.T) {
	tr, r := testTracker(t)
	tr.Starting(manualOwn)
	r.advance(840 * time.Millisecond)
	tr.Connected(nil)
	assertTypes(t, r)
	r.advance(1500 * time.Millisecond)
	tr.Tested("proxy", 50, "")
	tr.Tested("proxy", 50, "")
	assertTypes(t, r, ConnectAttemptType)
	assertJSON(t, `{"outcome":"connected","connect_ms":840,"first_ok_ms":1500,"mode":"manual","server":{"name":"Own A"},"restore":false}`,
		r.all()[0].Fields)
}

func TestWithoutACheckTheAttemptLeavesAfterTheWindowWithNullFirstOK(t *testing.T) {
	tr, r := testTracker(t)
	tr.firstOKWindow = 20 * time.Millisecond
	tr.Starting(manualOwn)
	tr.Connected(nil)
	events := waitEvents(t, r, 1)
	if events[0].Type != ConnectAttemptType || !strings.Contains(events[0].JSON, `"first_ok_ms":null`) {
		t.Fatal(events)
	}
	// A check after the window changes nothing.
	tr.Tested("proxy", 50, "")
	assertTypes(t, r, ConnectAttemptType)
}

func TestAFailedStartIsAnAttemptOfItsKind(t *testing.T) {
	tr, r := testTracker(t)
	tr.Starting(manualOwn)
	r.advance(300 * time.Millisecond)
	tr.StartFailed(errors.New("initialize rule-set[0]: " + foreignError))
	assertTypes(t, r, ConnectAttemptType)
	assertJSON(t, `{"outcome":"failed","error_kind":"rule_set","mode":"manual","server":{"name":"Own A"},"restore":false}`,
		r.all()[0].Fields)
	assertNoForeign(t, r.all())
	// The Stop after it ends no session.
	tr.Stopped()
	assertTypes(t, r, ConnectAttemptType)
}

func TestAStopEndsTheSessionWhenNoRestartFollows(t *testing.T) {
	tr, r := testTracker(t)
	tr.grace = 20 * time.Millisecond
	tr.Starting(manualOwn)
	tr.Connected(nil)
	r.advance(90 * time.Minute)
	tr.Stopped()
	// The attempt leaves at the Stop; the end once no restart came.
	assertTypes(t, r, ConnectAttemptType)
	events := waitEvents(t, r, 2)
	assertTypes(t, r, ConnectAttemptType, SessionEndType)
	assertJSON(t, `{"duration_s":5400,"reason":"user","restarts":0}`, events[1].Fields)
}

func TestARestartKeepsTheSession(t *testing.T) {
	tr, r := testTracker(t)
	auto := Plan{Own: map[string]string{"m-a": "Own A"}, ServerTag: "Авто", Auto: true}
	tr.Starting(auto)
	tr.Connected(nil)
	tr.sample(context.Background(), tr.session, status("m-a", "", member("m-a", "ok", 10, 120)))
	r.advance(time.Minute)
	tr.Stopped()
	// The client rebuilds the exhausted «Авто»: no new attempt, the counts of the last reading.
	rebuild := auto
	rebuild.Restart, rebuild.Rebuild = true, RebuildExhausted
	tr.Starting(rebuild)
	tr.Connected(nil)
	r.advance(time.Minute)
	tr.Stopped()
	restart := auto
	restart.Restart = true
	tr.Starting(restart)
	r.advance(time.Minute)
	tr.StartFailed(errors.New("start: " + foreignError))
	assertTypes(t, r, ConnectAttemptType, AutoRebuildType, SessionEndType)
	events := r.all()
	assertJSON(t, `{"trigger":"exhausted","members_probed":3,"alive":2,"qualified":1,"has_network":true}`, events[1].Fields)
	assertJSON(t, `{"duration_s":180,"reason":"start_failed","restarts":2}`, events[2].Fields)
}

// The core of a restart has a selector of its own: its first reading is no switch from the old core's member, and
// its counters are no probes against the old core's.
func TestARestartedAutoStartsItsReadingsOver(t *testing.T) {
	tr, r := testTracker(t)
	auto := Plan{Own: map[string]string{"m-a": "Own A", "m-b": "Own B"}, ServerTag: "Авто", Auto: true}
	tr.Starting(auto)
	tr.Connected(nil)
	ctx := context.Background()
	tr.sample(ctx, tr.session, status("m-a", "initial", member("m-a", "ok", 10, 120), member("m-b", "ok", 10, 90)))
	tr.Stopped()
	restart := auto
	restart.Restart = true
	tr.Starting(restart)
	tr.Connected(nil)
	// Before the new core's first reading the member it runs is unknown.
	tr.Tested("Авто", 50, "")
	b := member("m-b", "ok", 12, 90)
	b.LastOK = tr.now()
	tr.sample(ctx, tr.session, status("m-b", "initial", member("m-a", "ok", 2, 120), b))
	if tr.latency.Len() != 0 {
		t.Fatal(tr.latency.rows)
	}
	b.Probes++
	b.LastOK = b.LastOK.Add(time.Second)
	tr.sample(ctx, tr.session, status("m-b", "initial", member("m-a", "ok", 2, 120), b))
	assertTypes(t, r, ConnectAttemptType)
	if tr.latency.Len() != 1 || tr.latency.rows[0].Server != "Own B" {
		t.Fatal(tr.latency.rows)
	}
}

func TestAStartThatIsNoRestartEndsTheStoppedSessionAtOnce(t *testing.T) {
	tr, r := testTracker(t)
	tr.Starting(manualOwn)
	tr.Connected(nil)
	r.advance(10 * time.Second)
	tr.Stopped()
	r.advance(5 * time.Second)
	// The user chose another server: a new attempt, and the session before ends where it stopped.
	tr.Starting(Plan{ServerTag: "proxy", Rebuild: RebuildPin})
	tr.StartFailed(errors.New("boom"))
	assertTypes(t, r, ConnectAttemptType, SessionEndType, AutoRebuildType, ConnectAttemptType)
	events := r.all()
	assertJSON(t, `{"duration_s":10,"reason":"user","restarts":0}`, events[1].Fields)
	assertJSON(t, `{"trigger":"pin"}`, events[2].Fields)
	assertJSON(t, `{"outcome":"failed","error_kind":"core","mode":"manual","server":{"foreign":true},"restore":false}`,
		events[3].Fields)
}

// A Start while the session's core runs is refused by the core: no attempt, and the session goes on.
func TestARefusedStartIsNoAttempt(t *testing.T) {
	tr, r := testTracker(t)
	tr.Starting(manualOwn)
	tr.Connected(nil)
	tr.Starting(Plan{ServerTag: "other", Rebuild: RebuildPin})
	tr.Tested("proxy", 50, "")
	assertTypes(t, r, ConnectAttemptType)
	if r.all()[0].Fields["server"].(map[string]any)["name"] != "Own A" {
		t.Fatal(r.all())
	}
}

func member(tag, state string, probes, avg int) group.AutoSelectorMemberStatus {
	return group.AutoSelectorMemberStatus{Tag: tag, State: state, Probes: probes, AverageMs: avg, MinMs: avg / 2,
		MaxMs: avg * 2, Failures: 1, DialFail: 2}
}

func status(selected, reason string, members ...group.AutoSelectorMemberStatus) group.AutoSelectorStatus {
	for i := range members {
		members[i].Selected = members[i].Tag == selected
	}
	return group.AutoSelectorStatus{Tag: "Авто", Selected: selected, LastSwitchReason: reason, Members: members,
		MembersProbed: 3, MembersAlive: 2, MembersQualified: 1}
}

func TestAutoSwitchesAndTheProbesOfOwnMembers(t *testing.T) {
	tr, r := testTracker(t)
	plan := Plan{Own: map[string]string{"m-a": "Own A", "m-b": "Own B"}, ServerTag: "Авто", Auto: true}
	tr.Starting(plan)
	tr.Connected(nil)
	s := tr.session
	ctx := context.Background()
	at := tr.now()
	a := member("m-a", "ok", 10, 120)
	a.LastOK = at
	tr.sample(ctx, s, status("m-a", "initial", a, member("m-b", "ok", 10, 90), member("m-x", "ok", 10, 50)))
	// A working member is the first good check; the server is the member «Авто» runs.
	assertTypes(t, r, ConnectAttemptType)
	assertJSON(t, `{"outcome":"connected","connect_ms":0,"first_ok_ms":0,"mode":"auto","server":{"name":"Own A"},"restore":false}`,
		r.all()[0].Fields)

	// m-a probed 3 more times, 2 of them good after a failure; «Авто» moved to m-b.
	r.advance(5 * time.Second)
	a.Probes, a.LastOK, a.LastFailure, a.Streak = 13, at.Add(4*time.Second), at.Add(2*time.Second), 2
	a.LastError = foreignError
	tr.sample(ctx, s, status("m-b", "faster member", a, member("m-b", "ok", 10, 90), member("m-x", "ok", 12, 50)))
	// To a dead member: no switch.
	tr.sample(ctx, s, status("m-x", "fallback: no qualified member", a, member("m-b", "ok", 10, 90), member("m-x", "failed", 12, 50)))
	// To a foreign member: no reason.
	tr.sample(ctx, s, status("m-b", "best available", a, member("m-b", "ok", 10, 90), member("m-x", "failed", 12, 50)))
	tr.sample(ctx, s, status("m-x", "faster member", a, member("m-b", "ok", 10, 90), member("m-x", "ok", 12, 50)))
	assertTypes(t, r, ConnectAttemptType, AutoSwitchType, AutoSwitchType, AutoSwitchType)
	events := r.all()
	assertJSON(t, `{"from":{"name":"Own A"},"to":{"name":"Own B"},"reason":"faster member","from_stats":{"avg_ms":120,"min_ms":60,"max_ms":240,"failures":1,"dial_fail":2}}`,
		events[1].Fields)
	assertJSON(t, `{"from":{"foreign":true},"to":{"name":"Own B"}}`, events[2].Fields)
	assertJSON(t, `{"from":{"name":"Own B"},"to":{"foreign":true},"from_stats":{"avg_ms":90,"min_ms":45,"max_ms":180,"failures":1,"dial_fail":2}}`,
		events[3].Fields)

	// The next hour closes the window: the probes of m-a, never those of the foreign m-x.
	r.advance(time.Hour)
	a.Probes, a.LastOK = 14, a.LastOK.Add(time.Hour)
	tr.sample(ctx, s, status("m-x", "", a, member("m-b", "ok", 10, 90), member("m-x", "ok", 12, 50)))
	assertTypes(t, r, ConnectAttemptType, AutoSwitchType, AutoSwitchType, AutoSwitchType, ServerLatencyType)
	assertJSON(t, `{"server":{"name":"Own A"},"window_start":`+jsonInt(t0)+`,"sources":{"auto_core":{"ok":2,"failed":1,"p50_ms":120,"p90_ms":120,"min_ms":120,"max_ms":120,"errors":{"refused":1}}}}`,
		r.all()[4].Fields)
	assertNoForeign(t, r.all())
}

// The copy of «Авто» the whitelist rules run counts its own probes and switches: reading it after «Авто» is no switch
// and its counters no probes, only its next reading is.
func TestAnotherSelectorStartsOver(t *testing.T) {
	tr, r := testTracker(t)
	plan := Plan{Own: map[string]string{"m-a": "Own A", "m-b": "Own B"}, ServerTag: "Авто", Auto: true}
	tr.Starting(plan)
	tr.Connected(nil)
	s := tr.session
	ctx := context.Background()
	at := tr.now()
	reading := func(tag, selected string, probesA, probesB int, ok time.Time) group.AutoSelectorStatus {
		a, b := member("m-a", "ok", probesA, 120), member("m-b", "ok", probesB, 90)
		a.LastOK, b.LastOK = ok, ok
		st := status(selected, "initial", a, b)
		st.Tag = tag
		return st
	}
	tr.sample(ctx, s, reading("Авто", "m-a", 10, 2, at))
	tr.sample(ctx, s, reading("Авто-whitelist", "m-b", 30, 40, at.Add(time.Second)))
	if n := closeAll(tr); n != 0 {
		t.Fatalf("%d latency events from the counters of another selector", n)
	}
	assertTypes(t, r, ConnectAttemptType)
	tr.sample(ctx, s, reading("Авто-whitelist", "m-b", 30, 41, at.Add(2*time.Second)))
	if n := closeAll(tr); n != 1 {
		t.Fatal(n)
	}
	assertTypes(t, r, ConnectAttemptType, ServerLatencyType)
}

// closeAll turns every window into events, the running one too.
func closeAll(tr *Tracker) int {
	tr.access.Lock()
	defer tr.access.Unlock()
	return tr.latency.Close(1<<63-1, func(fields Fields) { tr.emit(ServerLatencyType, fields) })
}

func jsonInt(n int64) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}

// A test of the running connection is its first good check and, for an own server, a measurement; a test of the
// running «Авто» measures the member it runs.
func TestTestsOfTheRunningConnection(t *testing.T) {
	tr, r := testTracker(t)
	plan := Plan{Own: map[string]string{"m-a": "Own A"}, ServerTag: "Авто", Auto: true}
	tr.Starting(plan)
	tr.Connected(nil)
	tr.sample(context.Background(), tr.session, status("m-a", "", member("m-a", "failed", 1, 0)))
	r.advance(2 * time.Second)
	tr.Tested("Авто", 230, "")
	tr.Tested("Авто", 0, "context deadline exceeded")
	tr.Tested("unknown", 50, "")
	assertTypes(t, r, ConnectAttemptType)
	if first := r.all()[0].Fields["first_ok_ms"]; first != float64(2000) {
		t.Fatal(r.all()[0])
	}
	if n := closeAll(tr); n != 1 {
		t.Fatal(n)
	}
	assertJSON(t, `{"server":{"name":"Own A"},"window_start":`+jsonInt(t0)+`,"sources":{"current_connection":{"ok":1,"failed":1,"p50_ms":230,"p90_ms":230,"min_ms":230,"max_ms":230,"errors":{"timeout":1}}}}`,
		r.all()[1].Fields)
}

// Nothing of a foreign server reaches any event: not its name, its address, nor the text of its errors.
func TestAForeignServerNeverLeaks(t *testing.T) {
	tr, r := testTracker(t)
	tr.grace = 10 * time.Millisecond
	name := "Foreign DE 203.0.113.77"
	plan := Plan{Own: map[string]string{"m-own": "Own A"}, ServerTag: name}
	tr.Starting(plan)
	tr.StartFailed(errors.New(foreignError))
	tr.Starting(plan)
	tr.Connected(nil)
	tr.Tested(name, -1, foreignError)
	tr.Tested(name, 70, "")
	tr.Stopped()
	waitEvents(t, r, 3)

	auto := Plan{Own: map[string]string{"m-own": "Own A"}, ServerTag: "Авто", Auto: true}
	tr.Starting(auto)
	tr.Connected(nil)
	f := member(name, "ok", 3, 77)
	f.LastError = foreignError
	f.LastFailure = tr.now()
	tr.sample(context.Background(), tr.session, status(name, foreignError, f, member("m-own", "ok", 3, 90)))
	f.Probes = 9
	f.LastFailure = f.LastFailure.Add(time.Second)
	tr.sample(context.Background(), tr.session, status("m-own", foreignError, f, member("m-own", "ok", 3, 90)))
	tr.sample(context.Background(), tr.session, status(name, foreignError, f, member("m-own", "ok", 3, 90)))
	tr.Tested("Авто", 50, "")
	tr.Tested("Авто", -1, foreignError)
	tr.RegimeChanged("normal", "whitelist")
	closeAll(tr)
	tr.Stopped()
	waitEvents(t, r, 8)
	assertNoForeign(t, r.all())
	for _, e := range r.all() {
		if strings.Contains(e.JSON, "foreign") && !strings.Contains(e.JSON, `"foreign":true`) {
			t.Fatalf("a foreign server named: %s", e.JSON)
		}
	}
	if !strings.Contains(strings.Join(r.types(), ","), AutoSwitchType) {
		t.Fatal(r.types())
	}
}

// A restart after the grace, as from the next core long after the Stop, is no restart: the stored session ends where
// it stopped and the Start is a new attempt.
func TestARestartAfterTheGraceIsANewSession(t *testing.T) {
	tr, _ := testTracker(t)
	tr.Starting(manualOwn)
	tr.Connected(nil)
	tr.Stopped()
	raw, err := tr.save()
	if err != nil {
		t.Fatal(err)
	}
	next, nr := testTracker(t)
	next.grace = time.Hour
	if err := next.load(raw); err != nil {
		t.Fatal(err)
	}
	nr.advance(2 * time.Hour)
	restart := manualOwn
	restart.Restart = true
	next.Starting(restart)
	assertTypes(t, nr, SessionEndType)
	assertJSON(t, `{"duration_s":0,"reason":"user","restarts":0}`, nr.all()[0].Fields)
	if next.attempt == nil || next.session != nil {
		t.Fatal(next.attempt, next.session)
	}
}

// A build without the backend has every hook return at once: no session, no event, no measurement.
func TestNothingWithoutABackend(t *testing.T) {
	tr, r := testTracker(t)
	tr.configured = func() bool { return false }
	tr.Starting(manualOwn)
	tr.Connected(nil)
	tr.Tested("proxy", 10, "")
	tr.RegimeChanged("normal", "whitelist")
	tr.Stopped()
	tr.StartFailed(errors.New("x"))
	if len(r.all()) != 0 || tr.session != nil || tr.attempt != nil || tr.latency.Len() != 0 || r.changed != 0 {
		t.Fatal(r.all(), tr.session, tr.attempt)
	}
}

// While telemetry is off (no own subscription) the measurements are not kept.
func TestNoMeasurementsWhileTelemetryIsOff(t *testing.T) {
	tr, _ := testTracker(t)
	tr.enabled = func() bool { return false }
	tr.Starting(manualOwn)
	tr.Connected(nil)
	tr.Tested("proxy", 10, "")
	if tr.latency.Len() != 0 {
		t.Fatal(tr.latency.rows)
	}
}

// A session stopped in the core before ends in the next one, from the state the client kept; the windows not closed
// come along.
func TestAStoppedSessionTravelsInTheSection(t *testing.T) {
	tr, r := testTracker(t)
	tr.Starting(manualOwn)
	tr.Connected(nil)
	tr.Tested("proxy", 140, "")
	r.advance(42 * time.Second)
	tr.Stopped()
	raw, err := tr.save()
	if err != nil || raw == nil {
		t.Fatal(raw, err)
	}

	next, nr := testTracker(t)
	next.grace = 10 * time.Millisecond
	if err := next.load(raw); err != nil {
		t.Fatal(err)
	}
	events := waitEvents(t, nr, 1)
	assertJSON(t, `{"duration_s":42,"reason":"user","restarts":0}`, events[0].Fields)
	if next.latency.Len() != 1 || closeAll(next) != 1 {
		t.Fatal(next.latency.rows)
	}
	// Nothing left: the section is empty.
	if raw, err := next.save(); raw != nil || err != nil {
		t.Fatal(string(raw), err)
	}
	for _, bad := range []string{`{"pending_end":{"connected_t":0,"stopped_t":5,"restarts":0}}`,
		`{"pending_end":{"connected_t":1,"stopped_t":5,"restarts":9223372036854775807}}`,
		`{"x":1}`, `[]`, `{"latency":[{}]}`} {
		if err := next.load(json.RawMessage(bad)); err == nil {
			t.Fatalf("took %s", bad)
		}
	}
	if err := next.load(nil); err != nil {
		t.Fatal(err)
	}
}

// The restart of a session that the core before stopped goes on in the next one.
func TestARestoredSessionCanRestart(t *testing.T) {
	tr, r := testTracker(t)
	connected := r.now().Add(-time.Minute).UnixMilli()
	section := `{"pending_end":{"connected_t":` + jsonInt(connected) + `,"stopped_t":` + jsonInt(connected+30_000) + `,"restarts":1}}`
	if err := tr.load(json.RawMessage(section)); err != nil {
		t.Fatal(err)
	}
	restart := manualOwn
	restart.Restart = true
	tr.Starting(restart)
	tr.Connected(nil)
	r.advance(time.Minute)
	tr.Stopped()
	tr.Starting(manualOwn)
	assertTypes(t, r, SessionEndType)
	assertJSON(t, `{"duration_s":120,"reason":"user","restarts":2}`, r.all()[0].Fields)
}
