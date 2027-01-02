package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"time"

	ctel "ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
)

// memFiles is Files in memory; journal records the writes in order.
type memFiles struct {
	mu      sync.Mutex
	data    map[string][]byte
	loadErr error
	journal *[]string
}

func newFiles(journal *[]string) *memFiles {
	return &memFiles{data: map[string][]byte{}, journal: journal}
}

func (m *memFiles) Load(name string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadErr != nil && name == StateFile {
		return nil, m.loadErr
	}
	d, ok := m.data[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return append([]byte(nil), d...), nil
}

func (m *memFiles) Save(name string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[name] = append([]byte(nil), data...)
	if m.journal != nil && name == StateFile {
		*m.journal = append(*m.journal, "save-state")
	}
	return nil
}

// fakeCore serves the given changes on every poll until they are answered once each (answers counts them).
type fakeCore struct {
	mu         sync.Mutex
	journal    *[]string
	changes    []sender.RemoteChange
	logRequest string
	export     func(ctx context.Context, known int64, wait time.Duration) (int64, []byte, error)
	redeliver  int
	answers    []sender.RemoteResult
	state      []byte
	polled     chan struct{}
}

func (f *fakeCore) log(s string) {
	f.mu.Lock()
	*f.journal = append(*f.journal, s)
	f.mu.Unlock()
}

func (f *fakeCore) RestoreState(data []byte) error {
	f.log("restore:" + string(data))
	return nil
}

func (f *fakeCore) ExportState(ctx context.Context, known int64, wait time.Duration) (int64, []byte, error) {
	if f.export != nil {
		return f.export(ctx, known, wait)
	}
	if wait > 0 {
		<-ctx.Done()
		return 0, nil, ctx.Err()
	}
	return 1, f.state, nil
}

func (f *fakeCore) SetDevice(subs []ctel.Subscription, _ ctel.Device) (bool, error) {
	f.log(fmt.Sprintf("set-device:%d", len(subs)))
	return true, nil
}

func (f *fakeCore) RemoteChanges(ctx context.Context, known int64, wait time.Duration) (sender.RemoteChanges, error) {
	f.mu.Lock()
	*f.journal = append(*f.journal, "poll")
	n := f.redeliver
	if n > 0 {
		f.redeliver--
	}
	f.mu.Unlock()
	if n == 0 {
		select {
		case f.polled <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return sender.RemoteChanges{}, ctx.Err()
	}
	return sender.RemoteChanges{Revision: known + 1, Changes: f.changes, LogRequest: f.logRequest}, nil
}

func (f *fakeCore) RemoteChangeResult(r sender.RemoteResult) error {
	f.mu.Lock()
	f.answers = append(f.answers, r)
	f.mu.Unlock()
	return nil
}

func (f *fakeCore) SendLog(_ context.Context, r sender.LogRequest) (sender.LogResult, error) {
	f.log("send-log:" + r.RemoteChangeID)
	return sender.LogResult{ID: "log-1", Outcome: sender.LogQueued}, nil
}

func (f *fakeCore) Record(string, []byte) (bool, error) { return true, nil }

type fakeApplier struct {
	mu       sync.Mutex
	journal  *[]string
	settings int
	acts     map[string]int
	fail     map[string]bool
}

func (a *fakeApplier) ApplySettings(_ context.Context, raw json.RawMessage) ([]string, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.settings++
	*a.journal = append(*a.journal, "apply-settings")
	return nil, true, nil
}

func (a *fakeApplier) Act(_ context.Context, action string, _ *remote.Server, reloaded bool) (string, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.acts == nil {
		a.acts = map[string]int{}
	}
	a.acts[action]++
	*a.journal = append(*a.journal, "act:"+action)
	if a.fail[action] {
		return "", false, errors.New("boom")
	}
	return remote.ResultDone, false, nil
}

func (a *fakeApplier) SupportLog(context.Context) ([]byte, []string, error) {
	return []byte("log"), nil, nil
}

const changeID = "11111111-2222-4333-8444-555555555555"

func change() sender.RemoteChange {
	return sender.RemoteChange{
		ID: changeID, N: 3, Settings: json.RawMessage(`{"mtu":1400}`),
		Actions: json.RawMessage(`[{"action":"reconnect"},{"action":"send_log"}]`),
	}
}

// run serves core until it polls with nothing left, then stops it.
func run(t *testing.T, s *Service, core *fakeCore) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, core) }()
	select {
	case <-core.polled:
	case err := <-done:
		t.Fatalf("Run ended early: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("no idle poll")
	}
	cancel()
	<-done
}

func newService(t *testing.T, files Files, applier Applier, notify func(Notice, bool)) *Service {
	t.Helper()
	s, err := New(Options{
		Files: files, Applier: applier, Notify: notify, Retry: time.Millisecond,
		Subscriptions: func() []ctel.Subscription { return []ctel.Subscription{{URL: "https://sub.test/abc", HWID: "hw"}} },
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRunRestoresThenSetsDeviceThenPolls(t *testing.T) {
	var journal []string
	files := newFiles(&journal)
	files.data[StateFile] = []byte("blob")
	core := &fakeCore{journal: &journal, polled: make(chan struct{}, 1)}
	run(t, newService(t, files, &fakeApplier{journal: &journal}, nil), core)
	want := []string{"restore:blob", "set-device:1", "poll"}
	if len(journal) < 3 || strings.Join(journal[:3], ",") != strings.Join(want, ",") {
		t.Fatalf("order %v, want %v first", journal, want)
	}
}

func TestUnreadableStateIsNeitherRestoredNorOverwritten(t *testing.T) {
	var journal []string
	files := newFiles(&journal)
	files.loadErr = errors.New("access denied")
	core := &fakeCore{journal: &journal, polled: make(chan struct{}, 1)}
	s := newService(t, files, &fakeApplier{journal: &journal}, nil)
	err := s.Run(context.Background(), core)
	if !errors.Is(err, ErrStateUnreadable) {
		t.Fatalf("Run: %v", err)
	}
	if len(journal) != 0 {
		t.Fatalf("calls after an unreadable state: %v", journal)
	}
	if err := s.SaveNow(context.Background()); err == nil {
		t.Fatal("SaveNow wrote the state of a core that did not restore it")
	}
}

func TestDoubleDeliveredChangeIsAppliedOnce(t *testing.T) {
	var journal []string
	files := newFiles(&journal)
	applier := &fakeApplier{journal: &journal}
	core := &fakeCore{journal: &journal, polled: make(chan struct{}, 1), changes: []sender.RemoteChange{change()}, redeliver: 2, state: []byte("claimed")}
	core.logRequest = changeID
	notices := 0
	s := newService(t, files, applier, func(n Notice, notify bool) {
		notices++
		if !notify {
			t.Error("a change of mtu notifies")
		}
	})
	run(t, s, core)
	if n := strings.Count(strings.Join(journal, ","), "send-log:"+changeID); n != 1 {
		t.Fatalf("queued %d logs for one change: %v", n, journal)
	}
	if applier.settings != 1 || applier.acts["reconnect"] != 1 {
		t.Fatalf("applied %d settings, %d reconnects", applier.settings, applier.acts["reconnect"])
	}
	if len(core.answers) != 2 || core.answers[0].Status != remote.StatusApplied || core.answers[0].LogID != "log-1" {
		t.Fatalf("answers %+v", core.answers)
	}
	if fmt.Sprint(core.answers[0]) != fmt.Sprint(core.answers[1]) {
		t.Fatalf("the second answer differs: %+v", core.answers)
	}
	if notices != 1 {
		t.Fatalf("%d notices", notices)
	}
	// The claim is on disk before the change is applied.
	save, apply := index(journal, "save-state"), index(journal, "apply-settings")
	if save < 0 || apply < 0 || save > apply {
		t.Fatalf("state saved at %d, applied at %d: %v", save, apply, journal)
	}
	if string(files.data[StateFile]) != "claimed" {
		t.Fatalf("state %q", files.data[StateFile])
	}
}

func TestSeparateLogRequestStillSent(t *testing.T) {
	var journal []string
	core := &fakeCore{journal: &journal, polled: make(chan struct{}, 1), changes: []sender.RemoteChange{change()},
		redeliver: 1, state: []byte("claimed"), logRequest: "other"}
	run(t, newService(t, newFiles(nil), &fakeApplier{journal: &journal}, nil), core)
	if index(journal, "send-log:other") < 0 {
		t.Fatalf("missed separate log request: %v", journal)
	}
}

func TestRestartInTheMiddleOfAChangeDoesNotApplyAStepTwice(t *testing.T) {
	var journal []string
	files := newFiles(&journal)
	// The first process stopped while the reconnect ran: the settings ended, the reconnect began.
	l, _ := loadLedger(files)
	if err := l.put(changeID, entry{At: 1, Steps: map[string]string{stepSettings: remote.ResultDone, "reconnect": stepStarted}}); err != nil {
		t.Fatal(err)
	}
	applier := &fakeApplier{journal: &journal}
	core := &fakeCore{journal: &journal, polled: make(chan struct{}, 1), changes: []sender.RemoteChange{change()}, redeliver: 1}
	run(t, newService(t, files, applier, nil), core)
	if applier.settings != 0 || applier.acts["reconnect"] != 0 {
		t.Fatalf("applied again: %d settings, %d reconnects", applier.settings, applier.acts["reconnect"])
	}
	if index(journal, "send-log:"+changeID) < 0 {
		t.Fatalf("the step not begun did not run: %v", journal)
	}
	if len(core.answers) != 1 || core.answers[0].Status != remote.StatusPartiallySkipped ||
		strings.Join(core.answers[0].Skipped, ",") != "reconnect:unavailable" {
		t.Fatalf("answers %+v", core.answers)
	}
}

func TestRestartAfterApplyBeforeAnswerAnswersWithoutApplying(t *testing.T) {
	var journal []string
	files := newFiles(&journal)
	l, _ := loadLedger(files)
	steps := map[string]string{stepSettings: remote.ResultDone, "reconnect": remote.ResultDone, "send_log": remote.ResultDone}
	if err := l.put(changeID, entry{At: 1, Steps: steps, LogID: "log-0"}); err != nil {
		t.Fatal(err)
	}
	applier := &fakeApplier{journal: &journal}
	core := &fakeCore{journal: &journal, polled: make(chan struct{}, 1), changes: []sender.RemoteChange{change()}, redeliver: 1}
	run(t, newService(t, files, applier, nil), core)
	if applier.settings != 0 || len(applier.acts) != 0 || index(journal, "send-log:"+changeID) >= 0 {
		t.Fatalf("applied again: %v", journal)
	}
	if len(core.answers) != 1 || core.answers[0].Status != remote.StatusApplied || core.answers[0].LogID != "log-0" {
		t.Fatalf("answers %+v", core.answers)
	}
}

func TestFailedActionIsUnavailableAndNotRetried(t *testing.T) {
	var journal []string
	files := newFiles(&journal)
	applier := &fakeApplier{journal: &journal, fail: map[string]bool{"reconnect": true}}
	core := &fakeCore{journal: &journal, polled: make(chan struct{}, 1), changes: []sender.RemoteChange{change()}, redeliver: 2, state: []byte("claimed")}
	run(t, newService(t, files, applier, nil), core)
	if applier.acts["reconnect"] != 1 {
		t.Fatalf("%d reconnects", applier.acts["reconnect"])
	}
	if core.answers[0].Status != remote.StatusPartiallySkipped {
		t.Fatalf("answers %+v", core.answers)
	}
}

func TestDelayedPollCannotOverwriteSaveNow(t *testing.T) {
	var journal []string
	files := newFiles(nil)
	s := newService(t, files, nil, nil)
	core := &fakeCore{journal: &journal}
	ready, release, saved := make(chan struct{}), make(chan struct{}), make(chan struct{})
	core.export = func(ctx context.Context, known int64, wait time.Duration) (int64, []byte, error) {
		if wait == 0 {
			return 5, []byte("new"), nil
		}
		if known == -1 {
			close(ready)
			select {
			case <-release:
			case <-ctx.Done():
				return 0, nil, ctx.Err()
			}
			return 4, []byte("old"), nil
		}
		close(saved)
		<-ctx.Done()
		return 0, nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, core) }()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("no poll")
	}
	previous, err := s.restoredCore()
	if err != nil {
		t.Fatal(err)
	}
	err = s.SaveNow(ctx)
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-saved:
	case <-ctx.Done():
		t.Fatal("poll did not resume")
	}
	cancel()
	<-done
	if data, _ := files.Load(StateFile); string(data) != "new" {
		t.Fatalf("delayed poll replaced newer state with %q", data)
	}
	// A restarted core can reuse the adapter and count from 1. Its predecessor can no longer write.
	core.export = nil
	core.polled, core.state = make(chan struct{}, 1), []byte("restart")
	core.changes, core.redeliver = []sender.RemoteChange{{ID: changeID}}, 1
	s.o.Notify = func(Notice, bool) {
		if err := s.save(previous, 6, []byte("late")); !errors.Is(err, errNotRestored) {
			t.Errorf("previous run could still write: %v", err)
		}
	}
	run(t, s, core)
	if data, _ := files.Load(StateFile); string(data) != "restart" {
		t.Fatalf("next core could not save revision 1: %q", data)
	}
}

func TestNullLedgerAcceptsNextChange(t *testing.T) {
	files := newFiles(nil)
	files.data[LedgerFile] = []byte("null")
	l, err := loadLedger(files)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.put(changeID, entry{Steps: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := loadLedger(files)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reloaded.get(changeID); !ok {
		t.Fatal("change missing after reload")
	}
}

func TestStateOfAnotherCoreIsNotSaved(t *testing.T) {
	var journal []string
	files := newFiles(&journal)
	files.data[StateFile] = []byte("kept")
	s := newService(t, files, &fakeApplier{journal: &journal}, nil)
	old := &fakeCore{journal: &journal, polled: make(chan struct{}, 1), state: []byte("old")}
	run(t, s, old)
	// The old core is gone: a late save of its state must not reach the file.
	if err := s.save(&coreRun{Core: old}, 2, []byte("late")); err == nil {
		t.Fatal("a gone core's state was written")
	}
}

// The service over the real telemetry of a build without the backend's address: nothing is queued, no device.
func TestLocalWithoutAddressSendsNothing(t *testing.T) {
	var journal []string
	files := newFiles(&journal)
	files.data[StateFile] = []byte("stored queue and device")
	tel := ctel.NewAt(ctel.Config{}, time.Now, func() int64 { return 0 }, func() ctel.NetContext { return ctel.NetContext{} })
	core := Local{T: tel, S: sender.New(tel, sender.Options{})}
	s := newService(t, files, &fakeApplier{journal: &journal}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_ = s.Run(ctx, core)
	if string(files.data[StateFile]) != "stored queue and device" || index(journal, "save-state") >= 0 {
		t.Fatalf("unconfigured core overwrote state: %q, %v", files.data[StateFile], journal)
	}
	if tel.Enabled() {
		t.Fatal("telemetry on without the backend's address")
	}
	if st := tel.Status(); st.PendingEvents != 0 {
		t.Fatalf("%d events queued", st.PendingEvents)
	}
}

func index(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}
