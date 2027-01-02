package desktop

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"ThroneCore/crown/desktop/shortcuts"
)

// All registrations are fake. SQLite rejects writes after both original
// assignments have been saved so a restart can distinguish disk from memory.
func TestHotkeySessionDisable(t *testing.T) {
	for _, tc := range []struct {
		key, other shortcuts.Action
		pref       string
	}{
		{shortcuts.ShowMainWindow, shortcuts.ToggleConnection, "hk_mw"},
		{shortcuts.ToggleConnection, shortcuts.ShowMainWindow, "hk_startstop"},
	} {
		t.Run(string(tc.key), func(t *testing.T) {
			for _, scenario := range []string{"edit", "disable-other", "stale", "hidden", "replace", "conflict", "duplicate", "invalid", "lost", "both", "enable", "restart", "writer"} {
				t.Run(scenario, func(t *testing.T) {
					dir := filepath.Join(t.TempDir(), "copy")
					f := new(keyFixture)
					w := keyOwner(t, dir, f, true)
					h := &w.hotkeys
					hide := func() {
						// keyOwner uses an empty runner only as the command gate.
						// The fixture has no game input loop to pause.
						runner := w.runner
						w.runner = nil
						w.handle(t.Context(), command{Action: "hide"})
						w.runner = runner
					}
					change := func(a shortcuts.Action, s string) hotkeyView { return keyChange(t, w, a, s) }
					exec := func(sql string) {
						t.Helper()
						if _, err := w.source.DB.Exec(sql); err != nil {
							t.Fatal(err)
						}
					}
					view := func() hotkeyView {
						var p pagesView
						h.pages(&p)
						return *p.Hotkeys
					}
					keys := func(v hotkeyView) (string, bool, string, bool) {
						if tc.key == shortcuts.ShowMainWindow {
							return v.Show, v.ShowActive, v.Toggle, v.ToggleActive
						}
						return v.Toggle, v.ToggleActive, v.Show, v.ShowActive
					}
					check := func(rev, first string, active bool, second string, otherActive bool, warning string) {
						t.Helper()
						v := view()
						a, on, b, otherOn := keys(v)
						if v.Saving || v.Revision != rev || a != first || on != active || b != second || otherOn != otherActive {
							t.Fatalf("unexpected owner state %+v", v)
						}
						var revision, show, toggle string
						if err := w.source.DB.QueryRow("SELECT revision,show_key,toggle_key FROM crown_hotkeys WHERE id=1").Scan(&revision, &show, &toggle); err != nil || revision != rev || show != v.Show || toggle != v.Toggle {
							t.Fatal("unexpected saved bindings or revision", err)
						}
						pending, otherPending := v.ShowDisablePending, v.ToggleDisablePending
						if tc.key == shortcuts.ToggleConnection {
							pending, otherPending = otherPending, pending
						}
						if pending != (first == "F8" && !active) || otherPending != (scenario == "both" && second == "F9" && !otherActive) {
							t.Fatalf("wrong pending markers %+v", v)
						}
						if v.Error != warning {
							t.Fatalf("expected warning %q, got %q with keys %q active=%t and %q active=%t", warning, v.Error, a, on, b, otherOn)
						}
					}
					restart := func() {
						h.close()
						if err := w.source.DB.Close(); err != nil {
							t.Fatal(err)
						}
						w = keyOwner(t, dir, f, true)
						h = &w.hotkeys
					}
					change(tc.key, "F8")
					change(tc.other, "F9")
					check("3", "F8", true, "F9", true, "")
					exec("CREATE TEMP TRIGGER reject_disable BEFORE UPDATE ON crown_hotkeys BEGIN SELECT RAISE(ABORT,'fixture'); END")
					closed := f.live.closed
					attempts := len(f.attempts)
					change(tc.key, "")
					select {
					case <-closed:
					default:
						t.Fatal("original lease not closed")
					}
					check("3", "F8", false, "F9", true, "disable")
					// Only an explicit retry of this action may ask for F8 again.
					checkAttempts := func() {
						t.Helper()
						for _, attempt := range f.attempts[attempts:] {
							if _, ok := attempt[tc.pref]; ok {
								t.Fatal("requested opted-out key", attempt)
							}
						}
					}
					checkAttempts()
					const recoverWrites = "DROP TRIGGER reject_disable"
					switch scenario {
					case "restart":
						restart()
						check("3", "F8", true, "F9", true, "")
						return
					case "both":
						change(tc.other, "")
						check("3", "F8", false, "F9", false, "disable")
						if f.live != nil {
							t.Fatal("kept a lease with both keys disabled")
						}
						exec(recoverWrites)
						change(tc.key, "")
						check("4", "", false, "F9", false, "disable")
						change(tc.other, "")
						check("5", "", false, "", false, "")
						checkAttempts()
						return
					case "enable":
						change(tc.key, "F8") // SQLite still refuses the replacement.
						check("3", "F8", false, "F9", true, "save")
						exec(recoverWrites)
						change(tc.key, "F8")
						check("4", "F8", true, "F9", true, "")
						return
					case "writer":
						exec(recoverWrites)
						exec("UPDATE crown_hotkeys SET revision=revision+1,show_key='',toggle_key=''")
						change(tc.other, "F10")
						checkAttempts()
						if v := view(); v.Error != "read" || v.ShowActive || v.ToggleActive || f.live != nil || v.ShowDisablePending != (tc.key == shortcuts.ShowMainWindow) || v.ToggleDisablePending != (tc.key == shortcuts.ToggleConnection) {
							t.Fatal("stale storage adopted", v)
						}
						return
					case "edit", "disable-other":
						exec(recoverWrites)
						next := "F10"
						if scenario == "disable-other" {
							next = ""
						}
						keyCommand(t, w, "3", tc.other, next)
						done := h.done
						if done == nil || !view().Saving || h.current.session != nil {
							t.Fatal("expected pending replacement")
						}
						keyCommand(t, w, "3", tc.key, "F8") // must not overlap the pending edit
						hide()
						if h.done != done || w.state.Visible {
							t.Fatal("pending worker changed")
						}
						h.current, h.done = <-done, nil
						w.handle(t.Context(), command{Action: "show"})
						checkAttempts()
						check("4", "F8", false, next, next != "", "disable")
						keyCommand(t, w, "3", tc.key, "F8") // old revision cannot re-enable
						if h.done != nil {
							t.Fatal("stale edit accepted")
						}
						check("4", "F8", false, next, next != "", "changed")
						change(tc.key, "")
						check("5", "", false, next, next != "", "")
						checkAttempts()
						restart()
						check("5", "", false, next, next != "", "")
						return
					case "replace":
						if v := change(tc.other, "F10"); v.Error != "save" {
							t.Fatal("replacement did not fail", v)
						}
					case "conflict":
						f.conflict = "F10"
						if v := change(tc.other, "F10"); v.Error != "conflict" {
							t.Fatal("registration conflict ignored", v)
						}
					case "duplicate":
						if v := change(tc.other, "f8"); v.Error != "conflict" {
							t.Fatal("duplicate key accepted", v)
						}
					case "invalid":
						change(tc.other, "x")
					case "stale":
						keyCommand(t, w, "2", tc.other, "F10")
						if h.done != nil || h.current.view.Error != "changed" {
							t.Fatal("stale revision accepted")
						}
					case "hidden":
						hide()
						keyCommand(t, w, "3", tc.key, "F8")
						w.handle(t.Context(), command{Action: "show"})
						if h.done != nil || !w.state.Visible {
							t.Fatal("hidden edit accepted")
						}
					case "lost":
						h.lost()
					}
					checkAttempts()
					issue := map[string]string{"replace": "save", "conflict": "conflict", "duplicate": "conflict", "invalid": "invalid", "lost": "unavailable", "stale": "changed", "hidden": "disable"}[scenario]
					check("3", "F8", false, "F9", scenario != "lost", issue)
					change(tc.key, "") // second write failure
					check("3", "F8", false, "F9", scenario != "lost", "disable")
					exec(recoverWrites)
					change(tc.key, "")
					check("4", "", false, "F9", scenario != "lost", "")
					checkAttempts()
				})
			}
		})
	}
}

// Pause the fake registrar until after Hide and a possible external edit.
func TestHotkeyLateCompletion(t *testing.T) {
	for _, key := range []shortcuts.Action{shortcuts.ShowMainWindow, shortcuts.ToggleConnection} {
		for _, stale := range []bool{false, true} {
			name := "unchanged"
			if stale {
				name = "external-write"
			}
			t.Run(string(key)+"/"+name, func(t *testing.T) {
				other := shortcuts.ToggleConnection
				if key == other {
					other = shortcuts.ShowMainWindow
				}
				f := new(keyFixture)
				w := keyOwner(t, filepath.Join(t.TempDir(), "copy"), f, true)
				h := &w.hotkeys
				keyChange(t, w, key, "F8")
				keyChange(t, w, other, "F9")
				if _, err := w.source.DB.Exec("CREATE TEMP TRIGGER reject_disable BEFORE UPDATE ON crown_hotkeys BEGIN SELECT RAISE(ABORT,'fixture'); END"); err != nil {
					t.Fatal(err)
				}
				if keyChange(t, w, key, "").Error != "disable" {
					t.Fatal("failed to reproduce")
				}
				if _, err := w.source.DB.Exec("DROP TRIGGER reject_disable"); err != nil {
					t.Fatal(err)
				}
				waiting := make(chan map[string]string, 1)
				release := make(chan struct{})
				defer func() {
					if release != nil {
						close(release)
					}
				}()
				h.start = func(m map[string]string) (hotkeySession, map[shortcuts.Action]error) {
					waiting <- m
					<-release
					return f.start(m)
				}
				keyCommand(t, w, "3", other, "F10")
				worker := h.done
				if worker == nil {
					t.Fatal("missing replacement")
				}
				select {
				case settings := <-waiting:
					if len(settings) != 1 || settings["hk_mw"] != "F10" && settings["hk_startstop"] != "F10" {
						t.Fatal("unexpected registration request", settings)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("worker not waiting")
				}
				wire := func() hotkeyView {
					t.Helper()
					var p pagesView
					h.pages(&p)
					data, err := json.Marshal(p.Hotkeys)
					if err != nil {
						t.Fatal(err)
					}
					var fields map[string]any
					if json.Unmarshal(data, &fields) != nil || len(fields) != 9 ||
						(fields["show_disable_pending"] == true) != (key == shortcuts.ShowMainWindow) ||
						(fields["toggle_disable_pending"] == true) != (key == shortcuts.ToggleConnection) {
						t.Fatal("unexpected wire shape")
					}
					var v hotkeyView
					if err := json.Unmarshal(data, &v); err != nil {
						t.Fatal(err)
					}
					return v
				}
				if v := wire(); v.Error != "disable" || !v.Saving || v.ShowActive || v.ToggleActive || h.current.session != nil {
					t.Fatal("pending projection", v)
				}
				keyCommand(t, w, "3", key, "F8")
				if h.done != worker {
					t.Fatal("worker replaced")
				}
				w.runner = nil
				w.handle(t.Context(), command{Action: "hide"})
				if stale {
					if _, err := w.source.DB.Exec("UPDATE crown_hotkeys SET revision=revision+1,show_key='',toggle_key=''"); err != nil {
						t.Fatal(err)
					}
				}
				close(release)
				select {
				case h.current = <-worker:
					h.done = nil
				case <-time.After(5 * time.Second):
					t.Fatal("worker did not return")
				}
				release = nil
				w.handle(t.Context(), command{Action: "show"})
				v := wire()
				if v.Saving || !w.state.Visible {
					t.Fatal(v)
				}
				var revision, show, toggle string
				if err := w.source.DB.QueryRow("SELECT revision,show_key,toggle_key FROM crown_hotkeys WHERE id=1").Scan(&revision, &show, &toggle); err != nil || revision != "4" {
					t.Fatal(revision, err)
				}
				if stale {
					if v.Error != "read" || v.ShowActive || v.ToggleActive || f.live != nil || show != "" || toggle != "" {
						t.Fatal("stale worker adopted or rewrote external row", v)
					}
				} else {
					if v.Error != "disable" || v.Revision != "4" || v.Show != show || v.Toggle != toggle || f.live == nil || v.ShowActive != (other == shortcuts.ShowMainWindow) || v.ToggleActive != (other == shortcuts.ToggleConnection) {
						t.Fatal("warning lost or rearmed", v)
					}
				}
			})
		}
	}
}

func TestHotkeyDisableWithRegistrationConflict(t *testing.T) {
	f := new(keyFixture)
	w := keyOwner(t, filepath.Join(t.TempDir(), "copy"), f, true)
	keyChange(t, w, shortcuts.ShowMainWindow, "F8")
	keyChange(t, w, shortcuts.ToggleConnection, "F9")
	f.conflict = "F9"
	if _, err := w.source.DB.Exec("CREATE TEMP TRIGGER reject_disable BEFORE UPDATE ON crown_hotkeys BEGIN SELECT RAISE(ABORT,'fixture'); END"); err != nil {
		t.Fatal(err)
	}
	keyChange(t, w, shortcuts.ShowMainWindow, "")
	var p pagesView
	w.hotkeys.pages(&p)
	v := p.Hotkeys
	if v.Error != "conflict" || !v.ShowDisablePending || v.ToggleDisablePending || v.ShowActive || v.ToggleActive || v.Revision != "3" {
		t.Fatal("failed Disable hid partial registration failure", v)
	}
	if _, err := w.source.DB.Exec("DROP TRIGGER reject_disable"); err != nil {
		t.Fatal(err)
	}
	keyChange(t, w, shortcuts.ToggleConnection, "F10")
	w.hotkeys.pages(&p)
	if !p.Hotkeys.ShowDisablePending || !p.Hotkeys.ToggleActive || p.Hotkeys.Error != "disable" {
		t.Fatal(p.Hotkeys)
	}
	keyChange(t, w, shortcuts.ShowMainWindow, "")
	w.hotkeys.pages(&p)
	data, err := json.Marshal(p.Hotkeys)
	var fields map[string]any
	if err != nil || json.Unmarshal(data, &fields) != nil || len(fields) != 8 || p.Hotkeys.Error != "" || p.Hotkeys.Show != "" || !p.Hotkeys.ToggleActive {
		t.Fatal("failed retry or non-legacy shape", p.Hotkeys)
	}
}
