package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/shortcuts"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

func telemetryOwnerDir(t *testing.T) string {
	t.Helper()
	return sqliteFixtureDir(t, "copy")
}

// A Windows journal replacement can briefly leave a file pending deletion.
// Retry only the nonempty-directory case after the owner has closed. Keep
// t.TempDir's final cleanup and error reporting.
func sqliteFixtureDir(t testing.TB, leaf string) string {
	t.Helper()
	if leaf != "copy" && leaf != "library" {
		t.Fatal("unexpected SQLite fixture directory")
	}
	dir := filepath.Join(t.TempDir(), leaf)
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
	return dir
}

func enabledOwner(t *testing.T, dir string) (*profileWindow, *ownerPeer) {
	t.Helper()
	w := clientFixture(t, dir)
	p := attachOwnerPeer(t, w)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "off" && p.parked != 0 })
	commitStandSource(t, w)
	p.until(t, w, func(v telemetryclient.View) bool { return v.CanSend && p.parked != 0 })
	return w, p
}

// Withhold the already outstanding long poll. A mode advertised to the
// owner must survive an immediate shutdown without waiting for that poll.
func TestProfileTelemetryImmediateExit(t *testing.T) {
	for _, boundary := range []string{"commit", "farewell", "off", "failed-write"} {
		t.Run(boundary, func(t *testing.T) {
			dir := telemetryOwnerDir(t)
			w, p := enabledOwner(t, dir)
			p.parked = 0
			old := w.telemetry.RunScores()
			commitStandToggle(t, w, true)
			if boundary != "commit" {
				w.scheduleRefresh(t.Context())
				p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
			}
			if boundary == "off" || boundary == "failed-write" {
				var restore func()
				if boundary == "failed-write" {
					restore = failStandWrite(t, filepath.Join(string(w.stand.files), store.StateFile))
				}
				if !p.device.ClearAfterFarewell() {
					t.Fatal("missing farewell")
				}
				w.telemetry.Command("telemetryrefresh", nil)
				p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "off" || v.Mode == "unavailable" })
				if boundary == "failed-write" {
					if w.telemetry.View().Mode != "unavailable" {
						t.Error("confirmed opt-out after lost write")
					}
					restore()
					w.telemetry.Command("telemetryrefresh", nil)
					p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "off" })
				}
			}
			closeStandOwner(t, w, p)
			w = clientFixture(t, dir)
			after := attachOwnerPeer(t, w)
			after.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "off" || v.Mode == "farewell" })
			want := "farewell"
			if boundary == "off" || boundary == "failed-write" {
				want = "off"
			}
			w.finishedRun(old, 103)
			view := w.telemetry.View()
			if view.Mode != want || view.Number != "" || view.Runner || view.CanSend || p.farewells+after.farewells != 1 {
				t.Fatalf("reopened %s instead of %s, transitions %d + %d", view.Mode, want, p.farewells, after.farewells)
			}
		})
	}
}

func TestProfileTelemetryReplacement(t *testing.T) {
	w, p := enabledOwner(t, telemetryOwnerDir(t))
	old := w.telemetry.RunScores()
	w.clientCommand(t.Context(), profileRequest{command: command{Action: "telemetrysend"}})
	p.until(t, w, func(v telemetryclient.View) bool { return v.Number == "LAB1" })
	// Same eligible URL imported as another group. Never transfer its
	// previous receipt or let a score from the old course win.
	next := subscription.Group{ID: w.stand.group + 1, URL: standSubscription}
	w.subscriptionsChanged([]subscription.Group{next})
	p.until(t, w, func(v telemetryclient.View) bool { return v.Runner })
	if w.telemetry.View().Number != "" || old == w.telemetry.RunScores() {
		t.Fatal("replacement inherited old consent")
	}
	w.finishedRun(old, 102)
	w.finishedRun(w.telemetry.RunScores(), 9)
	p.until(t, w, func(v telemetryclient.View) bool { return v.BoardState == "ready" })
	if !slices.Equal(p.scores, []int32{9}) {
		t.Fatal("old result crossed replacement")
	}
	// A different short UUID on the same host is outside the private
	// fixture. Keep the existing guest allowlist exact.
	next.URL += "-other"
	w.subscriptionsChanged([]subscription.Group{next})
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
	if w.telemetry.RunScores() != nil || w.telemetry.View().Number != "" {
		t.Fatal("foreign identity inherited eligibility")
	}
}

func TestProfileTelemetryNoPeerGame(t *testing.T) {
	w := clientFixture(t, telemetryOwnerDir(t))
	mode := "unconfigured"
	if telemetry.Std().Config().Configured() {
		mode = "blocked"
	}
	if w.stand != nil || w.telemetry.View().Mode != mode || w.telemetry.RunScores() != nil {
		t.Fatal("unexpected stand")
	}
	if !w.runner.SendForRun([]byte(`{"op":"press"}`), w.telemetry.RunScores()) {
		t.Fatal("local press blocked")
	}
	select {
	case line := <-w.runner.Frames():
		var frame struct{ Game struct{ Course *struct{} } }
		if json.Unmarshal([]byte(line), &frame) != nil || frame.Game.Course == nil {
			t.Fatal("missing local course")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("game stalled")
	}
	// Use only fake hotkey delivery, with no renderer or system backend.
	keys := new(keyFixture)
	w.hotkeys.open(t.Context(), w.source, true, keys.start)
	defer w.hotkeys.close()
	if !keyChange(t, w, shortcuts.ShowMainWindow, "F9").ShowActive {
		t.Fatal("hotkey lost")
	}
	w.state.Visible = false
	keys.live.actions <- shortcuts.ShowMainWindow
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if !w.serve(ctx, nil, nil, nil, 0) || !w.state.Visible || w.telemetry.View().Mode != mode {
		t.Fatal("hotkey interfered with offline owner")
	}
}

// No optional operation may wait for a disk result before losing access.
func assertStandRevoked(t *testing.T, w *profileWindow, old <-chan int, want string) {
	t.Helper()
	v := w.telemetry.View()
	r, _ := w.telemetry.Receipt()
	if v.Mode != want || v.Runner || v.CanSend || v.Board != nil || v.Number != "" || v.Sent != "" || v.Send != "" || r != (telemetryclient.Receipt{}) || w.telemetry.RunScores() != nil {
		t.Fatalf("revocation incomplete in mode %s, expected %s", v.Mode, want)
	}
	w.finishedRun(old, 400)
	w.telemetry.Command("telemetrysend", nil)
	w.telemetry.Command("leaderboard", nil)
	w.telemetry.Command("gamename", []byte(`"Late"`))
	if queued, err := w.telemetry.RecordSettings(func(context.Context) (telemetryclient.Settings, error) {
		t.Fatal("settings read after revocation")
		return telemetryclient.Settings{}, nil
	}); queued || err != nil || w.telemetry.View() != v {
		t.Fatal("optional work admitted")
	}
}

func closeStandOwner(t *testing.T, w *profileWindow, p *ownerPeer) {
	t.Helper()
	start := time.Now()
	w.closeClient()
	elapsed := time.Since(start)
	if elapsed >= time.Second || p.reaped.Load() != 1 {
		t.Fatalf("close took %v, reaped %d", elapsed, p.reaped.Load())
	}
	t.Logf("synthetic owner closed in %v", elapsed)
	if err := w.source.DB.Close(); err != nil {
		t.Fatal(err)
	}
}

func failStandWrite(t *testing.T, path string) func() {
	t.Helper()
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".old", path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProfileTelemetryWriteFailureRevokes(t *testing.T) {
	dir := telemetryOwnerDir(t)
	w, p := enabledOwner(t, dir)
	old := w.telemetry.RunScores()
	w.telemetry.Command("telemetrysend", nil)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Number == "LAB1" })
	w.finishedRun(old, 8)
	p.until(t, w, func(v telemetryclient.View) bool { return v.BoardState == "ready" })
	root := string(w.stand.files)
	restoreReceipt := failStandWrite(t, filepath.Join(root, standReceiptFile))
	restoreState := failStandWrite(t, filepath.Join(root, store.StateFile))
	p.parked = 0
	toggleStandGroup(t, w, true)
	assertStandRevoked(t, w, old, "loading")
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "unavailable" })
	assertStandRevoked(t, w, old, "unavailable")
	restoreState()
	w.telemetry.Command("telemetryrefresh", nil)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
	assertStandRevoked(t, w, old, "farewell")
	if !p.device.ClearAfterFarewell() {
		t.Fatal("acknowledgement failed")
	}
	restoreState = failStandWrite(t, filepath.Join(root, store.StateFile))
	w.telemetry.Command("telemetryrefresh", nil)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "unavailable" })
	assertStandRevoked(t, w, old, "unavailable")
	if p.uploads != 1 || !slices.Equal(p.scores, []int32{8}) || p.farewells != 1 {
		t.Fatal("revoked work reached the peer")
	}
	closeStandOwner(t, w, p)
	restoreState()
	restoreReceipt()

	// The peer cleared its queue, but the last durable export still said
	// pending. This can only establish local revocation, not delivery count.
	w = clientFixture(t, dir)
	p = attachOwnerPeer(t, w)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
	assertStandRevoked(t, w, old, "farewell")
	if p.farewells != 0 {
		t.Fatal("duplicated transition")
	}
	toggleStandGroup(t, w, false)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Runner })
	if w.telemetry.View().Number != "" || old == w.telemetry.RunScores() {
		t.Fatal("old receipt or run survived a failed clear")
	}
}

func TestProfileTelemetryExportOrder(t *testing.T) {
	for _, order := range []string{"same", "later", "superseded", "close-pending"} {
		t.Run(order, func(t *testing.T) {
			w, p := enabledOwner(t, telemetryOwnerDir(t))
			old := w.telemetry.RunScores()
			stale := p.state(t)
			poll := p.parked
			p.parked = 0
			toggleStandGroup(t, w, true)
			// Leave the background poll open while the post-status export starts.
			var immediate uint32
			for immediate == 0 {
				select {
				case f, ok := <-p.frames:
					if !ok {
						t.Fatal("peer closed")
					}
					if r, ok := f.in.(*api.TelemetryExportStateRequest); ok && r.KnownRevision == -1 && r.WaitMs == 0 {
						immediate = f.id
					} else {
						p.respond(t, f)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("missing immediate export")
				}
			}
			assertStandRevoked(t, w, old, "loading")
			if order == "close-pending" {
				closeStandOwner(t, w, p)
				return
			}
			transition := p.state(t)
			if order == "superseded" {
				p.device.ClearAfterFarewell()
				p.reply(t, poll, p.state(t))
				p.until(t, w, func(telemetryclient.View) bool { return p.parked != 0 })
				p.reply(t, immediate, transition)
				p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "unavailable" })
				assertStandRevoked(t, w, old, "unavailable")
				w.telemetry.Command("telemetryrefresh", nil)
				p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "off" })
			} else {
				p.reply(t, immediate, transition)
				p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
				if order == "later" {
					p.device.ClearAfterFarewell()
					w.telemetry.Command("telemetryrefresh", nil)
					p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "off" })
				}
				// Return distinct stale bytes at the transition revision. Only
				// the immediate save may replace an equal-revision snapshot.
				stale.Revision = transition.Revision
				p.reply(t, poll, stale)
				p.until(t, w, func(telemetryclient.View) bool { return p.parked != 0 })
			}
			if data, err := w.stand.files.Load(store.StateFile); err != nil || !slices.Equal(data, p.state(t).State) {
				t.Fatal("stale export replaced latest state")
			}
			closeStandOwner(t, w, p)
		})
	}
}
