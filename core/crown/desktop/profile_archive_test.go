package desktop

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"ThroneCore/crown/subscription"
)

// Seed an already imported subscription without contacting any provider.
func localSubscriptionFixture(t *testing.T, w *profileWindow) string {
	t.Helper()
	importText(t, w, libA)
	selectFirstFixed(t, w) // Match the first subscription's fixed choice.
	var state subscription.State
	var data []byte
	if w.source.DB.QueryRow("SELECT records FROM crown_records").Scan(&data) != nil ||
		json.Unmarshal(data, &state) != nil || len(state.Groups) != 1 {
		t.Fatal("missing test record")
	}
	g := &state.Groups[0]
	g.Own = false
	g.URL = "http://127.0.0.1:18080/sub?token=test-only"
	g.Host = "127.0.0.1"
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.source.DB.Exec("UPDATE crown_records SET records=?", data); err != nil {
		t.Fatal(err)
	}
	if _, err = w.source.DB.Exec("UPDATE groups SET url=? WHERE id=?", g.URL, g.ID); err != nil {
		t.Fatal(err)
	}
	w.list, err = w.source.load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	w.idle()
	w.scheduleRefresh(t.Context())
	return g.URL
}

func TestClientDisableAndRestore(t *testing.T) {
	ctx := t.Context()
	dir := sqliteFixtureDir(t, "copy")
	w := clientFixture(t, dir)
	localSubscriptionFixture(t, w)
	saved := w.list.view.Selection.Stored
	w.clientCommand(ctx, profileRequest{command: command{Action: "pages"}, page: pageChange{hours: 6}})
	w.flushSettings()
	w.scheduleRefresh(ctx)
	if w.refresh == nil || w.list.port == 0 {
		t.Fatal("missing active subscription")
	}
	toggle := func(disable bool) {
		t.Helper()
		w.browse(ctx, "sources", 0)
		v := w.sourceView()
		if v == nil || !w.canToggleSource(v.ID) {
			t.Fatal("no current source")
		}
		cmd := profileRequest{command: command{Action: "pages"}, page: pageChange{sourceID: v.ID, disable: disable}}
		w.clientCommand(ctx, cmd)
		if w.choiceDone == nil {
			t.Fatal("not scheduled")
		}
		r := <-w.choiceDone
		if r.err != nil || !r.sourcesChanged {
			t.Fatal("not committed", r.err)
		}
		w.finishChoice(r)
		w.scheduleRefresh(ctx)
		if w.sourceView().ID == v.ID {
			t.Fatal("reused old offer")
		}
		cmd.page.disable = !disable
		w.clientCommand(ctx, cmd)
		if w.choiceDone != nil {
			t.Fatal("accepted stale nonce")
		}
	}
	toggle(true)
	if len(w.list.rows) != 0 || w.list.port != 0 || w.refresh != nil || w.sourceAction() != "blocked" {
		t.Fatal("still active")
	}
	w.browse(ctx, "refreshsource", w.sourceView().ID)
	if w.importDone != nil {
		t.Fatal("disabled source refreshed")
	}
	w.closeClient()
	w.runner, w.telemetry = nil, nil
	w.source.DB.Close()
	w = clientFixture(t, dir)
	if w.refresh != nil || w.list.port != 0 || w.list.view.Selection.Stored != saved {
		t.Fatal("disabled state lost")
	}
	importText(t, w, libB)
	if w.list.port != 0 || w.list.label != "" {
		t.Fatal("auto-selected another provider")
	}
	toggle(false)
	if w.refresh == nil || w.list.port != 2080 || w.list.view.Selection.Stored != saved || w.list.label != "DE" {
		t.Fatal("lost original choice")
	}
	toggle(true)
	managedPick(t, w, "auto", "Auto")
	if w.list.port == 0 {
		t.Fatal("explicit replacement rejected")
	}
}

func TestClientArchiveRollsBackOnStaleGeneration(t *testing.T) {
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	localSubscriptionFixture(t, w)
	w.browse(t.Context(), "sources", 0)
	id := w.sourceView().ID
	if _, err := w.source.DB.Exec("UPDATE crown_library SET revision=revision+1"); err != nil {
		t.Fatal(err)
	}
	w.toggleSource(t.Context(), pageChange{sourceID: id, disable: true})
	if w.choiceDone == nil {
		t.Fatal("not scheduled")
	}
	r := <-w.choiceDone
	w.finishChoice(r)
	var hidden bool
	if r.err == nil || w.source.DB.QueryRow("SELECT archive FROM groups").Scan(&hidden) != nil || hidden || w.list.port == 0 {
		t.Fatal("stale archive applied")
	}
}
