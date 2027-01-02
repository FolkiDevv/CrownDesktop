package desktop

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"ThroneCore/crown/desktop/routing"
)

func runRemoval(t *testing.T, w *profileWindow, c cardChange) error {
	t.Helper()
	c.Revision = w.cardView().Revision
	w.cardCommand(t.Context(), c)
	if w.choiceDone == nil {
		t.Fatal("card edit did not start", c.Action, w.state.Phase, w.cardView().Remove, w.cards.builtinOwn)
	}
	job := w.choiceDone
	w.cardCommand(t.Context(), c)
	if w.choiceDone != job || w.cardView().Edit {
		t.Fatal("concurrent edit")
	}
	r := <-job
	w.finishChoice(r)
	if r.sourcesChanged {
		w.scheduleRefresh(t.Context())
	}
	return r.err
}

func TestCardRemovalSelected(t *testing.T) {
	w := repairFixture(t, filepath.Join(t.TempDir(), "copy"))
	w.source.library.options = freshOptions(false)
	importText(t, w, libA+"\n"+libB)
	selectFirstFixed(t, w)
	id := w.list.view.Selection.Stored.Server
	handle := personalHandle(id)
	if err := runRemoval(t, w, cardChange{Action: "rename", Name: "West", ID: handle}); err != nil {
		t.Fatal(err)
	}
	old := w.list
	cmd := cardChange{Action: "remove", ID: handle, Revision: w.cardView().Revision}
	if err := runRemoval(t, w, cmd); err != nil {
		t.Fatal(err)
	}
	token := w.cardView().Undo
	if len(token) != 16 || w.list.generation != old.generation+1 || w.list.view.Selection.Stored != routing.AutoChoice() ||
		len(w.list.view.Servers.Own) != 1 || w.list.view.Servers.Own[0].ID != old.view.Servers.Own[1].ID || w.cancel != nil {
		t.Fatal("deleted the wrong server or changed connection state")
	}
	var clean bool
	if w.source.DB.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM profiles WHERE id=?)
 AND NOT EXISTS(SELECT 1 FROM crown_card_names WHERE handle=?)
 AND instr(records,'one.example.test')=0 FROM crown_records`, id, handle).Scan(&clean) != nil || !clean {
		t.Fatal("deleted data still referenced")
	}
	if data, err := json.Marshal(w.cardView()); err != nil || bytes.Contains(data, []byte("example.test")) || bytes.Contains(data, []byte("ss://")) {
		t.Fatal("card metadata leaked")
	}
	w.cardCommand(t.Context(), cmd)
	w.cardCommand(t.Context(), cardChange{Action: "undo", ID: handle, Revision: w.cardView().Revision})
	if w.choiceDone != nil {
		t.Fatal("accepted replay or unbound undo")
	}
	if err := runRemoval(t, w, cardChange{Action: "undo", ID: token}); err != nil {
		t.Fatal(err)
	}
	own := w.list.view.Servers.Own
	if len(own) != 2 || own[0].ID == id || own[0].Name != old.view.Servers.Own[0].Name || own[1].ID != old.view.Servers.Own[1].ID ||
		w.list.view.Selection.Stored != routing.ServerChoice(own[0].ID) || w.list.label != "West" ||
		w.cardView().Undo != "" || w.cards.removal.record.ID != 0 || w.cancel != nil {
		t.Fatal("Undo did not restore position, alias, choice or clear the private record")
	}
}

func TestCardRemovalLast(t *testing.T) {
	for _, fixed := range []bool{false, true} {
		dir := filepath.Join(t.TempDir(), "copy")
		w := repairFixture(t, dir)
		importText(t, w, libA)
		if fixed {
			selectFirstFixed(t, w)
		}
		remove := func() {
			t.Helper()
			if err := runRemoval(t, w, cardChange{Action: "remove", ID: personalHandle(w.list.view.Servers.Own[0].ID)}); err != nil {
				t.Fatal(err)
			}
			if w.cardView().Undo == "" || w.state.Phase != "empty" || w.list.port != 0 || len(w.list.ids) != 0 ||
				w.list.view.Selection.Stored != routing.AutoChoice() || w.cards.builtinOwn == 0 {
				t.Fatal("invalid last deletion", w.state.Phase)
			}
		}
		remove()
		if err := runRemoval(t, w, cardChange{Action: "undo", ID: w.cardView().Undo}); err != nil {
			t.Fatal(err)
		}
		if w.state.Phase != "ready" || len(w.list.ids) != 1 || (w.list.view.Selection.Stored.Kind == routing.ChoiceServer) != fixed {
			t.Fatal("last Undo lost selection")
		}
		remove()
		token := w.cardView().Undo
		if err := w.source.DB.Close(); err != nil {
			t.Fatal(err)
		}
		w = repairFixture(t, dir)
		w.scheduleRefresh(t.Context())
		w.cardCommand(t.Context(), cardChange{Action: "undo", ID: token, Revision: w.cardView().Revision})
		if w.state.Phase != "empty" || w.cardView().Undo != "" || w.choiceDone != nil || w.list.view.Selection.Stored != routing.AutoChoice() {
			t.Fatal("restart revived deleted server or Undo")
		}
		importText(t, w, libB)
		if len(w.list.ids) != 1 || w.list.view.Servers.Own[0].Name != "NL" {
			t.Fatal("empty personal group not reusable")
		}
	}
}

func TestCardRemovalInvalidation(t *testing.T) {
	for name, invalidate := range map[string]func(*profileWindow){
		"expiry":     func(w *profileWindow) { w.cards.removal.expires = time.Now().Add(-time.Second) },
		"hidden":     func(w *profileWindow) { w.state.Visible = false },
		"connection": func(w *profileWindow) { w.cards.session++ },
		"revision":   func(w *profileWindow) { w.list.generation++ },
	} {
		t.Run(name, func(t *testing.T) {
			w := repairFixture(t, filepath.Join(t.TempDir(), "copy"))
			importText(t, w, libA+"\n"+libB)
			selectFirstFixed(t, w)
			choice := w.list.view.Selection.Stored
			if err := runRemoval(t, w, cardChange{Action: "remove", ID: personalHandle(w.list.view.Servers.Own[1].ID)}); err != nil {
				t.Fatal(err)
			}
			if w.list.view.Selection.Stored != choice || w.removalExpiry() == nil {
				t.Fatal("unrelated choice changed or timer missing")
			}
			token := w.cardView().Undo
			invalidate(w)
			w.invalidateRemoval()
			w.cardCommand(t.Context(), cardChange{Action: "undo", ID: token, Revision: w.cardView().Revision})
			if w.choiceDone != nil || w.cards.removal.record.ID != 0 || w.removalExpiry() != nil || w.cardView().Undo != "" {
				t.Fatal("stale Undo retained")
			}
		})
	}
}

func TestCardRemovalRefusals(t *testing.T) {
	for name, stmt := range map[string]string{
		"legacy":           "PRAGMA application_id=0",
		"unknown binding":  "CREATE TABLE otp_binding(profile_id INTEGER)",
		"extra reference":  "ALTER TABLE crown_card_names ADD COLUMN profile_id INTEGER REFERENCES profiles(id)",
		"chain":            "UPDATE groups SET front_proxy_id=(SELECT min(id) FROM profiles)",
		"route":            "INSERT INTO route_profiles(id,default_outbound_id) SELECT 2,min(id) FROM profiles",
		"stale generation": "UPDATE crown_library SET revision=revision+1",
		"mismatched order": "UPDATE groups SET profiles_json='[]'",
		"stale projection": "UPDATE profiles SET outbound_json='{}'",
		"late failure":     `CREATE TEMP TRIGGER fail_update BEFORE UPDATE ON crown_library BEGIN SELECT RAISE(ABORT,'rollback'); END`,
	} {
		t.Run(name, func(t *testing.T) {
			w := repairFixture(t, filepath.Join(t.TempDir(), "copy"))
			importText(t, w, libA+"\n"+libB)
			selectFirstFixed(t, w)
			id := personalHandle(w.list.view.Selection.Stored.Server)
			if err := runRemoval(t, w, cardChange{Action: "rename", Name: "West", ID: id}); err != nil {
				t.Fatal(err)
			}
			if _, err := w.source.DB.Exec(stmt); err != nil {
				t.Fatal(err)
			}
			snapshot := func() string {
				t.Helper()
				var value string
				if err := w.source.DB.QueryRow(`SELECT revision||prefs||records||(SELECT profiles_json FROM groups)||
 (SELECT group_concat(id||outbound_json) FROM profiles)||(SELECT group_concat(handle||label) FROM crown_card_names)
 FROM crown_library,crown_records`).Scan(&value); err != nil {
					t.Fatal("snapshot unavailable")
				}
				return value
			}
			before := snapshot()
			if err := runRemoval(t, w, cardChange{Action: "remove", ID: id}); err == nil || w.cardView().Undo != "" || before != snapshot() {
				t.Fatal("unsafe or partial deletion")
			}
		})
	}
}

func TestCardRemovalOwnerGuards(t *testing.T) {
	w := repairFixture(t, filepath.Join(t.TempDir(), "copy"))
	importText(t, w, libA)
	selectFirstFixed(t, w)
	cmd := cardChange{Action: "remove", ID: personalHandle(w.list.view.Selection.Stored.Server), Revision: w.cardView().Revision}
	reject := func() {
		t.Helper()
		w.cardCommand(t.Context(), cmd)
		if w.choiceDone != nil {
			t.Fatal("unsafe request started")
		}
	}
	w.cancel = func() {}
	reject()
	w.cancel = nil
	w.startupState.Connect = true
	reject()
	w.startupState.Connect = false
	dir := w.source.systemDir
	w.source.systemDir = ""
	reject()
	w.source.systemDir = dir
	w.browser.open = true
	reject()
	w.browser.open = false
	if _, err := w.source.DB.Exec("CREATE TABLE crown_startup(id INTEGER PRIMARY KEY,connect INTEGER); INSERT INTO crown_startup VALUES(1,1)"); err != nil {
		t.Fatal(err)
	}
	if err := runRemoval(t, w, cmd); err != errRemovalStartup || w.cardView().Undo != "" {
		t.Fatal("persisted startup consent not checked", err)
	}
}

func TestCardRemovalProviderAndStaleUndo(t *testing.T) {
	w := repairFixture(t, filepath.Join(t.TempDir(), "copy"))
	localSubscriptionFixture(t, w)
	choice := w.list.view.Selection.Stored
	importText(t, w, libB)
	w.cardCommand(t.Context(), cardChange{Action: "remove", ID: personalHandle(choice.Server), Revision: w.cardView().Revision})
	if w.choiceDone != nil {
		t.Fatal("provider deletion scheduled")
	}
	if err := runRemoval(t, w, cardChange{Action: "remove", ID: personalHandle(w.list.view.Servers.Own[0].ID)}); err != nil {
		t.Fatal(err)
	}
	if w.list.view.Selection.Stored != choice || len(w.list.ids) != 1 {
		t.Fatal("provider choice changed")
	}
	if _, err := w.source.DB.Exec("UPDATE crown_library SET revision=revision+1"); err != nil {
		t.Fatal(err)
	}
	if err := runRemoval(t, w, cardChange{Action: "undo", ID: w.cardView().Undo}); err == nil {
		t.Fatal("restored across revision")
	}
	list, err := w.source.load(t.Context(), nil)
	if err != nil || len(list.ids) != 1 || list.view.Selection.Stored != choice || w.cardView().Undo != "" {
		t.Fatal("stale Undo changed the library")
	}
}

func TestCardRemovalUndoRollback(t *testing.T) {
	for name, stmt := range map[string]string{
		"records changed": "UPDATE crown_records SET records=CAST(records||' ' AS BLOB)",
		"late failure":    `CREATE TEMP TRIGGER fail_update BEFORE UPDATE ON crown_library BEGIN SELECT RAISE(ABORT,'rollback'); END`,
	} {
		t.Run(name, func(t *testing.T) {
			w := repairFixture(t, filepath.Join(t.TempDir(), "copy"))
			importText(t, w, libA)
			selectFirstFixed(t, w)
			if err := runRemoval(t, w, cardChange{Action: "remove", ID: personalHandle(w.list.view.Selection.Stored.Server)}); err != nil {
				t.Fatal(err)
			}
			if _, err := w.source.DB.Exec(stmt); err != nil {
				t.Fatal(err)
			}
			if err := runRemoval(t, w, cardChange{Action: "undo", ID: w.cardView().Undo}); err == nil || w.cards.removal.record.ID != 0 {
				t.Fatal("unbound or repeated Undo")
			}
			var clean bool
			if w.source.DB.QueryRow(`SELECT revision=? AND NOT EXISTS(SELECT 1 FROM profiles)
 AND (SELECT profiles_json FROM groups)='[]' AND instr(records,'one.example.test')=0
 FROM crown_library,crown_records`, w.list.generation).Scan(&clean) != nil || !clean {
				t.Fatal("Undo was partially applied")
			}
		})
	}
}
