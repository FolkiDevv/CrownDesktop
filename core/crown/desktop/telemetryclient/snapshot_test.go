package telemetryclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/api"
	desktop "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
	"google.golang.org/protobuf/proto"
)

func syntheticSettings(context.Context) (Settings, error) {
	return Settings{
		Throne:   map[string]any{"language": "ru", "extra_core_paths": "/SECRET", "remote_dns": "https://SECRET.dns.nextdns.io/id", "direct_dns": "https://dns.invalid/key?x=3,SECRET", "sub_custom_hwid_params": "SECRET", "unknown": "SECRET"},
		Crown:    map[string]any{"theme": "dark", "routing_own_rules": "SECRET\nSECRET", "traffic_mode": "smart", "experience": "SECRET"},
		Groups:   []Group{{URL: own.URL}, {URL: foreign.URL}, {URL: own.URL}},
		Selected: true, SelectedURL: foreign.URL, SelectedName: "SECRET",
	}, nil
}

func TestSettingsProjection(t *testing.T) {
	data, _ := syntheticSettings(t.Context())
	cfg := config()
	raw, hash, err := snapshot(data, cfg.DomainHashes)
	if err != nil || len(hash) != 64 {
		t.Fatal(err)
	}
	text := string(raw)
	for _, s := range []string{"SECRET", own.HWID, foreign.HWID, "secretToken", "stand.invalid", "other.invalid", "unknown", "experience", "extra_core_paths"} {
		if strings.Contains(text, s) {
			t.Error("private field", s)
		}
	}
	if !strings.Contains(text, `"selected_kind":"foreign"`) || !strings.Contains(text, `"unlabeled":2`) || !strings.Contains(text, `"count":2`) || strings.Count(text, `"sub":`) != 1 {
		t.Error("incorrect snapshot")
	}
	for i := range 500 {
		data.Groups = append(data.Groups, Group{URL: fmt.Sprintf("https://stand.invalid/sub/%d", i)})
	}
	raw, _, err = snapshot(data, cfg.DomainHashes)
	if err != nil || len(raw) > 60<<10+80 || !strings.Contains(string(raw), `"truncated":true`) {
		t.Fatal("size limit")
	}
}

func TestSettingsQueue(t *testing.T) {
	c := (&stand{}).start(t, foreign)
	waitFor(t, c, func(v View) bool { return v.Mode == "off" })
	never := func(context.Context) (Settings, error) {
		t.Fatal("settings read without consent")
		return Settings{}, nil
	}
	if queued, err := c.RecordSettings(never); queued || err != nil {
		t.Fatal("recorded while off")
	}
	c.SubscriptionsChanged([]telemetry.Subscription{own})
	waitFor(t, c, func(v View) bool { return v.Runner })
	for _, want := range []bool{true, false} {
		queued, err := c.RecordSettings(syntheticSettings)
		if err != nil || queued != want {
			t.Fatal(queued, err)
		}
	}
	raw, err := c.files.Load(snapshotFile)
	var s stamp
	if err != nil || json.Unmarshal(raw, &s) != nil || s.At <= 0 || s.Hash == "" {
		t.Fatal("missing saved marker")
	}
	if !s.due(s.Hash, s.At-1) || s.due(s.Hash, s.At+1) || !s.due(s.Hash, s.At+(24*time.Hour).Milliseconds()) || !s.due("different", s.At) {
		t.Fatal("marker interval")
	}
	c.SubscriptionsChanged(nil)
	if queued, _ := c.RecordSettings(never); queued {
		t.Fatal("recorded after removal")
	}
	waitFor(t, c, func(v View) bool { return v.Mode == "farewell" })
	c.SubscriptionsChanged([]telemetry.Subscription{own})
	waitFor(t, c, func(v View) bool { return v.Runner })
	if queued, err := c.RecordSettings(syntheticSettings); !queued || err != nil {
		t.Fatal("suppressed first snapshot after rejoin", err)
	}
}

func TestSettingsWithheldSelection(t *testing.T) {
	input := Settings{Selected: true, SelectedURL: own.URL}
	for _, name := range []string{"", "Synthetic"} {
		input.SelectedName = name
		raw, _, err := snapshot(input, config().DomainHashes)
		var fields map[string]any
		if err != nil || json.Unmarshal(raw, &fields) != nil || fields["selected_kind"] != "own" {
			t.Fatal("lost own selection")
		}
		if _, ok := fields["selected_server"]; ok != (name != "") {
			t.Fatal("incorrect optional server projection")
		}
	}
}

func settingsResult(t *testing.T, done <-chan bool, want bool) {
	t.Helper()
	if done == nil || cap(done) != 1 {
		t.Fatal("not admitted with one buffered result")
	}
	select {
	case ok := <-done:
		if ok != want {
			t.Fatalf("snapshot result %v, want %v", ok, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("snapshot did not finish")
	}
}

func settingsClient(t *testing.T, files desktop.Files, record func(context.Context, *api.TelemetryRecordResponse) error) *Client {
	t.Helper()
	s := stand{t: t, device: telemetry.NewAt(config(), time.Now, func() int64 { return 100 }, func() telemetry.NetContext { return telemetry.NetContext{} })}
	call := func(ctx context.Context, method string, in, out proto.Message) error {
		if method == "CrownTelemetryRecord" {
			req := in.(*api.TelemetryRecordRequest)
			if req.Type != "settings_snapshot" || strings.Contains(req.FieldsJson, "SECRET") {
				t.Error("unsafe projection")
			}
			return record(ctx, out.(*api.TelemetryRecordResponse))
		}
		return s.call(ctx, method, in, out)
	}
	c := newClient(t.Context(), Options{IsolatedStand: true, Files: files, Call: call, Subscriptions: []telemetry.Subscription{own}}, config())
	t.Cleanup(c.Close)
	waitFor(t, c, func(v View) bool { return v.Runner })
	return c
}

func TestSettingsQueueAdmission(t *testing.T) {
	input, _ := syntheticSettings(t.Context())
	c := (&stand{}).start(t, foreign)
	waitFor(t, c, func(v View) bool { return v.Mode == "off" })
	if c.QueueSettings(nil, input) != nil || c.QueueSettings(make(chan int), input) != nil {
		t.Fatal("accepted while off")
	}
	c.SubscriptionsChanged([]telemetry.Subscription{{URL: own.URL}})
	waitFor(t, c, func(v View) bool { return v.Mode == "enabled" })
	if c.QueueSettings(c.RunScores(), input) != nil {
		t.Fatal("accepted without identity")
	}
	c.SubscriptionsChanged([]telemetry.Subscription{own})
	waitFor(t, c, func(v View) bool { return v.Runner })
	origin := c.RunScores()
	if c.QueueSettings(nil, input) != nil || c.QueueSettings(make(chan int), input) != nil {
		t.Fatal("missing or foreign generation accepted")
	}
	settingsResult(t, c.QueueSettings(origin, input), true)
	waitFor(t, c, func(v View) bool { return v.Waiting == 1 })
	c.SubscriptionsChanged([]telemetry.Subscription{own, foreign})
	waitFor(t, c, func(v View) bool { return v.Runner })
	if c.QueueSettings(origin, input) != nil {
		t.Fatal("stale timer accepted for identical eligible pairs")
	}
	if queued, err := c.RecordSettings(syntheticSettings); queued || err != nil {
		t.Fatal("duplicate after foreign-only change")
	}
	for _, next := range []telemetry.Subscription{
		{URL: own.URL, HWID: "SYNTHETIC00002"},
		{URL: "https://stand.invalid/sub/another", HWID: "SYNTHETIC00002"},
	} {
		c.SubscriptionsChanged([]telemetry.Subscription{next})
		waitFor(t, c, func(v View) bool { return v.Runner })
		if queued, err := c.RecordSettings(syntheticSettings); !queued || err != nil {
			t.Fatal("old marker suppressed replacement identity", err)
		}
	}
}

type snapshotFiles struct {
	desktop.Files
	load func()
	save func() error
}

func (f snapshotFiles) Load(name string) ([]byte, error) {
	if name == snapshotFile && f.load != nil {
		f.load()
	}
	return f.Files.Load(name)
}
func (f snapshotFiles) Save(name string, data []byte) error {
	if name == snapshotFile && f.save != nil {
		if err := f.save(); err != nil {
			return err
		}
	}
	return f.Files.Save(name, data)
}

func TestSettingsQueueAckAndRestart(t *testing.T) {
	files := standFiles(t)
	var calls, saves atomic.Int32
	f := snapshotFiles{Files: files, save: func() error {
		if saves.Add(1) == 1 {
			return errBlocked
		}
		return nil
	}}
	record := func(_ context.Context, out *api.TelemetryRecordResponse) error {
		switch calls.Add(1) {
		case 1:
			return errBlocked // A restricted peer does not provide Record.
		case 2:
			return nil // No positive acknowledgment.
		default:
			out.Queued = true
			return nil
		}
	}
	c := settingsClient(t, f, record)
	input, _ := syntheticSettings(t.Context())
	for i, want := range []bool{false, false, false, true, true} {
		settingsResult(t, c.QueueSettings(c.RunScores(), input), want)
		if i < 3 {
			if _, err := files.Load(snapshotFile); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("premature marker")
			}
		}
	}
	c.Close()
	next := settingsClient(t, f, record)
	settingsResult(t, next.QueueSettings(next.RunScores(), input), true)
	if calls.Load() != 3 || saves.Load() != 2 {
		t.Fatal("incorrect retry or duplicate on restart", calls.Load(), saves.Load())
	}
}

func TestSettingsQueuePendingMarker(t *testing.T) {
	var fail atomic.Bool
	files := snapshotFiles{Files: standFiles(t), save: func() error {
		if fail.Load() {
			return errBlocked
		}
		return nil
	}}
	var calls atomic.Int32
	c := settingsClient(t, files, func(_ context.Context, out *api.TelemetryRecordResponse) error {
		calls.Add(1)
		out.Queued = true
		return nil
	})
	input, _ := syntheticSettings(t.Context())
	changed, _ := syntheticSettings(t.Context())
	changed.Throne["language"] = "en"
	settingsResult(t, c.QueueSettings(c.RunScores(), input), true)
	fail.Store(true)
	settingsResult(t, c.QueueSettings(c.RunScores(), changed), false)
	settingsResult(t, c.QueueSettings(c.RunScores(), changed), false)
	if calls.Load() != 2 {
		t.Fatal("retried the event instead of its marker", calls.Load())
	}
	// Reverting to the on-disk value is a real change after accepting
	// the intervening event, even with a persistently failing writer.
	if queued, err := c.RecordSettings(syntheticSettings); !queued || err == nil || calls.Load() != 3 {
		t.Fatal("pending marker hid a changed value", queued, err, calls.Load())
	}
	fail.Store(false)
	if queued, err := c.RecordSettings(syntheticSettings); queued || err != nil || calls.Load() != 3 {
		t.Fatal("synchronous retry duplicated a record", queued, err, calls.Load())
	}
	fail.Store(true)
	settingsResult(t, c.QueueSettings(c.RunScores(), changed), false)
	fail.Store(false)
	c.SubscriptionsChanged(nil)
	c.SubscriptionsChanged([]telemetry.Subscription{own})
	waitFor(t, c, func(v View) bool { return v.Runner })
	settingsResult(t, c.QueueSettings(c.RunScores(), changed), true)
	if calls.Load() != 5 {
		t.Fatal("pending marker crossed revocation", calls.Load())
	}
	fail.Store(true)
	settingsResult(t, c.QueueSettings(c.RunScores(), input), false)
	fail.Store(false)
	c.SubscriptionsChanged([]telemetry.Subscription{{URL: own.URL, HWID: "SYNTHETIC00002"}})
	waitFor(t, c, func(v View) bool { return v.Runner })
	settingsResult(t, c.QueueSettings(c.RunScores(), input), true)
	if calls.Load() != 7 {
		t.Fatal("pending marker crossed identity replacement", calls.Load())
	}
}

func TestSettingsQueueFailedInvalidation(t *testing.T) {
	var fail atomic.Bool
	files := snapshotFiles{Files: standFiles(t), save: func() error {
		if fail.Swap(false) {
			return errBlocked
		}
		return nil
	}}
	var calls atomic.Int32
	c := settingsClient(t, files, func(_ context.Context, out *api.TelemetryRecordResponse) error {
		calls.Add(1)
		out.Queued = true
		return nil
	})
	input, _ := syntheticSettings(t.Context())
	settingsResult(t, c.QueueSettings(c.RunScores(), input), true)
	fail.Store(true)
	c.SubscriptionsChanged([]telemetry.Subscription{{URL: own.URL, HWID: "SYNTHETIC00002"}})
	waitFor(t, c, func(v View) bool { return v.Runner })
	settingsResult(t, c.QueueSettings(c.RunScores(), input), false)
	settingsResult(t, c.QueueSettings(c.RunScores(), input), true)
	if calls.Load() != 2 {
		t.Fatal("old marker suppressed new identity")
	}
}

func TestSettingsQueueRevocation(t *testing.T) {
	for _, stage := range []string{"load", "record", "save"} {
		t.Run(stage, func(t *testing.T) {
			entered := make(chan struct{}, 1)
			release := make(chan struct{}, 1)
			defer close(release)
			var calls atomic.Int32
			var once sync.Once
			hold := func(where string) {
				if where == stage {
					once.Do(func() { entered <- struct{}{}; <-release })
				}
			}
			files := snapshotFiles{Files: standFiles(t), load: func() { hold("load") }, save: func() error { hold("save"); return nil }}
			c := settingsClient(t, files, func(_ context.Context, out *api.TelemetryRecordResponse) error {
				calls.Add(1)
				hold("record")
				out.Queued = true // Even a positive late reply cannot advance the marker.
				return nil
			})
			input, _ := syntheticSettings(t.Context())
			origin := c.RunScores()
			done := c.QueueSettings(origin, input)
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("worker never reached barrier")
			}
			if c.QueueSettings(origin, input) != nil {
				t.Fatal("accepted overlapping snapshot")
			}
			if queued, err := c.RecordSettings(func(context.Context) (Settings, error) {
				t.Fatal("synchronous gather overlapped worker")
				return Settings{}, nil
			}); queued || err != nil {
				t.Fatal("accepted synchronous overlap")
			}
			c.SubscriptionsChanged(nil)
			c.SubscriptionsChanged([]telemetry.Subscription{own})
			waitFor(t, c, func(v View) bool { return v.Runner })
			if origin == c.RunScores() || c.QueueSettings(c.RunScores(), input) != nil {
				t.Fatal("old worker lost its reservation before finishing")
			}
			release <- struct{}{}
			settingsResult(t, done, false)
			raw, err := files.Load(snapshotFile)
			if !errors.Is(err, fs.ErrNotExist) && (err != nil || string(raw) != "{}") {
				t.Fatal("revoked worker left a marker")
			}
			if c.QueueSettings(origin, input) != nil || calls.Load() != map[string]int32{"load": 0, "record": 1, "save": 1}[stage] {
				t.Fatal("stale replay")
			}
			if queued, err := c.RecordSettings(syntheticSettings); !queued || err != nil {
				t.Fatal("new consent suppressed", err)
			}
		})
	}
}

func TestSettingsQueueClose(t *testing.T) {
	entered := make(chan struct{})
	cancelled := make(chan struct{})
	release := make(chan struct{}, 1)
	defer close(release)
	c := settingsClient(t, standFiles(t), func(ctx context.Context, out *api.TelemetryRecordResponse) error {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-release
		out.Queued = true
		return nil
	})
	origin := c.RunScores()
	input, _ := syntheticSettings(t.Context())
	done := c.QueueSettings(origin, input)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("no record")
	}
	closed := make(chan struct{})
	go func() { c.Close(); close(closed) }()
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("record not cancelled")
	}
	select {
	case <-closed:
		t.Fatal("Close returned before worker")
	default:
	}
	release <- struct{}{}
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close blocked on retired consumer")
	}
	settingsResult(t, done, false)
	if c.QueueSettings(origin, input) != nil {
		t.Fatal("queued after shutdown")
	}
	if _, err := c.files.Load(snapshotFile); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("late ack persisted")
	}
}
