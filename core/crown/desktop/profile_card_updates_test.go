package desktop

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/shortcuts"
)

// Use the actual private client initialization, including every table created
// by openClient. Stop before activation and renderer launch. The synthetic
// stand has neither a login item nor an update checker.
func cardStartup(t *testing.T, dir string, keys *keyFixture) *profileWindow {
	t.Helper()
	w := clientFixture(t, dir)
	w.idle()
	w.state.Visible = true
	w.prepareStartup("SHOW")
	w.hotkeys.open(t.Context(), w.source, true, keys.start)
	t.Cleanup(w.hotkeys.close)
	if w.hotkeys.current.view.Error != "" || w.hotkeys.current.view.Revision == "" ||
		w.appUpdates.view.Status != "idle" || w.appUpdates.checker != nil || w.appUpdates.timer != nil || w.startupPending {
		t.Fatal("unexpected startup state")
	}
	return w
}

func TestCardRemovalOwnerStartup(t *testing.T) {
	for _, saved := range []bool{false, true} {
		name := "defaults"
		if saved {
			name = "saved"
		}
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "copy")
			var settings updateView
			var bindings hotkeyView
			var restored int64
			check := func(t *testing.T, w *profileWindow) {
				t.Helper()
				var revision, keyRevision, show, toggle string
				var automatic, wifi bool
				var preview sql.NullBool
				err := w.source.DB.QueryRow(`SELECT u.revision,automatic,wifi,preview,k.revision,show_key,toggle_key
 FROM crown_updates u JOIN crown_hotkeys k USING(id) WHERE u.id=1`).Scan(&revision, &automatic, &wifi, &preview, &keyRevision, &show, &toggle)
				if err != nil || w.appUpdates.view != settings || w.hotkeys.current.view != bindings ||
					revision != settings.Revision || automatic != settings.Automatic || wifi != settings.Wifi ||
					preview.Valid != saved || preview.Valid && preview.Bool != settings.Preview ||
					keyRevision != bindings.Revision || show != bindings.Show || toggle != bindings.Toggle {
					t.Fatal("owner settings changed")
				}
			}
			// Subtest cleanup closes the registrar, client and database before reopen.
			if !t.Run("remove-and-undo", func(t *testing.T) {
				keys := new(keyFixture)
				w := cardStartup(t, dir, keys)
				if saved {
					keyChange(t, w, shortcuts.ShowMainWindow, "F10")
					keyChange(t, w, shortcuts.ToggleConnection, "F11")
					saveUpdate(t, &w.appUpdates, "wifi", false)
					saveUpdate(t, &w.appUpdates, "preview", false)
					saveUpdate(t, &w.appUpdates, "automatic", false)
				}
				settings, bindings = w.appUpdates.view, w.hotkeys.current.view
				if settings.Status != "idle" || settings.Automatic == saved || settings.Wifi == saved || settings.Preview == saved ||
					bindings.ShowActive != saved || bindings.ToggleActive != saved || saved && (bindings.Show != "F10" || bindings.Toggle != "F11") {
					t.Fatal("expected preferences were not committed")
				}
				live, attempts := keys.live, len(keys.attempts)
				check(t, w)
				importText(t, w, "socks://west.example.test:1081#West")
				selectFirstFixed(t, w)
				id, rev := w.list.view.Selection.Stored.Server, w.list.generation
				if !w.cardView().RemoveSelected {
					t.Fatal("missing removal offer")
				}
				if err := runRemoval(t, w, cardChange{Action: "remove", ID: personalHandle(id)}); err != nil {
					t.Fatal("removal after startup", err)
				}
				check(t, w)
				token := w.cardView().Undo
				if token == "" || len(w.list.ids) != 0 || w.list.generation != rev+1 {
					t.Fatal("removal not committed")
				}
				if err := runRemoval(t, w, cardChange{Action: "undo", ID: token}); err != nil {
					t.Fatal("Undo after startup", err)
				}
				check(t, w)
				restored = w.list.view.Selection.Stored.Server
				if restored <= 0 || restored == id || w.list.generation != rev+2 || w.cardView().Undo != "" || keys.live != live || len(keys.attempts) != attempts {
					t.Fatal("Undo did not restore the selection or changed shortcut registration")
				}
			}) {
				return
			}
			keys := new(keyFixture)
			w := cardStartup(t, dir, keys)
			check(t, w)
			if w.list.view.Selection.Stored.Server != restored || w.list.label != "West" || w.cardView().Undo != "" || (keys.live != nil) != saved {
				t.Fatal("unexpected library or shortcut state after reopen")
			}
		})
	}
}

func TestCardRemovalUpdateDependencyGuards(t *testing.T) {
	// Change the real schema after startup, including between removal and Undo.
	const replace = "DROP TABLE crown_updates; CREATE TABLE "
	for name, stmt := range map[string]string{
		"unknown table":     "CREATE TABLE crown_updates_extra(id INTEGER)",
		"credential column": "ALTER TABLE crown_updates ADD COLUMN credential_id INTEGER",
		"generated column":  "ALTER TABLE crown_updates ADD COLUMN otp_id INTEGER AS (id)",
		"profile reference": "ALTER TABLE crown_updates ADD COLUMN profile_id INTEGER REFERENCES profiles(id)",
		"other reference":   replace + strings.Replace(updateTable, "wifi INTEGER", "wifi INTEGER REFERENCES groups(id)", 1),
		"missing column":    "ALTER TABLE crown_updates DROP COLUMN preview",
		"different type":    replace + strings.Replace(updateTable, "preview INTEGER", "preview TEXT", 1),
		"missing check":     replace + strings.Replace(updateTable, " CHECK(revision>0)", "", 1),
		"not strict":        replace + strings.TrimSuffix(updateTable, " STRICT"),
		"trigger":           "CREATE TRIGGER foreign_trigger AFTER UPDATE ON crown_updates BEGIN SELECT 1; END",
		"index":             "CREATE INDEX foreign_index ON crown_updates(revision)",
		"view":              "CREATE VIEW foreign_view AS SELECT id FROM crown_updates",
		"shortcut binding":  "ALTER TABLE crown_hotkeys ADD COLUMN otp_id INTEGER",
		"chain":             "UPDATE groups SET front_proxy_id=1",
		"route":             "UPDATE route_profiles SET endpoint_profile_ids='[1]'",
	} {
		for _, action := range []string{"remove", "undo"} {
			t.Run(name+"/"+action, func(t *testing.T) {
				w := cardStartup(t, filepath.Join(t.TempDir(), "copy"), new(keyFixture))
				importText(t, w, "socks://west.example.test:1081#West")
				id := personalHandle(w.list.view.Servers.Own[0].ID)
				if action == "undo" {
					if err := runRemoval(t, w, cardChange{Action: "remove", ID: id}); err != nil {
						t.Fatal(err)
					}
					id = w.cardView().Undo
				}
				if _, err := w.source.DB.Exec(stmt); err != nil {
					t.Fatal(err)
				}
				snapshot := func() string {
					t.Helper()
					var state string
					if err := w.source.DB.QueryRow(`SELECT revision||prefs||records||(SELECT profiles_json FROM groups)||
 coalesce((SELECT group_concat(id||outbound_json) FROM profiles),'') FROM crown_library,crown_records`).Scan(&state); err != nil {
						t.Fatal(err)
					}
					return state
				}
				before, rev := snapshot(), w.list.generation
				if err := runRemoval(t, w, cardChange{Action: action, ID: id}); err != errRemovalDependency ||
					w.list.generation != rev || snapshot() != before || w.cardView().Undo != "" {
					t.Fatal("dependency not rejected atomically", err)
				}
			})
		}
	}
}
