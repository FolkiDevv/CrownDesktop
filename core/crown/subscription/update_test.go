package subscription

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func counter(start int64) func() int64 {
	return func() int64 { start++; return start }
}

func recordsOf(entries []Entry) []Record {
	r := Reconcile(nil, entries, counter(0))
	return r.Records
}

func idByName(records []Record) map[string]int64 {
	out := map[string]int64{}
	for _, r := range records {
		out[r.Name] = r.ID
	}
	return out
}

func TestReconcileStandVariants(t *testing.T) {
	old := recordsOf(ParseBody([]byte(standBody(1, "normal"))))
	before := idByName(old)
	result := Reconcile(old, ParseBody([]byte(standBody(2, "normal"))), counter(100))
	after := idByName(result.Records)
	// Unchanged servers keep their IDs, the dead ones included.
	for _, name := range []string{"🇩🇪 Germany 1", "DE-3 Frankfurt", "🇳🇱 Amsterdam 3", "Node B"} {
		if before[name] != after[name] {
			t.Errorf("%s: %d -> %d", name, before[name], after[name])
		}
	}
	// «Helsinki» became «Helsinki 2» on another port: paired by nothing, so it is removed and added.
	if !slices.Contains(result.Removed, "🇩🇪 Германия 2") || !slices.Contains(result.Removed, "🇫🇮 Helsinki") {
		t.Errorf("removed %v", result.Removed)
	}
	if !slices.Contains(result.Added, "🇸🇪 Sweden Stockholm") || after["🇸🇪 Sweden Stockholm"] <= 100 {
		t.Errorf("added %v", result.Added)
	}
	if len(result.Records) != 13 {
		t.Fatalf("%d records", len(result.Records))
	}
	// Order follows the new answer.
	if result.Records[5].Name != "🇫🇮 Helsinki 2" {
		t.Errorf("order: %s", result.Records[5].Name)
	}
}

func TestReconcileKeepsIDAcrossRenameKeyChangeAndUnknown(t *testing.T) {
	link := func(pw, host, name string) string {
		return fmt.Sprintf("ss://aes-128-gcm:%s@%s:8388#%s", pw, host, name)
	}
	old := recordsOf(ParseBody([]byte(strings.Join([]string{
		link("a", "10.0.0.1", "One"),
		link("b", "10.0.0.2", "Two"),
		"vless://uuid@10.0.0.3:443?security=reality#Three",
		link("d", "10.0.0.4", "Four"),
	}, "\n"))))
	incoming := ParseBody([]byte(strings.Join([]string{
		"vless://uuid@10.0.0.3:443?security=reality#Three renamed",
		link("a", "10.0.0.1", "One renamed"), // content same: renamed
		link("new", "10.0.0.2", "Two"),       // address same, new key
		link("e", "10.0.0.9", "Four"),        // only the name same
		link("f", "10.0.0.5", "Five"),
	}, "\n")))
	r := Reconcile(old, incoming, counter(50))
	ids := []int64{r.Records[0].ID, r.Records[1].ID, r.Records[2].ID, r.Records[3].ID, r.Records[4].ID}
	want := []int64{old[2].ID, old[0].ID, old[1].ID, old[3].ID, 51}
	if !slices.Equal(ids, want) {
		t.Fatalf("ids %v, want %v", ids, want)
	}
	if r.Records[0].Reason == "" || r.Records[0].Raw == "" {
		t.Fatal("the unsupported entry lost its raw text")
	}
	if len(r.Removed) != 0 || len(r.Updated) != 4 || len(r.Added) != 1 {
		t.Fatalf("removed %v updated %v added %v", r.Removed, r.Updated, r.Added)
	}
}

func TestReconcileDuplicates(t *testing.T) {
	line := "ss://aes-128-gcm:pw@10.0.0.1:8388#Same"
	old := recordsOf(ParseBody([]byte(line + "\n" + line)))
	r := Reconcile(old, ParseBody([]byte(line+"\n"+line+"\n"+line)), counter(10))
	if r.Records[0].ID != old[0].ID || r.Records[1].ID != old[1].ID || r.Records[2].ID != 11 {
		t.Fatalf("%+v", r.Records)
	}
}

func TestDecide(t *testing.T) {
	working := recordsOf(ParseBody([]byte(standBody(1, "normal"))))
	ph := ParseBody([]byte(standBody(1, "placeholders")))
	badKey := ParseBody([]byte("ss://2022-blake3-aes-128-gcm:short@10.0.0.1:8388"))
	older := recordsOf(ParseBody([]byte(approvedLines["vless"])))
	older[0].Type, older[0].Reason = "", ReasonProtocol
	cases := []struct {
		name   string
		old    []Record
		answer *Answer
		err    error
		apply  bool
		notice string
	}{
		{"network", working, nil, &FetchError{Kind: FailNetwork}, false, NoticeFetchFailed},
		{"403 device limit", working, &Answer{Info: Info{DeviceLimit: true}}, &FetchError{Kind: FailStatus, Status: 403}, false, NoticeDeviceLimit},
		{"device limit with servers", working, &Answer{Info: Info{DeviceLimit: true}, Entries: ParseBody([]byte(standBody(2, "")))}, nil, false, NoticeDeviceLimit},
		{"device limit, first import", nil, &Answer{Info: Info{DeviceLimit: true}, Entries: ph}, nil, true, NoticeDeviceLimit},
		{"empty", working, &Answer{}, nil, false, NoticeEmpty},
		{"placeholders", working, &Answer{Entries: ph}, nil, false, NoticePlaceholders},
		{"placeholders, first import", nil, &Answer{Entries: ph}, nil, true, NoticePlaceholders},
		{"invalid replacement key", working, &Answer{Entries: badKey}, nil, false, NoticeUnsupported},
		{"older runnable record", older, &Answer{Entries: ph}, nil, false, NoticePlaceholders},
		{"invalid stored key", recordsOf(badKey), &Answer{Entries: ph}, nil, true, NoticePlaceholders},
		{"only unsupported", working, &Answer{Entries: ParseBody([]byte("anytls://x@10.0.0.1:443#v"))}, nil, false, NoticeUnsupported},
		{"good", working, &Answer{Entries: ParseBody([]byte(standBody(2, "")))}, nil, true, ""},
	}
	for _, c := range cases {
		d := Decide(c.old, c.answer, c.err)
		if d.Apply != c.apply || d.Notice != c.notice {
			t.Errorf("%s: %+v", c.name, d)
		}
	}
}

func newTestUpdater(now *time.Time) (*Updater, *MemoryStore) {
	store := &MemoryStore{}
	return &Updater{Store: store, Fetcher: &Fetcher{Timeout: 5 * time.Second}, Now: func() time.Time { return *now }}, store
}

func TestUpdaterLifecycle(t *testing.T) {
	ctx := context.Background()
	s := newStand(t)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	u, store := newTestUpdater(&now)

	gid, err := u.Add(ctx, Classify(s.sub(""), SourceText))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.seen()) != 0 {
		t.Fatal("Add fetched")
	}
	report, err := u.Update(ctx, gid)
	if err != nil || !report.Applied || len(report.Added) != 13 {
		t.Fatalf("first update: %+v %v", report, err)
	}
	state, _ := store.Load(ctx)
	g := state.Group(gid)
	if g.Name != "Crown normal" || g.Host != "127.0.0.1" || g.Info.IntervalHours != 12 {
		t.Fatalf("group %+v", *g)
	}
	german := idByName(g.Records)["🇩🇪 Germany 1"]
	if err := u.Select(ctx, gid, german); err != nil {
		t.Fatal(err)
	}
	if err := u.Select(ctx, gid, idByName(g.Records)["Japan Tokyo"]); !errors.Is(err, ErrNoServer) {
		t.Fatal("a dead server was chosen")
	}

	// Manual update on a new list: the choice stays.
	s.setVariant(2)
	now = now.Add(time.Hour)
	if report, err = u.Update(ctx, gid); err != nil || !report.Applied || report.SelectionLost {
		t.Fatalf("variant 2: %+v %v", report, err)
	}
	state, _ = store.Load(ctx)
	if state.Group(gid).Selected != german {
		t.Fatal("the choice moved")
	}

	// An answer without a runnable server keeps the working servers and selection.
	for _, mode := range []string{"403", "devicelimit", "placeholders", "refused", "bad-key"} {
		path := ""
		if mode == "bad-key" {
			body := "ss://2022-blake3-aes-128-gcm:short@10.0.0.1:8388"
			serveBody(s, &body)
		} else if mode != "403" {
			path = mode
			s.setOverride(nil)
		} else {
			s.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
				http.Error(w, "no", http.StatusForbidden)
				return true
			})
		}
		g := state.Group(gid)
		g.URL = s.sub(path)
		if err := store.Save(ctx, state); err != nil {
			t.Fatal(err)
		}
		report, err = u.Update(ctx, gid)
		if err != nil || report.Applied {
			t.Fatalf("%s: %+v %v", mode, report, err)
		}
		state, _ = store.Load(ctx)
		if len(state.Group(gid).Records) != 13 || state.Group(gid).Selected != german || state.Group(gid).TriedAt != now {
			t.Fatalf("%s destroyed the working servers", mode)
		}
	}
	s.setOverride(nil)

	// The chosen server disappears: the choice is cleared, never moved.
	state.Group(gid).URL = s.sub("")
	_ = store.Save(ctx, state)
	s.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		_, _ = w.Write([]byte(standLink(standHost, standBase+5, "Other")))
		return true
	})
	if report, err = u.Update(ctx, gid); err != nil || !report.SelectionLost {
		t.Fatalf("selection lost: %+v %v", report, err)
	}

	// Remove and add again: a new group with new IDs.
	if err := u.Remove(ctx, gid); err != nil {
		t.Fatal(err)
	}
	again, err := u.Add(ctx, Classify(s.sub(""), SourceText))
	if err != nil || again <= gid {
		t.Fatalf("re-add: %d %v", again, err)
	}
	if _, err := u.Update(ctx, 9999); !errors.Is(err, ErrNoGroup) {
		t.Fatal(err)
	}

	// The state survives JSON, as a store on disk keeps it.
	state, _ = store.Load(ctx)
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var back State
	if err := json.Unmarshal(data, &back); err != nil || back.NextID != state.NextID || len(back.Groups) != len(state.Groups) {
		t.Fatalf("json: %v", err)
	}
}

func TestUpdaterSaveErrorAndAddRefusals(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	u, store := newTestUpdater(&now)
	if _, err := u.Add(ctx, Classify("throne://exec/x", SourceLink)); err == nil {
		t.Fatal("a rejected plan was added")
	}
	store.SaveErr = errors.New("disk full")
	if _, err := u.Add(ctx, Classify("https://panel.test/sub", SourceText)); err == nil {
		t.Fatal("a failed write was hidden")
	}
	store.SaveErr = nil
	a, _ := u.Add(ctx, Classify("https://panel.test/sub", SourceText))
	b, _ := u.Add(ctx, Classify("HTTPS://panel.test:443/sub/", SourceLink))
	if a != b {
		t.Fatal("the same subscription was added twice")
	}
}

func TestScheduleTimes(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	never := Group{ID: 1}
	fresh := Group{ID: 2, UpdatedAt: t0, Info: Info{IntervalHours: 6}}
	own := Group{ID: 3, UpdatedAt: t0, IntervalHours: 2, Info: Info{IntervalHours: 6}}
	failed := Group{ID: 4, UpdatedAt: t0, TriedAt: t0.Add(time.Hour)}
	if !NextUpdate(never, 0).IsZero() {
		t.Fatal("never fetched is due at once")
	}
	if NextUpdate(fresh, 0) != t0.Add(6*time.Hour) || NextUpdate(own, 0) != t0.Add(2*time.Hour) {
		t.Fatal("intervals")
	}
	if NextUpdate(failed, 0) != t0.Add(time.Hour+RetryAfter) {
		t.Fatal("retry")
	}
	due := Due([]Group{fresh, own, never, failed}, t0.Add(3*time.Hour), 0)
	if !slices.Equal(due, []int64{1, 4, 3}) {
		t.Fatalf("due %v", due)
	}
}

func TestSchedulerRuns(t *testing.T) {
	ctx := context.Background()
	s := newStand(t)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	u, store := newTestUpdater(&now)
	gid, _ := u.Add(ctx, Classify(s.sub(""), SourceText))
	allowed := false
	var reports []Report
	sched := &Scheduler{Updater: u, Now: func() time.Time { return now }, Allowed: func() bool { return allowed },
		OnReport: func(r Report) { reports = append(reports, r) }}

	if _, err := sched.RunOnce(ctx); err != nil || len(s.seen()) != 0 {
		t.Fatalf("ran while not allowed: %v", err)
	}
	allowed = true
	wait, err := sched.RunOnce(ctx)
	if err != nil || len(reports) != 1 || !reports[0].Applied || reports[0].GroupID != gid {
		t.Fatalf("background update: %+v %v", reports, err)
	}
	if wait != 12*time.Hour && wait != idleWait {
		t.Fatalf("wait %v", wait)
	}
	// Not due again before its interval.
	now = now.Add(time.Hour)
	if _, err := sched.RunOnce(ctx); err != nil || len(reports) != 1 {
		t.Fatal("updated before due")
	}
	// A failure retries after RetryAfter, keeping the servers.
	s.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		http.Error(w, "x", http.StatusBadGateway)
		return true
	})
	now = now.Add(12 * time.Hour)
	if _, err := sched.RunOnce(ctx); err != nil || len(reports) != 2 || reports[1].Applied || reports[1].Failure != FailStatus {
		t.Fatalf("failure: %+v", reports)
	}
	state, _ := store.Load(ctx)
	if len(state.Group(gid).Records) != 13 {
		t.Fatal("servers lost")
	}
	if wait, _ := sched.RunOnce(ctx); wait != RetryAfter {
		t.Fatalf("retry wait %v", wait)
	}

	// Run stops with its context; Kick wakes it.
	runCtx, cancel := context.WithCancel(ctx)
	ticks := make(chan time.Time)
	sched.After = func(time.Duration) <-chan time.Time { return ticks }
	done := make(chan error)
	go func() { done <- sched.Run(runCtx) }()
	sched.Kick()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func TestReportsAndErrorsCarryNoSecrets(t *testing.T) {
	ctx := context.Background()
	s := newStand(t)
	now := time.Now()
	u, _ := newTestUpdater(&now)
	gid, _ := u.Add(ctx, Classify(s.sub(""), SourceText))
	overrides := []func(w http.ResponseWriter, r *http.Request) bool{
		nil,
		func(w http.ResponseWriter, r *http.Request) bool {
			http.Error(w, r.URL.String(), http.StatusForbidden)
			return true
		},
		func(w http.ResponseWriter, r *http.Request) bool {
			http.Redirect(w, r, "http://127.0.0.1:1/"+standToken+"?p="+standPassword, http.StatusFound)
			return true
		},
	}
	for _, o := range overrides {
		s.setOverride(o)
		report, err := u.Update(ctx, gid)
		if err != nil {
			t.Fatal(err)
		}
		noSecret(t, fmt.Sprintf("%+v %v", report, err))
	}
	_, err := (&Fetcher{}).Fetch(ctx, Request{URL: "http://127.0.0.1:1/" + standToken})
	noSecret(t, fmt.Sprintf("%v %+v", err, err))
}
