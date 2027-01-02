package telemetryclient

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/api"
	desktop "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/sender"
	"google.golang.org/protobuf/proto"
)

var own = telemetry.Subscription{URL: "https://stand.invalid/sub/secretToken", HWID: "SYNTHETIC00001"}
var foreign = telemetry.Subscription{URL: "https://other.invalid/sub/secretToken", HWID: "SYNTHETIC00002"}

func config() telemetry.Config {
	return telemetry.Config{URL: "https://127.0.0.1:4141", DomainHashes: []string{telemetry.DomainHash("stand.invalid")}}
}

// No sockets or host data. Use the actual core switch, queue,
// identity matching and state codec behind an in-memory RPC boundary.
type stand struct {
	t        *testing.T
	device   *telemetry.Telemetry
	backend  *sender.Sender
	mu       sync.Mutex
	calls    []string
	farewell atomic.Bool
	send     func(context.Context, *api.TelemetrySendLogRequest, *api.TelemetrySendLogResponse) error
	runner   func(context.Context, *api.TelemetryRunnerRequest, *api.TelemetryRunnerBoard) error
	status   func(*api.TelemetryStatus)
	history  []*api.TelemetryRemoteHistoryEntry
}

func (s *stand) call(ctx context.Context, method string, in, out proto.Message) error {
	method = strings.TrimPrefix(method, "CrownTelemetry")
	s.mu.Lock()
	s.calls = append(s.calls, method)
	s.mu.Unlock()
	switch method {
	case "RestoreState":
		return s.device.RestoreState(in.(*api.TelemetryRestoreStateRequest).State)
	case "SetDevice":
		req := in.(*api.TelemetrySetDeviceRequest)
		var subs []telemetry.Subscription
		for _, v := range req.Subscriptions {
			subs = append(subs, telemetry.Subscription{URL: v.Url, HWID: v.Hwid})
		}
		if s.backend != nil {
			s.backend.SetSubscriptions(subs)
		}
		was := s.device.Enabled()
		on := s.device.SetDevice(subs, telemetry.Device{AppVersion: req.AppVersion})
		s.farewell.Store((was || s.farewell.Load()) && !on)
		out.(*api.TelemetrySetDeviceResponse).Enabled = on
	case "Status":
		v := out.(*api.TelemetryStatus)
		state := s.device.Status()
		v.Enabled = state.Enabled
		v.PendingEvents = int32(state.PendingEvents)
		v.LastDeliveryT, v.LastFailureT, v.LastFailureKind = state.LastDeliveryT, state.LastFailureT, state.LastFailureKind
		v.LogPending = state.LogPending
		v.Farewell = s.farewell.Load()
		if s.backend != nil {
			v.Farewell = state.Farewell
		}
		if s.status != nil {
			s.status(v)
		}
	case "RemoteHistory":
		v := out.(*api.TelemetryRemoteHistory)
		v.Entries = s.history
		if s.backend != nil {
			for _, e := range s.backend.RemoteHistory() {
				v.Entries = append(v.Entries, &api.TelemetryRemoteHistoryEntry{ChangeId: e.ChangeID, N: e.N, ReceivedT: e.ReceivedT, Status: e.Status, SettingsJson: string(e.Settings), ActionsJson: string(e.Actions), Skipped: e.Skipped})
			}
		}
	case "Record":
		r := in.(*api.TelemetryRecordRequest)
		var err error
		out.(*api.TelemetryRecordResponse).Queued, err = s.device.Record(r.Type, []byte(r.FieldsJson))
		return err
	case "RemoteChanges":
		if s.backend != nil {
			r := in.(*api.TelemetryRemoteChangesRequest)
			pending, err := s.backend.RemoteChanges(ctx, r.KnownRevision, time.Duration(r.WaitMs)*time.Millisecond)
			v := out.(*api.TelemetryRemoteChanges)
			v.Revision = pending.Revision
			v.LogRequested = pending.LogRequest != ""
			for _, e := range pending.Changes {
				v.Changes = append(v.Changes, &api.TelemetryRemoteChange{Id: e.ID, N: e.N, SettingsJson: string(e.Settings), ActionsJson: string(e.Actions)})
			}
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	case "ExportState":
		req := in.(*api.TelemetryExportStateRequest)
		v := out.(*api.TelemetryState)
		var err error
		v.Revision, v.State, err = s.device.ExportState(ctx, req.KnownRevision, time.Duration(req.WaitMs)*time.Millisecond)
		return err
	case "SendLog":
		if s.backend != nil {
			r := in.(*api.TelemetrySendLogRequest)
			result, err := s.backend.SendLog(ctx, sender.LogRequest{Reason: r.Reason, Log: r.LogText, Profiles: r.Profiles, Wait: time.Duration(r.WaitMs) * time.Millisecond})
			v := out.(*api.TelemetrySendLogResponse)
			v.Outcome, v.Number, v.LogId = result.Outcome, result.Number, result.ID
			return err
		}
		if s.send != nil {
			return s.send(ctx, in.(*api.TelemetrySendLogRequest), out.(*api.TelemetrySendLogResponse))
		}
		s.t.Error("unexpected upload")
	case "Runner":
		if s.backend != nil {
			r := in.(*api.TelemetryRunnerRequest)
			result, err := s.backend.Runner(ctx, r.Score, r.Nickname)
			v := out.(*api.TelemetryRunnerBoard)
			v.Best, v.Rank, v.Top, v.Nickname, v.Nicknames = result.Best, result.Rank, result.Top, result.Nickname, result.Nicknames
			return err
		}
		if s.runner != nil {
			return s.runner(ctx, in.(*api.TelemetryRunnerRequest), out.(*api.TelemetryRunnerBoard))
		}
		s.t.Error("unexpected runner request")
	default:
		s.t.Errorf("unexpected call %s", method)
	}
	return nil
}

// Windows can report a nonempty directory while a replaced journal file
// is pending deletion. The standard TempDir cleanup retries sharing errors
// but not that case. Leave final cleanup and error reporting to testing.
func standFiles(t *testing.T) desktop.Dir {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Cleanup(func() {
			for delay := time.Millisecond; delay <= 256*time.Millisecond; delay *= 2 {
				if !errors.Is(os.RemoveAll(dir), fs.ErrExist) {
					return
				}
				time.Sleep(delay)
			}
		})
	}
	return desktop.Dir(dir)
}

func (s *stand) start(t *testing.T, subs ...telemetry.Subscription) *Client {
	s.t = t
	s.device = telemetry.NewAt(config(), time.Now, func() int64 { return 100 }, func() telemetry.NetContext { return telemetry.NetContext{} })
	c := newClient(t.Context(), Options{IsolatedStand: true, Call: s.call, Files: standFiles(t), Device: telemetry.Device{AppVersion: "1.0.0-pre.3"}, Subscriptions: subs, Collect: func(context.Context) ([]byte, []string, error) {
		return []byte("synthetic"), []string{`{"outbounds":[]}`}, nil
	}}, config())
	t.Cleanup(c.Close)
	return c
}

func waitFor(t *testing.T, c *Client, condition func(View) bool) View {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		v := c.View()
		if condition(v) {
			return v
		}
		select {
		case <-c.Changed():
		case <-timer.C:
			t.Fatalf("timed out in mode %q", v.Mode)
		}
	}
}

func TestClosedBuildsNeverTouchCore(t *testing.T) {
	for _, test := range []struct {
		url      string
		isolated bool
		mode     string
	}{
		{"", true, "unconfigured"}, {"https://real.invalid", true, "blocked"}, {"https://127.0.0.1", false, "blocked"}, {"http://127.0.0.1", true, "blocked"},
	} {
		cfg := config()
		cfg.URL = test.url
		c := newClient(t.Context(), Options{Files: desktop.Dir(t.TempDir()), IsolatedStand: test.isolated, Call: func(context.Context, string, proto.Message, proto.Message) error {
			t.Error("called core")
			return errBlocked
		}}, cfg)
		c.SubscriptionsChanged([]telemetry.Subscription{own})
		c.Command("telemetrysend", nil)
		c.Command("leaderboard", nil)
		if v := c.View(); v.Mode != test.mode || v.CanSend || v.Runner {
			t.Error(v)
		}
		c.Close()
	}
}

func TestConsentSwitchAndFailureDisplay(t *testing.T) {
	s := stand{status: func(v *api.TelemetryStatus) {
		v.LastDeliveryT = 2000
		v.LastFailureT = 2000
		v.LastFailureKind = "no_network"
		v.LogPending = true
		v.PendingEvents = 7
	}}
	c := s.start(t, foreign)
	waitFor(t, c, func(v View) bool { return v.Mode == "off" && v.Waiting == 0 && !v.Pending })
	c.Command("telemetrysend", nil)
	c.SubscriptionsChanged([]telemetry.Subscription{{URL: own.URL}})
	waitFor(t, c, func(v View) bool { return v.Mode == "enabled" && !v.CanSend && !v.Runner })
	c.Command("leaderboard", nil)
	c.SubscriptionsChanged([]telemetry.Subscription{own, foreign})
	v := waitFor(t, c, func(v View) bool { return v.CanSend && v.Runner })
	if v.Waiting != 7 || v.Failure != "no_network" || !v.Pending || v.Delivered == "" {
		t.Error(v)
	}
	c.SubscriptionsChanged([]telemetry.Subscription{foreign})
	v = waitFor(t, c, func(v View) bool { return v.Mode == "farewell" })
	if v.Runner || v.CanSend {
		t.Error("farewell permits new sends")
	}
	c.Command("telemetrysend", nil)
	c.Command("gamescore", []byte("40"))
	c.Close()
	if !slices.Equal(s.calls[:2], []string{"RestoreState", "SetDevice"}) {
		t.Error(s.calls)
	}
}

func TestLateResponsesRevokedEvenOnRejoin(t *testing.T) {
	started := make(chan struct{}, 2)
	done := make(chan struct{}, 2)
	s := stand{
		runner: func(ctx context.Context, r *api.TelemetryRunnerRequest, b *api.TelemetryRunnerBoard) error {
			if r.Score != 42 {
				t.Error("bad score")
			}
			started <- struct{}{}
			<-ctx.Done()
			b.Nickname = "Late"
			done <- struct{}{}
			return nil
		},
		send: func(ctx context.Context, r *api.TelemetrySendLogRequest, b *api.TelemetrySendLogResponse) error {
			if r.Reason != "button" || r.WaitMs != 100000 || len(r.Profiles) != 1 || string(r.LogText) != "synthetic" {
				t.Error("bad log request")
			}
			started <- struct{}{}
			<-ctx.Done()
			b.Outcome, b.Number = sender.LogSent, "K7F2"
			done <- struct{}{}
			return nil
		},
	}
	c := s.start(t, own)
	waitFor(t, c, func(v View) bool { return v.CanSend })
	c.Command("gamescore", []byte("1000001"))
	c.Command("gamename", []byte(`"bad name"`))
	c.Command("gamescore", []byte("42"))
	c.Command("telemetrysend", nil)
	c.Command("telemetrysend", nil)
	for range 2 {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("request did not start")
		}
	}
	c.SubscriptionsChanged(nil)
	c.SubscriptionsChanged([]telemetry.Subscription{own})
	for range 2 {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("request was not cancelled")
		}
	}
	v := waitFor(t, c, func(v View) bool { return v.CanSend })
	if v.Number != "" || v.Send != "" || v.Board != nil || v.BoardState != "idle" {
		t.Error("stale answer crossed consent boundary")
	}
}

func TestSupportAndBoard(t *testing.T) {
	var sends atomic.Int32
	s := stand{
		send: func(_ context.Context, _ *api.TelemetrySendLogRequest, r *api.TelemetrySendLogResponse) error {
			sends.Add(1)
			r.Outcome, r.Number, r.LogId = sender.LogSent, "K7F2", "SECRET"
			return nil
		},
		runner: func(_ context.Context, r *api.TelemetryRunnerRequest, b *api.TelemetryRunnerBoard) error {
			if r.Nickname != "Лиса_2" || r.Score != 0 {
				t.Error("nickname operation submitted a score")
			}
			b.Nickname = r.Nickname
			b.Top, b.Nicknames, b.Rank, b.Best = []int32{35}, []string{r.Nickname}, 1, 35
			return nil
		},
	}
	c := s.start(t, own)
	waitFor(t, c, func(v View) bool { return v.CanSend })
	c.Command("telemetrysend", []byte(`{"log":"SECRET"}`))
	c.Command("telemetrysend", nil)
	c.Command("gamename", []byte(`"Лиса_2"`))
	v := waitFor(t, c, func(v View) bool { return v.Send == "sent" && v.BoardState == "ready" })
	data, _ := json.Marshal(v)
	if sends.Load() != 1 || v.Number != "K7F2" || v.Sent == "" || v.Board.Best != 35 || strings.Contains(string(data), "SECRET") {
		t.Error("wrong display projection")
	}
}

func TestRemoteEffectsRemainBlocked(t *testing.T) {
	c := &core{call: func(_ context.Context, _ string, _, out proto.Message) error {
		r := out.(*api.TelemetryRemoteChanges)
		r.Changes = []*api.TelemetryRemoteChange{{Id: "opaque"}}
		r.LogRequested = true
		return nil
	}}
	r, err := c.RemoteChanges(t.Context(), 0, 0)
	if !errors.Is(err, errBlocked) || len(r.Changes) > 0 || r.LogRequest != "" {
		t.Fatal("remote effects exposed")
	}
	if c.RemoteChangeResult(sender.RemoteResult{}) == nil {
		t.Fatal("remote answer accepted")
	}
}

type unreadable struct{}

func (unreadable) Load(name string) ([]byte, error) {
	if name == desktop.StateFile {
		return nil, fs.ErrPermission
	}
	return nil, fs.ErrNotExist
}
func (unreadable) Save(string, []byte) error { panic("must not replace unreadable data") }

func TestRefreshOnlyWhileUnavailableAndLive(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	s := stand{status: func(v *api.TelemetryStatus) {
		if fail.Load() {
			v.PendingEvents = -1
		}
	}}
	c := s.start(t, foreign)
	check := func(want string, retry bool) {
		t.Helper()
		v := waitFor(t, c, func(v View) bool { return v.Mode == want })
		if v.CanRefresh != retry || v.CanSend || v.Runner {
			t.Fatalf("unexpected capabilities in %s", want)
		}
		raw, err := json.Marshal(v)
		var frame map[string]any
		if err != nil || json.Unmarshal(raw, &frame) != nil {
			t.Fatal("invalid telemetry projection")
		}
		if value, present := frame["can_refresh"]; present != retry || present && value != true {
			t.Fatal("expected only an affirmative refresh flag on the wire")
		}
	}
	check("unavailable", true)
	fail.Store(false)
	c.Command("telemetryrefresh", nil)
	check("off", false)
	fail.Store(true)
	c.Command("telemetryrefresh", nil)
	check("unavailable", true)
	c.Close()
	check("unavailable", false)
}

func TestUnreadableStateStopsBeforeRegistration(t *testing.T) {
	c := newClient(t.Context(), Options{IsolatedStand: true, Files: unreadable{}, Call: func(context.Context, string, proto.Message, proto.Message) error {
		t.Error("unexpected call")
		return errBlocked
	}}, config())
	defer c.Close()
	v := waitFor(t, c, func(v View) bool { return v.Mode == "unavailable" })
	if v.CanRefresh {
		t.Fatal("failed restore offered another poll")
	}
}

func TestRankingCoalescesOnlyDuringOneConsent(t *testing.T) {
	requests := make(chan int32, 8)
	release := make(chan struct{})
	cancelled := make(chan struct{}, 1)
	s := stand{runner: func(ctx context.Context, r *api.TelemetryRunnerRequest, b *api.TelemetryRunnerBoard) error {
		requests <- r.Score
		select {
		case <-release:
		case <-ctx.Done():
			signal(cancelled)
		}
		b.Nickname = "Runner"
		return nil
	}}
	c := s.start(t, own)
	waitFor(t, c, func(v View) bool { return v.Runner })
	request := func(want int32) {
		t.Helper()
		select {
		case got := <-requests:
			if got != want {
				t.Fatalf("score %d want %d", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("missing request")
		}
	}
	c.Command("gamescore", []byte("12"))
	request(12)
	c.Command("leaderboard", nil)
	c.Command("gamescore", []byte("23"))
	c.Command("gamescore", []byte("18"))
	release <- struct{}{}
	request(23)
	if v := c.View(); v.BoardState != "busy" || v.Board != nil {
		t.Error("intermediate reply shown")
	}
	c.Command("gamescore", []byte("41"))
	c.SubscriptionsChanged(nil)
	c.SubscriptionsChanged([]telemetry.Subscription{own})
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("retained revoked request")
	}
	waitFor(t, c, func(v View) bool { return v.Runner && v.BoardState == "idle" })
	c.Command("leaderboard", nil)
	request(0)
	release <- struct{}{}
	waitFor(t, c, func(v View) bool { return v.BoardState == "ready" })
	c.Close()
	if len(requests) != 0 {
		t.Error("score reused across consent")
	}
}

func TestCoreDisablesDuringRanking(t *testing.T) {
	var revoked atomic.Bool
	var requests atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	s := stand{status: func(v *api.TelemetryStatus) {
		if revoked.Load() {
			v.Enabled = false
		}
	},
		runner: func(ctx context.Context, _ *api.TelemetryRunnerRequest, b *api.TelemetryRunnerBoard) error {
			requests.Add(1)
			signal(started)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
			}
			b.Nickname = "Late"
			return nil
		}}
	c := s.start(t, own)
	waitFor(t, c, func(v View) bool { return v.Runner })
	c.Command("leaderboard", nil)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("no request")
	}
	c.Command("gamescore", []byte("41"))
	revoked.Store(true)
	close(release)
	v := waitFor(t, c, func(v View) bool { return !v.Runner })
	if v.Board != nil || requests.Load() != 1 {
		t.Fatal("stale board or pending score sent")
	}
}
