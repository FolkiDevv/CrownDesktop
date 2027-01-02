package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
)

// Fail the next write to one file, leaving its previous contents untouched.
type failingFiles struct {
	*memFiles
	fail string
}

func (f *failingFiles) Save(name string, data []byte) error {
	if name == f.fail {
		f.fail = ""
		return errors.New("synthetic write failure")
	}
	return f.memFiles.Save(name, data)
}

type claimApplier struct {
	*fakeApplier
	check func()
}

func (a *claimApplier) ApplySettings(ctx context.Context, data json.RawMessage) ([]string, bool, error) {
	a.check()
	return a.fakeApplier.ApplySettings(ctx, data)
}

func TestClaimAtSavedRevisionMustReachDiskBeforeApply(t *testing.T) {
	var journal []string
	files := &failingFiles{memFiles: newFiles(nil)}
	check := func() {
		t.Helper()
		if data, err := files.Load(StateFile); err != nil || string(data) != "claimed" {
			t.Fatalf("claim missing on disk: %q, %v", data, err)
		}
	}
	a := &claimApplier{&fakeApplier{journal: &journal}, check}
	s := newService(t, files, a, nil)
	revision := int64(4)
	core := &fakeCore{journal: &journal}
	core.export = func(context.Context, int64, time.Duration) (int64, []byte, error) { return revision, core.state, nil }
	s.active = &coreRun{Core: core, saved: -1}
	if err := s.save(s.active, 4, []byte("before")); err != nil {
		t.Fatal(err)
	}
	core.state = []byte("claimed")
	s.handle(t.Context(), core, change())
	if a.settings != 1 || len(core.answers) != 1 {
		t.Fatal("did not retry claim")
	}
	for _, late := range []int64{4, 3} {
		if err := s.save(s.active, late, []byte("late")); err != nil {
			t.Fatal(err)
		}
		check()
	}
}

func TestClaimWaitsForUsableExport(t *testing.T) {
	var journal []string
	files := &failingFiles{memFiles: newFiles(nil)}
	app := &fakeApplier{journal: &journal}
	s := newService(t, files, app, nil)
	revision := int64(4)
	core := &fakeCore{journal: &journal}
	core.export = func(context.Context, int64, time.Duration) (int64, []byte, error) {
		return revision, core.state, nil
	}
	s.active = &coreRun{Core: core, saved: -1}
	if err := s.save(s.active, 4, []byte("before")); err != nil {
		t.Fatal(err)
	}
	// Empty, stale and failed exports cannot authorize an application.
	s.handle(t.Context(), core, change())
	revision, core.state = 3, []byte("stale")
	s.handle(t.Context(), core, change())
	revision, core.state, files.fail = 4, []byte("claimed"), StateFile
	s.handle(t.Context(), core, change())
	if _, ok := s.ledger.get(changeID); ok || app.settings != 0 || len(core.answers) != 0 {
		t.Fatal("applied without durable claim")
	}
	if data, _ := files.Load(StateFile); string(data) != "before" {
		t.Fatal("lost prior state")
	}
	s.handle(t.Context(), core, change())
	if app.settings != 1 || len(core.answers) != 1 {
		t.Fatal("did not retry claim")
	}
}

func TestLedgerWriteFailureDoesNotPublishOrEvict(t *testing.T) {
	files := &failingFiles{memFiles: newFiles(nil)}
	s := newService(t, files, nil, nil)
	l := s.ledger
	for i := range maxLedger {
		l.entries[fmt.Sprint(i)] = &entry{At: int64(i), Steps: map[string]string{}}
	}
	if err := l.put("0", *l.entries["0"]); err != nil {
		t.Fatal(err)
	}
	files.fail = LedgerFile
	calls := 0
	act := func() (string, error) { calls++; return remote.ResultDone, nil }
	e := entry{At: maxLedger, Steps: map[string]string{}}
	if s.step(changeID, &e, "reconnect", act) || calls != 0 {
		t.Fatal("ran before step marker")
	}
	disk, err := loadLedger(files)
	if err != nil || !reflect.DeepEqual(l.entries, disk.entries) {
		t.Fatal("unwritten marker or eviction published", err)
	}
	if _, ok := l.get(changeID); ok {
		t.Fatal("failed write retained")
	}
	next := entry{At: maxLedger, Steps: map[string]string{}}
	if !s.step(changeID, &next, "reconnect", act) || calls != 1 || next.Steps["reconnect"] != remote.ResultDone {
		t.Fatal("step did not run on retry")
	}
	if len(l.entries) != maxLedger || l.entries["0"] != nil {
		t.Fatal("eviction on successful write")
	}
}

func TestFailedStepResultKeepsDurableStartedMarker(t *testing.T) {
	files := &failingFiles{memFiles: newFiles(nil)}
	s := newService(t, files, nil, nil)
	e := entry{Steps: map[string]string{}}
	calls := 0
	act := func() (string, error) { calls++; files.fail = LedgerFile; return remote.ResultDone, nil }
	if s.step(changeID, &e, "reconnect", act) {
		t.Fatal("result unexpectedly saved")
	}
	next, ok := s.ledger.get(changeID)
	if !ok || next.Steps["reconnect"] != stepStarted {
		t.Fatal("lost durable start marker")
	}
	if !s.step(changeID, &next, "reconnect", act) || calls != 1 || next.Steps["reconnect"] != remote.ResultUnavailable {
		t.Fatal("uncertain action repeated")
	}
}

// A scripted sender exposes the sequence of accepted bundles and answers.
// The real long poll remains blocked until Run ends.
type replayCore struct {
	*fakeCore
	replies []sender.RemoteChanges
	cancel  context.CancelFunc
	send    func(sender.LogRequest) (sender.LogResult, error)
	answer  func(sender.RemoteResult) error
}

func (c *replayCore) RemoteChanges(ctx context.Context, _ int64, _ time.Duration) (sender.RemoteChanges, error) {
	if len(c.replies) == 0 {
		c.cancel()
		return sender.RemoteChanges{}, ctx.Err()
	}
	reply := c.replies[0]
	c.replies = c.replies[1:]
	return reply, nil
}

func (c *replayCore) SendLog(_ context.Context, r sender.LogRequest) (sender.LogResult, error) {
	return c.send(r)
}
func (c *replayCore) RemoteChangeResult(r sender.RemoteResult) error { return c.answer(r) }

func (c *replayCore) run(t *testing.T, s *Service) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c.cancel = cancel
	if err := s.Run(ctx, c); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestRenewedBundleBeforeReplayedAnswer(t *testing.T) {
	for _, answered := range []bool{false, true} {
		t.Run(fmt.Sprintf("answered=%t", answered), func(t *testing.T) {
			files := &failingFiles{memFiles: newFiles(nil)}
			var journal []string
			app := &fakeApplier{journal: &journal}
			notices := 0
			service := func() *Service { return newService(t, files, app, func(Notice, bool) { notices++ }) }
			first := &fakeCore{journal: &journal, polled: make(chan struct{}, 1), redeliver: 1, state: []byte("claim"), changes: []sender.RemoteChange{change()}, logRequest: changeID}
			run(t, service(), first)
			if !answered {
				// Restart after writing the last step, before recording the answer.
				l, err := loadLedger(files)
				if err != nil {
					t.Fatal(err)
				}
				e, _ := l.get(changeID)
				e.Answer = nil
				if err := l.put(changeID, e); err != nil {
					t.Fatal(err)
				}
				notices = 0
			}
			renew := sender.RemoteChanges{Revision: 1, Changes: first.changes, LogRequest: changeID}
			retry := renew
			retry.Revision, retry.LogRequest = 2, ""
			c := &replayCore{fakeCore: &fakeCore{journal: &journal}, replies: []sender.RemoteChanges{renew, renew, retry, retry}}
			var events []string
			c.send = func(r sender.LogRequest) (sender.LogResult, error) {
				if r.Reason != "remote" || r.RemoteChangeID != changeID {
					t.Fatal("wrong request")
				}
				if len(events) == 0 {
					events = append(events, "refused")
					return sender.LogResult{Outcome: sender.LogUnavailable}, nil
				}
				events = append(events, "taken")
				files.fail = LedgerFile // the following poll no longer asks for a log
				return sender.LogResult{ID: "replacement", Outcome: sender.LogQueued}, nil
			}
			c.answer = func(r sender.RemoteResult) error {
				if len(c.replies) > 1 || r.LogID != "replacement" || r.Status != remote.StatusApplied {
					t.Fatal("premature or stale answer", r)
				}
				disk, err := loadLedger(files)
				if err != nil {
					t.Fatal(err)
				}
				e, ok := disk.get(changeID)
				if !ok || e.Answer == nil || e.Answer.LogID != r.LogID || e.LogID != r.LogID {
					t.Fatal("answer not durable")
				}
				events = append(events, "answer")
				return nil
			}
			c.run(t, service())
			if !slices.Equal(events, []string{"refused", "taken", "answer", "answer"}) || app.settings != 1 || app.acts["reconnect"] != 1 || notices != 1 {
				t.Fatalf("events %v, settings %d, actions %v, notices %d", events, app.settings, app.acts, notices)
			}
		})
	}
}

func TestEvictedBundleAfterUnacceptedAnswer(t *testing.T) {
	var journal []string
	app := &fakeApplier{journal: &journal}
	s := newService(t, newFiles(nil), app, nil)
	request := sender.RemoteChanges{Revision: 1, Changes: []sender.RemoteChange{change()}, LogRequest: changeID}
	evicted := request
	evicted.Revision += 2 // the sender advanced once for taking the bundle and again for eviction
	c := &replayCore{fakeCore: &fakeCore{journal: &journal, state: []byte("claim")}, replies: []sender.RemoteChanges{request, request, evicted, evicted}}
	sends, answers := 0, 0
	c.send = func(r sender.LogRequest) (sender.LogResult, error) {
		sends++
		return sender.LogResult{ID: fmt.Sprint(sends), Outcome: sender.LogQueued}, nil
	}
	c.answer = func(r sender.RemoteResult) error {
		answers++
		if len(c.replies) >= 2 {
			if r.LogID != "1" {
				t.Fatal("duplicate upload during answer retry")
			}
			return errors.New("answer not accepted")
		}
		if r.LogID != "2" {
			t.Fatal("failed to replace evicted log")
		}
		return nil
	}
	c.run(t, s)
	if sends != 2 || answers != 8 || app.settings != 1 || app.acts["reconnect"] != 1 {
		t.Fatalf("uploads=%d replies=%d settings=%d actions=%v", sends, answers, app.settings, app.acts)
	}
}

func TestOnlyFirstMissingLogNamedPerPoll(t *testing.T) {
	var journal []string
	s := newService(t, newFiles(nil), &fakeApplier{journal: &journal}, nil)
	first, second, unrelated := change(), change(), change()
	second.ID = "22222222-2222-4333-8444-555555555555"
	unrelated.ID = "33333333-2222-4333-8444-555555555555"
	unrelated.Actions = nil
	for _, ch := range []sender.RemoteChange{first, second} {
		e := entry{Steps: map[string]string{remote.ActionSendLog: remote.ResultDone}, Answer: &sender.RemoteResult{ChangeID: ch.ID, Status: remote.StatusApplied}}
		if err := s.ledger.put(ch.ID, e); err != nil {
			t.Fatal(err)
		}
	}
	c := &replayCore{fakeCore: &fakeCore{journal: &journal, state: []byte("claims")}, replies: []sender.RemoteChanges{
		{Revision: 1, Changes: []sender.RemoteChange{first, second, unrelated}, LogRequest: first.ID},
		{Revision: 2, Changes: []sender.RemoteChange{second}, LogRequest: second.ID},
	}}
	var events []string
	c.send = func(r sender.LogRequest) (sender.LogResult, error) {
		events = append(events, "send "+r.RemoteChangeID)
		return sender.LogResult{ID: "new", Outcome: sender.LogQueued}, nil
	}
	c.answer = func(r sender.RemoteResult) error {
		events = append(events, "answer "+r.ChangeID)
		return nil
	}
	c.run(t, s)
	if !slices.Equal(events, []string{"send " + first.ID, "answer " + first.ID, "answer " + unrelated.ID, "send " + second.ID, "answer " + second.ID}) {
		t.Fatal(events)
	}
}

func TestRenewalRequiresTheLogAction(t *testing.T) {
	var journal []string
	files := newFiles(nil)
	app := &fakeApplier{journal: &journal}
	s := newService(t, files, app, nil)
	e := entry{Steps: map[string]string{remote.ActionSendLog: remote.ResultDone}, Answer: &sender.RemoteResult{ChangeID: changeID, Status: remote.StatusApplied}}
	if err := s.ledger.put(changeID, e); err != nil {
		t.Fatal(err)
	}
	ch := change()
	ch.Actions = nil
	core := &fakeCore{journal: &journal, polled: make(chan struct{}, 1), changes: []sender.RemoteChange{ch}, logRequest: changeID, redeliver: 1}
	run(t, s, core)
	if app.settings != 0 || index(journal, "send-log:"+changeID) >= 0 {
		t.Fatal("sent a log without a matching action")
	}
}
