//go:build linux && crown_peer_vm

package desktop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/desktop/game"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
)

// The external VM flag must precede transitionFixture, which sets its own
// flag for synthetic Qt data. Only the dedicated offline sibling may run.
func TestSystemPeerReopen(t *testing.T) {
	if os.Getenv("CROWN_LIBRARY_TEST_VM") != "1" {
		t.Skip("requires an isolated disposable VM")
	}
	telemetryclient.New(t.Context(), telemetryclient.Options{}).Close()
	cfg := telemetry.Std().Config()
	if cfg.URL != "https://127.0.0.1:4141" || !slices.Equal(cfg.DomainHashes, []string{telemetry.DomainHash("one.example.test")}) || len(cfg.Keys) != 0 {
		t.Fatal("wrong synthetic owner configuration")
	}
	w := linkedDeviceWindow(t)
	dir := w.source.systemDir
	var reads atomic.Int32
	opts := systemTestOwner(t, w, func() (deviceFacts, error) {
		reads.Add(1)
		return systemTestFacts(), nil
	}, func(r, id int64, raw string) bool {
		return r > 0 && id == 1 && raw == ownerURL
	})
	root := filepath.Dir(opts.upgrade.session.ConfigDir)
	ref := opts.upgrade.point.Reference()
	var previous acceptedRequestIdentity
	var oldRun <-chan int
	for i, body := range []string{libA, libB} {
		if i != 0 {
			opts.upgrade = upgradeFlowOpen(t, root, ref)
			w = repairFixture(t, dir)
		}
		revision := w.list.generation
		policy := *opts.peer
		policy.decision = func(r, id int64, raw string) (peerDecision, string) {
			if r != revision+1 || id != 1 || raw != ownerURL {
				return 0, ""
			}
			return peerGranted, flowMachineID
		}
		session := opts
		session.peer = &policy
		launches := isolatedPeerPolicy(t, &session)
		src, err := NewLibrarySource(t.Context(), w.source.DB, nil, session)
		qtClientOK(t, err)
		w.source.library = src.library
		if i != 0 && (previous.revision != revision || previous.stillAllowed(src.library, revision) ||
			previous.source.allow(revision, 1, ownerURL, flowMachineID)) {
			t.Fatal("reopened library retained a previous device grant")
		}
		oldRun = systemPeerSession(t, w, body, oldRun, launches, &reads, int32(i))
		previous = w.list.requestIdentities[1]
		qtClientOK(t, w.source.DB.Close())
		qtClientOK(t, session.upgrade.session.Close())
		if previous.stillAllowed(src.library, revision+1) || launches.Load() != 1 || reads.Load() != int32(i+1) {
			t.Fatal("unexpected session lifetime or repeated lookup or launch")
		}
		t.Logf("session %d verified one device lookup, one joined peer and one completed course", i+1)
	}
}

func systemPeerSession(t *testing.T, w *profileWindow, body string, oldRun <-chan int, launches, reads *atomic.Int32, priorReads int32) <-chan int {
	t.Helper()
	ctx := t.Context()
	w.telemetry = telemetryclient.New(ctx, telemetryclient.Options{})
	w.prepareTelemetryPeer(ctx)
	p := w.peer
	if p == nil {
		t.Fatal("missing peer authority")
	}
	var pipe *telemetryPipe
	defer func() {
		// serve holds the seal until the child has been waited for.
		w.retireTelemetryPeer()
		p.wg.Wait()
		w.telemetry.Close()
		if pipe != nil {
			select {
			case <-pipe.done:
			default:
				t.Error("peer still live after shutdown")
			}
		}
	}()

	w.scheduleRefresh(ctx)
	if p.ctx.Err() != nil || p.ready != nil || p.active || launches.Load() != 0 || reads.Load() != priorReads || len(w.list.requestIdentities) != 0 {
		t.Fatal("startup used a stored URL or stale request as authority")
	}
	rev := w.list.generation
	ownerReply(w, flowMachineID, "", body)
	w.source.library.identity = nil
	// finishImport schedules the committed roster. Only that path starts
	// the peer. Neither the reservation nor the handshake is faked here.
	importText(t, w, ownerURL)
	g := ownerState(t, w).Groups[0]
	a := w.list.requestIdentities[1]
	if !g.TriedAt.IsZero() || w.list.generation != rev+1 || a.revision != rev+1 || a.custom ||
		a.source == nil || a.source != w.source.library.peer.source || a.source.system == nil ||
		a.request != (telemetry.Subscription{URL: ownerURL, HWID: flowMachineID}) || reads.Load() != priorReads+1 ||
		p.ready == nil || !w.currentPeerLaunch() {
		t.Fatal("no launch from fresh verified request")
	}
	select {
	case pipe = <-w.peerReady():
		if pipe == nil || launches.Load() != 1 {
			t.Fatal("missing verified offline peer")
		}
	case <-time.After(12 * time.Second):
		t.Fatal("peer handshake timed out")
	case <-ctx.Done():
		t.Fatal("owner stopped before handoff")
	}
	w.finishTelemetryLaunch(pipe)
	if !p.active || p.ready != nil || p.ctx.Err() != nil {
		t.Fatal("owner rejected peer handoff")
	}
	view := systemPeerView(t, w, false)
	run := w.telemetry.RunScores()
	if !w.telemetry.Registered() || run == nil || run == oldRun || view.CanSend {
		t.Fatal("missing fresh private runner grant")
	}
	w.refreshCommittedPeer()
	if run != w.telemetry.RunScores() || launches.Load() != 1 || p.ctx.Err() != nil {
		t.Fatal("unchanged roster replaced the session")
	}
	if oldRun != nil {
		w.finishedRun(oldRun, 91)
		if w.telemetry.View().BoardState != view.BoardState {
			t.Fatal("stale game channel accepted")
		}
	}
	score := playSystemCourse(t, w, run)
	w.finishedRun(run, score)
	v := systemPeerView(t, w, true)
	top := []telemetryclient.Score{{Name: "Test", Score: int32(score)}}
	if oldRun != nil {
		top = append([]telemetryclient.Score{{Name: "Лидер", Score: int32(score + 5)}}, top...)
	}
	wantView := telemetryclient.View{
		Mode: "enabled", Runner: true, BoardState: "ready",
		Board: &telemetryclient.Board{Name: "Test", Best: int32(score), Rank: int64(priorReads) + 1, Top: top},
	}
	if !reflect.DeepEqual(v, wantView) {
		t.Fatal("unexpected Runner response")
	}
	data, err := p.files.Load(store.StateFile)
	saved := telemetry.NewAt(telemetry.Std().Config(), time.Now, func() int64 { return 123 }, func() telemetry.NetContext { return telemetry.NetContext{} })
	want := []telemetry.Identity{{Sub: telemetry.SubHash("a"), HWID: flowMachineID}}
	if err != nil || saved.RestoreState(data) != nil || saved.Enabled() || !slices.Equal(saved.Pairs(), want) {
		t.Fatal("missing or duplicate registered identity in saved state")
	}
	// A lost transport must invalidate even an otherwise unchanged roster.
	consent := w.telemetry.RemoteConsent()
	if consent == nil || consent.Err() != nil {
		t.Fatal("lost authority before disconnection")
	}
	for _, invalid := range []string{`""`, `"Bad name"`} {
		w.telemetry.Command("gamename", []byte(invalid))
		if !reflect.DeepEqual(w.telemetry.View(), wantView) {
			t.Fatal("invalid nickname changed the current board")
		}
	}
	w.telemetry.Command("gamename", []byte(`"runner2"`))
	named := systemPeerView(t, w, true)
	// Preserve both the original snapshot and the other player's row.
	board := *wantView.Board
	board.Name = "runner2"
	board.Top = slices.Clone(board.Top)
	board.Top[board.Rank-1].Name = board.Name
	wantName := wantView
	wantName.Board = &board
	// An unexpected or repeated Runner frame closes the fixture. A fresh
	// status reply must still succeed under this same registration.
	if !reflect.DeepEqual(named, wantName) || w.telemetry.RunScores() != run || !w.telemetry.ConfirmRemote(consent) {
		t.Fatal("rename failed, replaced the grant or changed the score or rank")
	}
	if oldRun == nil {
		pipe.close()
	} else {
		w.telemetry.Command("leaderboard", nil)
		select {
		case <-pipe.done:
		case <-time.After(4 * time.Second):
			t.Fatal("child did not exit on the pending leaderboard read")
		}
	}
	p.wg.Wait()
	after := w.telemetry.View()
	if after != (telemetryclient.View{Mode: "unavailable", BoardState: "off"}) {
		t.Fatal("old board survived disconnect")
	}
	w.refreshCommittedPeer()
	if consent.Err() == nil || w.telemetry.RunScores() != nil || w.telemetry.RemoteConsent() != nil ||
		w.telemetry.Registered() || p.ctx.Err() == nil || p.ready != nil || launches.Load() != 1 {
		t.Fatal("peer loss retained consent or restarted the child")
	}
	// Serialize only the exact, checked public views. Neither the rename
	// nor the disconnect may have changed an earlier board in place.
	if !reflect.DeepEqual(v, wantView) || !reflect.DeepEqual(named, wantName) {
		t.Fatal("a previously published board was mutated")
	}
	nameLine, err := json.Marshal(named)
	if err != nil {
		t.Fatal("failed to encode nickname view")
	}
	line, err := json.Marshal(struct {
		Score  int                  `json:"score"`
		Before telemetryclient.View `json:"before"`
		After  telemetryclient.View `json:"after"`
	}{score, v, after})
	if err != nil {
		t.Fatal("failed to encode game views")
	}
	fmt.Printf("CROWN_PLAY %s\n", line)
	fmt.Printf("CROWN_NAME %s\n", nameLine)
	return run
}

func systemPeerView(t *testing.T, w *profileWindow, board bool) telemetryclient.View {
	t.Helper()
	limit := time.After(10 * time.Second)
	for {
		v := w.telemetry.View()
		if v.Mode == "enabled" && v.Runner && (!board || v.BoardState == "ready") {
			return v
		}
		select {
		case <-w.telemetry.Changed():
		case <-w.telemetry.Done():
			t.Fatal("peer disconnected before response")
		case <-limit:
			t.Fatal("timed out waiting for registration or Runner")
		}
	}
}

// Play using the same clock, commands, frame mailbox and consent channel
// as the owner. There is no score in any command sent to the game.
func playSystemCourse(t *testing.T, w *profileWindow, run chan int) int {
	t.Helper()
	w.runner = game.New(w.source.systemDir)
	defer func() {
		w.runner.Close()
		w.runner = nil
	}()
	type course struct {
		Over   bool
		Time   float64
		Notice string
		Score  int
		Items  []struct {
			Kind int
			X    float64
		}
	}
	type frame struct {
		Winter, Paused, SaveFailed bool
		Best                       int
		Course                     *course
	}
	limit := time.After(10 * time.Second)
	step := func(cmd string) frame {
		t.Helper()
		if w.telemetry.RunScores() != run || !w.runner.SendForRun([]byte(cmd), run) {
			t.Fatal("game input or consent lost")
		}
		select {
		case raw := <-w.runner.Frames():
			var message struct {
				Game frame `json:"game"`
			}
			if json.Unmarshal([]byte(raw), &message) != nil || message.Game.Paused || message.Game.SaveFailed {
				t.Fatal("invalid game frame")
			}
			return message.Game
		case <-limit:
			t.Fatal("timed out waiting for a game frame")
		case <-w.telemetry.Done():
			t.Fatal("peer stopped during the game")
		}
		return frame{}
	}
	if step(`{"op":"show"}`).Course != nil {
		t.Fatal("unexpected course at startup")
	}
	f := step(`{"op":"press"}`)
	ticker := time.NewTicker(30 * time.Millisecond)
	defer ticker.Stop()
	jumped := false
	for f.Course != nil && !f.Course.Over {
		// In summer the first hazard can be a bat. The player runs
		// underneath by default, so jump as it approaches. X is arrival
		// time on foot, unlike the winter course's distance coordinate.
		if !f.Winter && !jumped {
			const bat = 5
			for _, item := range f.Course.Items {
				if item.Kind == bat && item.X-f.Course.Time <= .33 {
					f = step(`{"op":"press"}`)
					jumped = true
					break
				}
			}
		}
		select {
		case <-ticker.C:
			f = step(`{"op":"tick","width":680}`)
		case <-limit:
			t.Fatal("game did not finish on the first obstacle")
		}
	}
	c := f.Course
	if c == nil || !c.Over || c.Time <= 0 || c.Notice != "collision" || c.Score <= 0 || f.Best < c.Score {
		t.Fatal("missing natural end of course")
	}
	// The frame and score are independent sends. Drain the score only
	// after the final frame, before sending any further command.
	select {
	case score := <-run:
		if score != c.Score || score > 90 || w.telemetry.RunScores() != run {
			t.Fatal("score disagrees with final frame or consent")
		}
		return score
	case <-limit:
		t.Fatal("missing completed game score")
	case <-w.telemetry.Done():
		t.Fatal("lost authority before game score")
	}
	return 0
}
