package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// The switch (Crown TelemetrySwitchTest, without GroupRepo and backups: the client reports its subscriptions with
// SetDevice), on_since (Crown TelemetryOnSinceTest, without crash files) and the state blob.

const (
	own1    = "https://example.org/AAAA1111"
	own2    = "https://sub.example.org/CCCC3333/json"
	foreign = "https://foreign.net/BBBB2222"
)

var t0 = time.UnixMilli(nowT)

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

// testTelemetry is a process's telemetry with the test build values (configured: with the backend's address) and a
// clock the test moves.
func testTelemetry(configured bool) (*Telemetry, *clock) {
	c := &clock{now: t0}
	values, err := ParseBuildValues("https://t.example.org", "example.org,sub.example.org", "")
	if err != nil {
		panic(err)
	}
	if !configured {
		values.URL = ""
	}
	tm := newTelemetry(ParseConfig(values.URL, values.Domains, values.Keys), c.Now, func() int64 { return 90_000_000 },
		func() NetContext { return NetContext{Type: NetWifi} })
	return tm, c
}

func subs(urls ...string) []Subscription {
	var out []Subscription
	for _, u := range urls {
		out = append(out, Subscription{URL: u, HWID: "TESTHWID00000001"})
	}
	return out
}

func reconcile(tm *Telemetry, urls ...string) Transition {
	_, transition := tm.setDevice(subs(urls...), Device{AppVersion: "1.0.0-pre.3"})
	return transition
}

func TestImportOfAnOwnSubscriptionTurnsItOn(t *testing.T) {
	tm, _ := testTelemetry(true)
	if reconcile(tm, "") != NoChange || reconcile(tm, "", foreign) != NoChange || tm.Enabled() {
		t.Fatal("on without an own subscription")
	}
	if reconcile(tm, "", foreign, own1) != TurnedOn || len(tm.Pairs()) != 1 || !tm.Enabled() {
		t.Fatal(tm.Pairs())
	}
}

func TestAURLEditMovesTheFlagBothWays(t *testing.T) {
	tm, _ := testTelemetry(true)
	if reconcile(tm, own1) != TurnedOn || reconcile(tm, foreign) != TurnedOff || reconcile(tm, own2) != TurnedOn {
		t.Fatal("the flag did not follow")
	}
}

func TestDeletingOneOfTwoIsNoFarewellTheLastIs(t *testing.T) {
	tm, _ := testTelemetry(true)
	var transitions []Transition
	tm.SetHooks(func(tr Transition) { transitions = append(transitions, tr) }, nil)
	if reconcile(tm, own1, own2, foreign) != TurnedOn || len(tm.Pairs()) != 2 {
		t.Fatal(tm.Pairs())
	}
	if reconcile(tm, own2, foreign) != NoChange || !tm.Enabled() || len(tm.Pairs()) != 1 {
		t.Fatal(tm.Pairs())
	}
	if reconcile(tm, foreign) != TurnedOff || tm.Enabled() {
		t.Fatal("still on")
	}
	// The farewell sends with the pairs of the subscription just deleted.
	if pairs := tm.Pairs(); len(pairs) != 1 || pairs[0].Sub != SubHash("CCCC3333") {
		t.Fatal(pairs)
	}
	if len(transitions) != 2 || transitions[0] != TurnedOn || transitions[1] != TurnedOff {
		t.Fatal(transitions)
	}
}

func TestAnOwnSubscriptionWithoutShortUUIDStillCounts(t *testing.T) {
	tm, _ := testTelemetry(true)
	if reconcile(tm, "https://example.org/") != TurnedOn || len(tm.Pairs()) != 0 {
		t.Fatal(tm.Pairs())
	}
}

func TestTheSwitchOnMomentIsStoredWithTheFlag(t *testing.T) {
	tm, c := testTelemetry(true)
	reconcile(tm, foreign)
	if tm.OnSince() != 0 {
		t.Fatal(tm.OnSince())
	}
	c.now = t0.Add(time.Second)
	reconcile(tm, own1)
	if tm.OnSince() != nowT+1000 {
		t.Fatal(tm.OnSince())
	}
	// Staying on keeps the moment.
	c.now = t0.Add(5 * time.Second)
	reconcile(tm, own1)
	if tm.OnSince() != nowT+1000 {
		t.Fatal(tm.OnSince())
	}
	// Off and on again: a new moment.
	c.now = t0.Add(9 * time.Second)
	reconcile(tm, foreign)
	c.now = t0.Add(20 * time.Second)
	reconcile(tm, own1)
	if tm.OnSince() != nowT+20_000 {
		t.Fatal(tm.OnSince())
	}
}

func TestACrashBeforeTheSwitchOnIsNotQueued(t *testing.T) {
	tm, c := testTelemetry(true)
	reconcile(tm, own1)
	c.now = t0.Add(30 * time.Second)
	// A crash found after the switch-on that happened before it: refused like telemetry off.
	tm.EmitAt("crash", map[string]any{"kind": "go_panic"}, t0.Add(-6*time.Second))
	if tm.Status().PendingEvents != 0 {
		t.Fatal("queued")
	}
	tm.EmitAt("crash", map[string]any{"kind": "go_panic"}, t0.Add(time.Second))
	// A live event is never cut, even with the clock set back before the switch-on.
	c.now = t0.Add(-time.Hour)
	tm.Emit("connect_attempt", nil)
	if tm.Status().PendingEvents != 2 {
		t.Fatal(tm.Status())
	}
}

// Telemetry off (no address, or no own subscription): Emit and Record queue nothing.
func TestNothingIsQueuedWhileTelemetryIsOff(t *testing.T) {
	for _, configured := range []bool{false, true} {
		tm, _ := testTelemetry(configured)
		reconcile(tm, foreign)
		if !configured {
			reconcile(tm, own1)
		}
		tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
		if queued, err := tm.Record("subscription_update", []byte(`{"outcome":"ok"}`)); queued || err != nil {
			t.Fatal(queued, err)
		}
		if status := tm.Status(); status.Enabled || status.PendingEvents != 0 || tm.Dropped().Any() {
			t.Fatal(configured, status)
		}
	}
	// On, then the last own subscription goes: nothing more is queued, what was queued stays for the farewell.
	tm, _ := testTelemetry(true)
	reconcile(tm, own1)
	tm.Emit("connect_attempt", nil)
	reconcile(tm, foreign)
	tm.Emit("connect_attempt", nil)
	if tm.Status().PendingEvents != 1 {
		t.Fatal(tm.Status())
	}
}

func TestRecordChecksTheTypeAndTheSize(t *testing.T) {
	tm, _ := testTelemetry(true)
	reconcile(tm, own1)
	for _, bad := range []string{"crash", "Settings", "", "repair_run"} {
		if _, err := tm.Record(bad, []byte(`{}`)); err == nil {
			t.Fatal(bad)
		}
	}
	for _, fields := range []string{`[1]`, `"x"`, `{`, `null`} {
		if _, err := tm.Record("settings_snapshot", []byte(fields)); err == nil {
			t.Fatal(fields)
		}
	}
	big := []byte(`{"x":"` + bodyOf(MaxEventBytes) + `"}`)
	if _, err := tm.Record("settings_snapshot", big); !errors.Is(err, ErrEventTooBig) || tm.Dropped().Rejected != 1 {
		t.Fatal(err, tm.Dropped())
	}
	if queued, err := tm.Record("settings_snapshot", []byte(`{"settings":{}}`)); !queued || err != nil {
		t.Fatal(queued, err)
	}
	event := map[string]any{}
	json.Unmarshal(tm.Pending(1, MaxBytes)[0].Body, &event)
	if event["process"] != ProcessUI || event["type"] != "settings_snapshot" {
		t.Fatal(event)
	}
}

// The state survives ExportState, a new core process and RestoreState: the queue, seq, the counters and the switch.
func TestTheStateSurvivesANewProcess(t *testing.T) {
	tm, _ := testTelemetry(true)
	reconcile(tm, own1)
	tm.Emit("connect_attempt", map[string]any{"outcome": "connected"})
	tm.Emit("session_end", map[string]any{"reason": "user"})
	tm.Emit("auto_switch", nil)
	tm.Delete([]string{tm.Pending(1, MaxBytes)[0].ID})
	tm.Record("settings_snapshot", []byte(`{"x":"`+bodyOf(MaxEventBytes)+`"}`))
	_, blob, err := tm.ExportState(context.Background(), 0, 0)
	if err != nil || len(blob) == 0 {
		t.Fatal(err)
	}

	next, _ := testTelemetry(true)
	if err := next.RestoreState(blob); err != nil {
		t.Fatal(err)
	}
	if next.Enabled() || !next.sw.Enabled || next.OnSince() != tm.OnSince() || len(next.Pairs()) != 1 || next.Dropped() != (Dropped{Rejected: 1}) {
		t.Fatal(next.Enabled(), next.OnSince(), next.Pairs(), next.Dropped())
	}
	if before, after := tm.Pending(10, MaxBytes), next.Pending(10, MaxBytes); len(after) != 2 ||
		!bytes.Equal(before[0].Body, after[0].Body) || after[1].Seq != 3 {
		t.Fatal(after)
	}
	reconcile(next, own1)
	next.Emit("regime_change", nil)
	if events := next.Pending(10, MaxBytes); events[2].Seq != 4 {
		t.Fatal(events[2].Seq)
	}
	// A second restore, or one after the first SetDevice, is refused.
	if err := next.RestoreState(blob); !errors.Is(err, errRestoreClosed) {
		t.Fatal(err)
	}
}

func TestABrokenOrForeignBlobIsRefused(t *testing.T) {
	tm, _ := testTelemetry(true)
	reconcile(tm, own1)
	tm.Emit("connect_attempt", nil)
	_, blob, _ := tm.ExportState(context.Background(), 0, 0)
	good := string(blob)
	for name, bad := range map[string]string{
		"truncated":   good[:len(good)-10],
		"no magic":    good[len(stateMagic):],
		"format 2":    string(stateMagic) + `{"format":2,"sections":{}}`,
		"garbage":     "PK\x03\x04 zip",
		"bad pair":    string(stateMagic) + `{"format":1,"sections":{"switch":{"enabled":true,"on_since":1,"pairs":[{"sub":"x","hwid":"h"}]}}}`,
		"seq back":    string(stateMagic) + `{"format":1,"sections":{"queue":{"seq":1,"dropped":{"age":0,"overflow":0,"rejected":0},"events":[{"id":"a","seq":2,"vc":1,"t":1,"body":{}}]}}}`,
		"unknown key": string(stateMagic) + `{"format":1,"sections":{"switch":{"enabled":true,"evil":1}}}`,
	} {
		next, _ := testTelemetry(true)
		if err := next.RestoreState([]byte(bad)); !errors.Is(err, errBadState) {
			t.Fatalf("%s: %v", name, err)
		}
		// The queue starts empty, and SetDevice works as in a new process.
		if reconcile(next, own1) != TurnedOn || next.Status().PendingEvents != 0 {
			t.Fatal(name, next.Status())
		}
	}
	// An empty blob is nothing to restore.
	next, _ := testTelemetry(true)
	if err := next.RestoreState(nil); err != nil {
		t.Fatal(err)
	}
}

func TestSectionsOfOtherPackagesTravelInTheBlob(t *testing.T) {
	stored := json.RawMessage(`{"last_n":7}`)
	var loaded json.RawMessage
	RegisterSection("test_sender", Section{
		Save: func() (json.RawMessage, error) { return stored, nil },
		Load: func(raw json.RawMessage) error {
			if raw != nil && !json.Valid(raw) {
				return errors.New("bad")
			}
			loaded = raw
			return nil
		},
	})
	t.Cleanup(func() {
		sectionsAccess.Lock()
		delete(sections, "test_sender")
		sectionsAccess.Unlock()
	})
	tm, _ := testTelemetry(true)
	reconcile(tm, own1)
	_, blob, _ := tm.ExportState(context.Background(), 0, 0)
	next, _ := testTelemetry(true)
	if err := next.RestoreState(blob); err != nil || string(loaded) != `{"last_n":7}` {
		t.Fatal(err, string(loaded))
	}
	defer func() {
		if recover() == nil {
			t.Fatal("a repeated section name was taken")
		}
	}()
	RegisterSection("queue", Section{})
}

func TestExportStateWaitsForAChange(t *testing.T) {
	tm, _ := testTelemetry(true)
	reconcile(tm, own1)
	revision, _, _ := tm.ExportState(context.Background(), 0, 0)
	done := make(chan int64)
	go func() {
		r, _, _ := tm.ExportState(context.Background(), revision, 10*time.Second)
		done <- r
	}()
	time.Sleep(50 * time.Millisecond)
	tm.Emit("connect_attempt", nil)
	select {
	case r := <-done:
		if r == revision {
			t.Fatal("same revision")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the long poll did not answer the change")
	}
	start := time.Now()
	r, _, _ := tm.ExportState(context.Background(), revision+1, 100*time.Millisecond)
	if r != revision+1 || time.Since(start) < 100*time.Millisecond {
		t.Fatal(r, time.Since(start))
	}
}

func TestSidebarOwnershipLookupLeavesTelemetryOff(t *testing.T) {
	for _, configured := range []bool{false, true} {
		tm, _ := testTelemetry(configured)
		if own := tm.IsOwn([]string{foreign, own1}); len(own) != 2 || own[0] || !own[1] {
			t.Fatalf("configured=%v: unexpected ownership %v", configured, own)
		}
		if tm.Enabled() || len(tm.Pairs()) != 0 || tm.Status().PendingEvents != 0 {
			t.Fatalf("configured=%v: lookup changed telemetry state", configured)
		}
		if !configured && (reconcile(tm, foreign, own1) != NoChange || tm.Enabled()) {
			t.Fatal("reporting mixed subscriptions without a backend enabled telemetry")
		}
	}
}

func TestWithoutAnAddressTheStateIsEmptyAndIsOwnStillAnswers(t *testing.T) {
	tm, _ := testTelemetry(false)
	if err := tm.RestoreState([]byte("anything")); err != nil {
		t.Fatal(err)
	}
	if _, blob, err := tm.ExportState(context.Background(), 0, 0); err != nil || blob != nil {
		t.Fatal(blob, err)
	}
	if own := tm.IsOwn([]string{own1, foreign, own2}); !own[0] || own[1] || !own[2] {
		t.Fatal(own)
	}
}

func TestVersionCodeIsCrownsFormula(t *testing.T) {
	for version, want := range map[string]int64{
		"1.0.0-pre.3": 10_000_003, "1.0.0": 10_000_999, "v1.2.3-pre.12": 10_203_012, "2.4.0": 20_400_999,
		"": 0, "1.0": 0, "1.0.0-rc.1": 0, "1.0.0-pre.0": 0, "21.0.0": 0,
	} {
		if got := VersionCode(version); got != want {
			t.Fatalf("%s: %d", version, got)
		}
	}
}

// A SetDevice sent while the restore runs waits for it and applies on top: the restored switch cannot overwrite it.
func TestSetDeviceWaitsForTheRestore(t *testing.T) {
	tm, _ := testTelemetry(true)
	reconcile(tm, own1)
	release := make(chan struct{})
	loading := make(chan struct{})
	RegisterSection("test_slow", Section{
		Save: func() (json.RawMessage, error) { return json.RawMessage(`{}`), nil },
		Load: func(raw json.RawMessage) error {
			if raw != nil {
				close(loading)
				<-release
			}
			return nil
		},
	})
	t.Cleanup(func() {
		sectionsAccess.Lock()
		delete(sections, "test_slow")
		sectionsAccess.Unlock()
	})
	_, blob, _ := tm.ExportState(context.Background(), 0, 0)

	next, _ := testTelemetry(true)
	restored := make(chan error)
	go func() { restored <- next.RestoreState(blob) }()
	<-loading
	set := make(chan Transition)
	// The last own subscription is gone since the blob was stored.
	go func() { set <- reconcile(next, foreign) }()
	select {
	case <-set:
		t.Fatal("SetDevice did not wait for the restore")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-restored; err != nil {
		t.Fatal(err)
	}
	if transition := <-set; transition != TurnedOff || next.Enabled() {
		t.Fatal(transition, next.Enabled())
	}
}

// A restored body is taken as the export writes it again, so a stored body cannot grow past the limits on export.
func TestRestoredBodiesAreNormalized(t *testing.T) {
	blob := func(body string) []byte {
		return []byte(string(stateMagic) + `{"format":1,"sections":{"switch":{"enabled":true,"on_since":1,"pairs":[]},` +
			`"queue":{"seq":1,"dropped":{"age":0,"overflow":0,"rejected":0},"events":[{"id":"a","seq":1,"vc":1,"t":` + fmt.Sprint(nowT) + `,` +
			`"body":` + body + `}]}}}`)
	}
	tm, _ := testTelemetry(true)
	if err := tm.RestoreState(blob(`{ "x" : "<>" }`)); err != nil {
		t.Fatal(err)
	}
	// encoding/json escapes < and > as a backslash, u003c and u003e.
	escaped := `{"x":"` + `\` + "u003c" + `\` + "u003e" + `"}`
	if events := tm.Pending(1, MaxBytes); string(events[0].Body) != escaped || tm.queue.bytes != len(events[0].Body) {
		t.Fatal(string(events[0].Body), tm.queue.bytes)
	}
	for _, body := range []string{`[1]`, `"x"`, `null`, `{"x":"` + strings.Repeat("<", MaxEventBytes/6) + `"}`} {
		next, _ := testTelemetry(true)
		if err := next.RestoreState(blob(body)); !errors.Is(err, errBadState) {
			t.Fatal(body[:min(len(body), 20)], err)
		}
	}
}

// A blob with a good switch and a broken queue restores nothing: the switch is not half applied.
func TestABrokenQueueTakesTheSwitchWithIt(t *testing.T) {
	tm, _ := testTelemetry(true)
	pair := `{"sub":"` + SubHash("AAAA1111") + `","hwid":"TESTHWID00000001"}`
	err := tm.RestoreState([]byte(string(stateMagic) + `{"format":1,"sections":{"switch":{"enabled":true,"on_since":1,` +
		`"pairs":[` + pair + `]},"queue":{"seq":-1,"dropped":{"age":0,"overflow":0,"rejected":0},"events":[]}}}`))
	if !errors.Is(err, errBadState) || tm.Enabled() || len(tm.Pairs()) != 0 || tm.OnSince() != 0 {
		t.Fatal(err, tm.Enabled(), tm.Pairs(), tm.OnSince())
	}
}

// After a restore, events wait for the first SetDevice: until then the app version, and so vc, is unknown.
func TestEventsWaitForTheFirstSetDevice(t *testing.T) {
	tm, _ := testTelemetry(true)
	reconcile(tm, own1)
	_, blob, _ := tm.ExportState(context.Background(), 0, 0)
	next, _ := testTelemetry(true)
	if err := next.RestoreState(blob); err != nil || next.Enabled() || !next.sw.Enabled {
		t.Fatal("restore must retain the saved decision without enabling", err)
	}
	next.Emit("connect_attempt", nil)
	if next.Status().PendingEvents != 0 {
		t.Fatal("queued without a version")
	}
	reconcile(next, own1)
	next.Emit("connect_attempt", nil)
	if events := next.Pending(10, MaxBytes); len(events) != 1 || events[0].VC != 10_000_003 {
		t.Fatal(events)
	}
}

// A blob stored over 7 days ago loses its old events on restore, counted as age, before Pending gives them out.
func TestRestoreDropsWhatAgedWhileStored(t *testing.T) {
	tm, c := testTelemetry(true)
	reconcile(tm, own1)
	tm.Emit("connect_attempt", nil)
	c.now = t0.Add(6 * 24 * time.Hour)
	tm.Emit("session_end", nil)
	_, blob, _ := tm.ExportState(context.Background(), 0, 0)
	next, c := testTelemetry(true)
	c.now = t0.Add(8 * 24 * time.Hour)
	if err := next.RestoreState(blob); err != nil {
		t.Fatal(err)
	}
	if events := next.Pending(10, MaxBytes); len(events) != 1 || next.Dropped() != (Dropped{Age: 1}) {
		t.Fatal(events, next.Dropped())
	}
}

// After an update the events of the old version still go with their own vn and core.
func TestTheHeaderCarriesTheVersionOfItsEvents(t *testing.T) {
	tm, _ := testTelemetry(true)
	reconcile(tm, own1)
	tm.Emit("connect_attempt", nil)
	tm.SetDevice(subs(own1), Device{AppVersion: "1.0.0-pre.4"})
	tm.Emit("connect_attempt", nil)
	old, current := tm.Header(10_000_003), tm.Header(10_000_004)
	if old.VN != "1.0.0-pre.3" || old.Core != "1.0.0-pre.3" || current.VN != "1.0.0-pre.4" {
		t.Fatal(old.VN, old.Core, current.VN)
	}
}

// A HWID the contract refuses makes no pair: a batch with it would fail. The subscription still turns telemetry on,
// and the header then has an empty list, never null.
func TestAHWIDOutsideTheContractMakesNoPair(t *testing.T) {
	for _, hwid := range []string{"my_pc", "short", "TESTHWID 0001", strings.Repeat("A", 65)} {
		if pairs := Identities([]Subscription{{URL: own1, HWID: hwid}}, domains); len(pairs) != 0 {
			t.Fatal(hwid, pairs)
		}
	}
	tm, _ := testTelemetry(true)
	if _, transition := tm.setDevice([]Subscription{{URL: own1, HWID: "my_pc"}}, Device{}); transition != TurnedOn {
		t.Fatal(transition)
	}
	if raw, _ := json.Marshal(tm.Header(0)); !strings.Contains(string(raw), `"identities":[]`) {
		t.Fatal(string(raw))
	}
}
