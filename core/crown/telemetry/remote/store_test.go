package remote

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"
)

// Ports T/telemetry/RemoteChangeStoreTest.kt without the two-process scenarios (one core process holds the state; a
// race of goroutines stands for them), and the state across Save → Load.

func change(id int, n int64, hwid string) *Change {
	mtu := 1400
	return &Change{
		ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", id), N: n, Sub: "s", HWID: hwid, Kid: "t1",
		Settings: Settings{MTU: &mtu},
	}
}

func record() (Record, error) {
	return Record{Settings: []RecordSetting{}, Results: map[string]string{}}, nil
}

func TestAClaimStoresTheRowAndLastN(t *testing.T) {
	s := NewStore()
	c := change(1, 5, "HWID-A")
	if ok, err := s.Claim(c, 1000, 600_000, record); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if s.LastN("HWID-A") != 5 || !s.Known(c.ID) {
		t.Fatal("not stored")
	}
	row := s.Row(c.ID)
	if row == nil || !row.Pending() || row.LeaseUntil != 601_000 {
		t.Fatalf("row %+v", row)
	}
}

func TestReplayOfAKnownIdOrALowerOrEqualNIsNotClaimed(t *testing.T) {
	s := NewStore()
	if ok, _ := s.Claim(change(1, 5, "HWID-A"), 1000, 1000, record); !ok {
		t.Fatal("first claim")
	}
	writes := 0
	counting := func() (Record, error) { writes++; return record() }
	for _, c := range []*Change{change(1, 9, "HWID-A"), change(2, 5, "HWID-A"), change(3, 4, "HWID-A")} {
		if ok, _ := s.Claim(c, 2000, 1000, counting); ok {
			t.Fatalf("claimed %s n=%d", c.ID, c.N)
		}
	}
	if writes != 0 {
		t.Fatalf("%d writes", writes)
	}
	if ok, _ := s.Claim(change(4, 6, "HWID-A"), 2000, 1000, record); !ok || s.LastN("HWID-A") != 6 {
		t.Fatal("n=6 not claimed")
	}
}

func TestAFailedWriteLeavesNothing(t *testing.T) {
	s := NewStore()
	c := change(1, 5, "HWID-A")
	if ok, err := s.Claim(c, 1000, 1000, func() (Record, error) { return Record{}, fmt.Errorf("settings write failed") }); ok || err == nil {
		t.Fatal(ok, err)
	}
	if s.LastN("HWID-A") != 0 || s.Known(c.ID) {
		t.Fatal("something stored")
	}
	if ok, _ := s.Claim(c, 1000, 1000, record); !ok {
		t.Fatal("not claimed after the failure")
	}
}

// The state carried to another device (another HWID): last_n is per HWID.
func TestLastNIsPerHwidAlsoAfterTheStateMovesToAnotherDevice(t *testing.T) {
	a := NewStore()
	if ok, _ := a.Claim(change(1, 40, "HWID-A"), 1000, 1000, record); !ok {
		t.Fatal("claim")
	}
	b := NewStore()
	if err := b.Load(save(t, a)); err != nil {
		t.Fatal(err)
	}
	if b.LastN("HWID-A") != 40 || b.LastN("HWID-B") != 0 {
		t.Fatal("last_n not per HWID")
	}
	// The backend counts n per HWID: the new device's first change (n = 1) is not a replay.
	if ok, _ := b.Claim(change(2, 1, "HWID-B"), 2000, 1000, record); !ok {
		t.Fatal("n=1 of another HWID")
	}
	// A request with both pairs gets the lower last_n.
	if b.LastNFor([]string{"HWID-A", "HWID-B"}) != 1 || b.LastNFor(nil) != 0 {
		t.Fatal("last_n of a request")
	}
}

// Instead of two processes: goroutines racing for one change apply it once.
func TestRacingClaimsApplyAChangeOnce(t *testing.T) {
	s := NewStore()
	for round := 0; round < 20; round++ {
		var wg sync.WaitGroup
		var mu sync.Mutex
		writes, claims := 0, 0
		start := make(chan struct{})
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				ok, _ := s.Claim(change(1000+round, int64(100+round), "HWID-A"), 1000, 1000, func() (Record, error) {
					mu.Lock()
					writes++
					mu.Unlock()
					return record()
				})
				if ok {
					mu.Lock()
					claims++
					mu.Unlock()
				}
			}()
		}
		close(start)
		wg.Wait()
		if claims != 1 || writes != 1 {
			t.Fatalf("round %d: %d claims, %d writes", round, claims, writes)
		}
	}
	if s.LastN("HWID-A") != 119 {
		t.Fatalf("last_n %d", s.LastN("HWID-A"))
	}
}

func TestAStaleLeaseIsTakenOverOnce(t *testing.T) {
	s := NewStore()
	c := change(1, 5, "HWID-A")
	if ok, _ := s.Claim(c, 1000, 500, record); !ok {
		t.Fatal("claim")
	}
	if len(s.Stale(1200)) != 0 || !reflect.DeepEqual(s.Stale(2000), []string{c.ID}) {
		t.Fatal("stale")
	}
	if s.TakeOver(c.ID, 2000, 500) == nil {
		t.Fatal("not taken over")
	}
	if s.TakeOver(c.ID, 2000, 500) != nil {
		t.Fatal("taken over twice")
	}
	r, _ := record()
	s.Update(c.ID, r, StateDone, 0)
	if len(s.Stale(10_000)) != 0 || s.TakeOver(c.ID, 10_000, 500) != nil {
		t.Fatal("a done row resumed")
	}
}

func TestHistoryKeepsTheNewestHundredAndNeverAPendingRow(t *testing.T) {
	s := NewStore()
	for i := 1; i <= 105; i++ {
		c := change(i, int64(i), "HWID-A")
		if ok, _ := s.Claim(c, int64(i)*1000, 1000, record); !ok {
			t.Fatalf("claim %d", i)
		}
		if i != 3 {
			r, _ := record()
			s.Update(c.ID, r, StateDone, 0)
		}
	}
	rows := s.History()
	if len(rows) != MaxRows+1 || rows[0].N != 105 {
		t.Fatalf("%d rows, first n=%d", len(rows), rows[0].N)
	}
	has := func(n int64, pending bool) bool {
		for _, r := range rows {
			if r.N == n && (!pending || r.Pending()) {
				return true
			}
		}
		return false
	}
	if !has(3, true) || has(4, false) {
		t.Fatal("pruned wrong rows")
	}
	// last_n is not the history: it stays at the highest n.
	if s.LastN("HWID-A") != 105 {
		t.Fatal("last_n")
	}
}

func TestHistoryDropsRowsOlderThanNinetyDays(t *testing.T) {
	s := NewStore()
	old := change(1, 1, "HWID-A")
	s.Claim(old, 0, 1000, record)
	r, _ := record()
	s.Update(old.ID, r, StateDone, 0)
	s.Claim(change(2, 2, "HWID-A"), MaxAgeMs+1, 1000, record)
	if s.Known(old.ID) || len(s.History()) != 1 {
		t.Fatal("old row kept")
	}
}

// The trade-off of the own subscriptions' interval: a death between the claim and the effects leaves the row pending;
// the first resume after the lease runs the effects again (the clear among them) and the actions without a result.
func TestADeathAfterTheClaimRepeatsTheIntervalClearAndOnlyTheActionsLeft(t *testing.T) {
	s := NewStore()
	c := change(1, 5, "HWID-A")
	rec := Record{
		Settings: []RecordSetting{{Key: "sub_auto_update", Before: json.RawMessage("-30"), After: json.RawMessage("120")}},
		Actions:  ActionsJSON([]Action{{Action: ActionUpdateSubscription}, {Action: ActionReconnect}}),
		Results:  map[string]string{},
	}
	if ok, _ := s.Claim(c, 1000, 600_000, func() (Record, error) { return rec, nil }); !ok {
		t.Fatal("claim")
	}
	// Death 1: right after the claim. Nothing resumes inside the lease.
	if len(s.Stale(1000+599_000)) != 0 {
		t.Fatal("stale inside the lease")
	}
	first := s.TakeOver(c.ID, 1000+600_001, 600_000)
	if first == nil {
		t.Fatal("not taken over")
	}
	left := RemainingOf(first.Record)
	if !left.Effects || !left.OwnIntervals || !reflect.DeepEqual(left.Actions, []string{ActionUpdateSubscription, ActionReconnect}) {
		t.Fatalf("remaining %+v", left)
	}
	// The resumed run ends its effects and the first action, then dies too.
	first.Record.Effects = true
	first.Record.Results[ActionUpdateSubscription] = ResultStarted
	s.Update(c.ID, first.Record, StatePending, 601_001+600_000)
	second := s.TakeOver(c.ID, 601_001+600_001, 600_000)
	if second == nil {
		t.Fatal("not taken over again")
	}
	left = RemainingOf(second.Record)
	if left.Effects || left.OwnIntervals || !reflect.DeepEqual(left.Actions, []string{ActionReconnect}) {
		t.Fatalf("remaining %+v", left)
	}
	// Done: nothing is resumed again.
	second.Record.Results[ActionReconnect] = ResultServiceOff
	s.Update(c.ID, second.Record, StateDone, 0)
	if len(s.Stale(1<<62)) != 0 || s.LastN("HWID-A") != 5 {
		t.Fatal("resumed after done")
	}
}

// --- the state across Save → Load

func TestStateSurvivesSaveLoadAndAReplayIsStillRejected(t *testing.T) {
	sg := newSigner(t)
	state := NewStore()
	check := func(store *Store, signed SignedChange) Verdict {
		cs := checkState(t, sg.client)
		cs.LastN, cs.Known = store.LastN, store.Known
		return Check(signed, cs)
	}
	signed := sg.sign(sg.payload(json.RawMessage(`{"mtu":1400}`), nil))
	v := check(state, signed)
	if !v.Accepted() {
		t.Fatalf("rejected %s", v.Reason)
	}
	p := PlanFor(signed, v)
	if ok, err := state.Claim(p.Change, sg.client.NowMs, LeaseMs, record); !ok || err != nil {
		t.Fatal(ok, err)
	}
	r := state.Row(p.ChangeID).Record
	r.Status = StatusApplied
	state.Update(p.ChangeID, r, StateDone, 0)
	// A rejection reported before the restart stays reported.
	bad := SignedChange{Kid: "t1", Payload: "e30=", Sig: "x"}
	rejected := PlanFor(bad, check(state, bad))
	if !state.ReportRejected(rejected, sg.client.NowMs, queued) {
		t.Fatal("first rejection not reported")
	}

	blob := save(t, state)
	restored := NewStore()
	if err := restored.Load(blob); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored.History(), state.History()) || !reflect.DeepEqual(restored.LastNRows(), state.LastNRows()) {
		t.Fatal("state differs after Load")
	}
	if string(save(t, restored)) != string(blob) {
		t.Fatal("Save after Load differs")
	}
	// The same change again: a replay (by n and by id).
	if v := check(restored, signed); v.Reason != ReasonReplay {
		t.Fatalf("after restore: %q", v.Reason)
	}
	// A replay of a known id is never reported.
	if restored.ReportRejected(PlanFor(signed, check(restored, signed)), sg.client.NowMs, queued) {
		t.Fatal("replay of a known id reported")
	}
	if restored.ReportRejected(rejected, sg.client.NowMs+1000, queued) {
		t.Fatal("rejection reported twice")
	}
	// A new change after it is accepted.
	if v := check(restored, sg.sign(sg.payload(json.RawMessage(`{"mtu":1500}`), nil))); !v.Accepted() {
		t.Fatalf("next change: %s", v.Reason)
	}
}

func TestABrokenStateIsRefusedAndTheStateStays(t *testing.T) {
	s := NewStore()
	s.Claim(change(1, 5, "HWID-A"), 1000, 1000, record)
	before := save(t, s)
	for _, blob := range []string{
		"",
		"{",
		`[]`,
		`{"v":2,"last_n":[],"history":[],"rejected":{}}`,
		`{"v":1,"last_n":[{"hwid":"","last_n":3}],"history":[],"rejected":{}}`,
		`{"v":1,"last_n":[{"hwid":"H","last_n":3},{"hwid":"H","last_n":4}],"history":[],"rejected":{}}`,
		`{"v":1,"last_n":[],"history":[{"id":"not-a-uuid","n":1,"state":"done"}],"rejected":{}}`,
		`{"v":1,"last_n":[],"history":[{"id":"00000000-0000-4000-8000-000000000001","n":1,"state":"lost"}],"rejected":{}}`,
	} {
		if err := s.Load([]byte(blob)); err == nil {
			t.Errorf("%q accepted", blob)
		}
	}
	if string(save(t, s)) != string(before) {
		t.Fatal("state changed by a refused blob")
	}
	empty := NewStore()
	if err := empty.Load(save(t, NewStore())); err != nil || len(empty.History()) != 0 {
		t.Fatal("empty state", err)
	}
}

func TestAtMostTwentyNewRejectionsADay(t *testing.T) {
	s := NewStore()
	now := int64(100 * dayMs)
	rejected := func(i int, reason string) Plan {
		return Plan{ChangeID: fmt.Sprintf("00000000-0000-4000-8000-%012d", i), Status: StatusRejected, Reasons: []string{reason}}
	}
	for i := 0; i < RejectedPerDay; i++ {
		if !s.ReportRejected(rejected(i, ReasonBadSignature), now+int64(i), queued) {
			t.Fatalf("rejection %d not reported", i)
		}
	}
	if s.ReportRejected(rejected(99, ReasonExpired), now+100, queued) {
		t.Fatal("21st rejection reported")
	}
	// One per change and reason: the same change with another reason is a new one.
	if s.ReportRejected(rejected(0, ReasonBadSignature), now+dayMs+1, queued) {
		t.Fatal("same change and reason reported twice")
	}
	if !s.ReportRejected(rejected(0, ReasonExpired), now+dayMs+1, queued) {
		t.Fatal("another reason of the same change not reported the next day")
	}
	// Stepping the clock back earns no new slots: the keys up to a day ahead still count.
	back := NewStore()
	for i := 0; i < RejectedPerDay; i++ {
		back.ReportRejected(rejected(i, ReasonBadSignature), now, queued)
	}
	if back.ReportRejected(rejected(50, ReasonBadSignature), now-dayMs/2, queued) {
		t.Fatal("a clock stepped back earned a slot")
	}
	// Not a rejection, nothing to report.
	if s.ReportRejected(Plan{ChangeID: "x", Status: StatusApplied}, now, queued) {
		t.Fatal("an applied plan reported as rejected")
	}
}

func queued() bool { return true }

func save(t *testing.T, s *Store) []byte {
	t.Helper()
	data, err := s.Save()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A result that could not be queued is not remembered and uses no slot: the next serve of the change reports it.
func TestARejectionNotQueuedIsReportedLater(t *testing.T) {
	s := NewStore()
	p := Plan{ChangeID: "00000000-0000-4000-8000-000000000001", Status: StatusRejected, Reasons: []string{ReasonExpired}}
	for i := 0; i < RejectedPerDay+5; i++ {
		if s.ReportRejected(p, 1000, func() bool { return false }) {
			t.Fatal("reported though not queued")
		}
	}
	calls := 0
	if !s.ReportRejected(p, 2000, func() bool { calls++; return true }) || calls != 1 {
		t.Fatal("not reported once queued")
	}
	if s.ReportRejected(p, 3000, func() bool { calls++; return true }) || calls != 1 {
		t.Fatal("queued twice")
	}
}

// The rows the store gives are copies: changing one changes nothing stored until Update, and a Save running at the
// same time reads only the store's own maps.
func TestRowsAreCopies(t *testing.T) {
	s := NewStore()
	c := change(1, 5, "HWID-A")
	rec := RecordFor(Plan{Kid: "t1", Change: c})
	if ok, _ := s.Claim(c, 1000, 500, func() (Record, error) { return rec, nil }); !ok {
		t.Fatal("claim")
	}
	rec.Results["reconnect"] = ResultDone
	row := s.TakeOver(c.ID, 2000, 500)
	row.Record.Results["send_log"] = ResultDone
	row.Record.Unapplied = append(row.Record.Unapplied, "x")
	s.History()[0].Record.Results["run_repair"] = ResultDone
	if got := s.Row(c.ID).Record; len(got.Results) != 0 || len(got.Unapplied) != 0 {
		t.Fatalf("stored record changed: %+v", got)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			s.Save()
		}
	}()
	for i := 0; i < 200; i++ {
		row.Record.Results[fmt.Sprint(i)] = ResultDone
	}
	<-done
	s.Update(c.ID, row.Record, StatePending, 0)
	if len(s.Row(c.ID).Record.Results) != 201 {
		t.Fatal("Update not stored")
	}
}

// A record value that is not JSON makes Save fail instead of giving bytes Load refuses.
func TestSaveFailsOnARecordThatIsNotJSON(t *testing.T) {
	s := NewStore()
	c := change(1, 5, "HWID-A")
	s.Claim(c, 1000, 500, func() (Record, error) {
		return Record{Settings: []RecordSetting{{Key: "mtu", Before: json.RawMessage("{bad")}}}, nil
	})
	if data, err := s.Save(); err == nil {
		t.Fatalf("saved %s", data)
	}
}

// A resumed change gives the same result as the first run: kid, reasons and the settings not applied are in the
// record.
func TestAResumedChangeKeepsWhatItsResultNeeds(t *testing.T) {
	p := plan(t, `{"traffic_mode":"apps","mtu":1400}`, `[{"action":"reconnect"}]`)
	s := NewStore()
	if ok, _ := s.Claim(p.Change, 1000, 500, func() (Record, error) { return RecordFor(p), nil }); !ok {
		t.Fatal("claim")
	}
	row := s.TakeOver(p.ChangeID, 2000, 500)
	r := row.Record
	if r.Kid != "t1" || !reflect.DeepEqual(r.Reasons, []string{ReasonNotRemote}) || !reflect.DeepEqual(r.Unapplied, []string{"traffic_mode:not_remote"}) {
		t.Fatalf("record %+v", r)
	}
	if left := RemainingOf(r); !reflect.DeepEqual(left.Actions, []string{ActionReconnect}) {
		t.Fatalf("remaining %+v", left)
	}
	status, skipped := Outcome(r.Unapplied, map[string]string{ActionReconnect: ResultDone})
	if status != StatusPartiallySkipped || !reflect.DeepEqual(skipped, []string{"traffic_mode:not_remote"}) {
		t.Fatalf("outcome %s %v", status, skipped)
	}
}
