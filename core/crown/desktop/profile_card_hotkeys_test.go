package desktop

import (
	"path/filepath"
	"testing"

	"ThroneCore/crown/desktop/shortcuts"
)

func TestCardRemovalAfterHotkeyOpen(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		supported, vm, saved bool
	}{
		{"supported", true, false, false},
		{"unsupported", false, false, false},
		{"vm-default", true, true, false},
		{"active", true, false, true},
		{"inactive", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "copy")
			if tc.saved {
				prior := keyOwner(t, dir, new(keyFixture), true)
				if !keyChange(t, prior, shortcuts.ShowMainWindow, "F10").ShowActive ||
					!keyChange(t, prior, shortcuts.ToggleConnection, "F11").ToggleActive {
					t.Fatal("failed to save synthetic shortcuts")
				}
				prior.hotkeys.close()
				if err := prior.source.DB.Close(); err != nil {
					t.Fatal(err)
				}
			}
			w := repairFixture(t, dir)
			w.source.library.options = freshOptions(tc.vm)
			f := new(keyFixture)
			w.hotkeys.open(t.Context(), w.source, tc.supported, f.start)
			defer w.hotkeys.close()
			view, live, attempts := w.hotkeys.current.view, f.live, len(f.attempts)
			if view.Error != "" || view.Revision == "" || (live != nil) != (tc.saved && tc.supported) {
				t.Fatal("unexpected startup")
			}
			checkKeys := func() {
				t.Helper()
				var revision, show, toggle string
				if err := w.source.DB.QueryRow("SELECT revision,show_key,toggle_key FROM crown_hotkeys WHERE id=1").Scan(&revision, &show, &toggle); err != nil ||
					revision != view.Revision || show != view.Show || toggle != view.Toggle ||
					w.hotkeys.current.view != view || f.live != live || len(f.attempts) != attempts {
					t.Fatal("shortcut configuration or registration changed")
				}
			}
			importText(t, w, libA)
			if !w.cardView().Remove {
				t.Fatal("missing removal offer")
			}
			old, rev := w.list.view.Servers.Own[0], w.list.generation
			if err := runRemoval(t, w, cardChange{Action: "remove", ID: personalHandle(old.ID)}); err != nil {
				t.Fatal(err)
			}
			checkKeys()
			token := w.cardView().Undo
			if token == "" || len(w.list.ids) != 0 || w.list.generation != rev+1 {
				t.Fatal("removal was not committed")
			}
			if err := runRemoval(t, w, cardChange{Action: "undo", ID: token}); err != nil {
				t.Fatal(err)
			}
			checkKeys()
			own := w.list.view.Servers.Own
			if len(own) != 1 || own[0].ID == old.ID || own[0].Name != old.Name || w.list.generation != rev+2 || w.cardView().Undo != "" {
				t.Fatal("Undo did not restore the personal server once")
			}
		})
	}
}

func TestCardRemovalHotkeyDependencyGuards(t *testing.T) {
	const replace = "DROP TABLE crown_hotkeys; CREATE TABLE crown_hotkeys("
	for name, stmt := range map[string]string{
		"unknown table":         "CREATE TABLE crown_hotkeys_extra(id INTEGER)",
		"credential column":     "ALTER TABLE crown_hotkeys ADD COLUMN credential_id INTEGER",
		"generated column":      "ALTER TABLE crown_hotkeys ADD COLUMN otp_id INTEGER AS (id)",
		"profile reference":     "ALTER TABLE crown_hotkeys ADD COLUMN profile_id INTEGER REFERENCES profiles(id)",
		"different foreign key": replace + "id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL CHECK(revision>0), show_key TEXT NOT NULL REFERENCES groups(name), toggle_key TEXT NOT NULL) STRICT",
		"missing column":        replace + "id INTEGER PRIMARY KEY, revision INTEGER, show_key TEXT) STRICT",
		"different type":        replace + "id INTEGER PRIMARY KEY, revision TEXT, show_key TEXT, toggle_key TEXT) STRICT",
		"missing checks":        replace + "id INTEGER PRIMARY KEY, revision INTEGER NOT NULL, show_key TEXT NOT NULL, toggle_key TEXT NOT NULL) STRICT",
		"not strict":            replace + "id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL CHECK(revision>0), show_key TEXT NOT NULL, toggle_key TEXT NOT NULL)",
		"trigger":               "CREATE TRIGGER foreign_trigger AFTER UPDATE ON crown_hotkeys BEGIN SELECT 1; END",
		"view":                  "CREATE VIEW foreign_view AS SELECT id FROM crown_hotkeys",
		"index":                 "CREATE INDEX foreign_index ON crown_hotkeys(revision)",
		"otp binding":           "CREATE TABLE otp_binding(profile_id INTEGER)",
		"chain":                 "UPDATE groups SET front_proxy_id=1",
		"route":                 "UPDATE route_profiles SET endpoint_profile_ids='[1]'",
	} {
		for _, action := range []string{"remove", "undo"} {
			t.Run(name+"/"+action, func(t *testing.T) {
				w := keyOwner(t, filepath.Join(t.TempDir(), "copy"), new(keyFixture), true)
				importText(t, w, libA)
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
