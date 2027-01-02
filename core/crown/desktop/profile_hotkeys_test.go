package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/desktop/game"
	"ThroneCore/crown/desktop/shortcuts"
)

// No desktop backend is opened. The fake enforces the real session's
// close-before-replace contract, including after partial registration.
type keyFixture struct {
	attempts []map[string]string
	conflict string
	live     *keyLease
}
type keyLease struct {
	owner   *keyFixture
	actions chan shortcuts.Action
	closed  chan struct{}
}

func (s *keyLease) Actions() <-chan shortcuts.Action { return s.actions }
func (s *keyLease) Close() {
	if s.owner.live == s {
		s.owner.live = nil
		close(s.closed)
	}
}
func (f *keyFixture) start(settings map[string]string) (hotkeySession, map[shortcuts.Action]error) {
	if f.live != nil {
		panic("overlapping registrations")
	}
	f.attempts = append(f.attempts, settings)
	f.live = &keyLease{f, make(chan shortcuts.Action, 4), make(chan struct{})}
	failures := map[shortcuts.Action]error{}
	for k, v := range settings {
		if v == "" || v != f.conflict {
			continue
		}
		key := shortcuts.ShowMainWindow
		if k == "hk_startstop" {
			key = shortcuts.ToggleConnection
		}
		failures[key] = shortcuts.ErrConflict
	}
	return f.live, failures
}

func keyOwner(t *testing.T, dir string, f *keyFixture, supported bool) *profileWindow {
	w := repairFixture(t, dir)
	w.source.library.options.allowPlan = nil
	w.source.Shortcuts = map[string]string{"hk_mw": "Ctrl+Z", "hk_group": "F4"}
	w.runner = new(game.Runner) // non-nil client gate only, no game or UI
	w.hotkeys.open(t.Context(), w.source, supported, f.start)
	t.Cleanup(w.hotkeys.close)
	return w
}

func keyCommand(t *testing.T, w *profileWindow, rev string, action shortcuts.Action, s string) {
	t.Helper()
	data, _ := json.Marshal(map[string]string{"revision": rev, "action": string(action), "sequence": s})
	line := fmt.Sprintf(`{"id":2,"action":"pages","value":{"hotkeys":%s}}`, data)
	cmd, err := profileCommand(line, 1, profileProtocol, true)
	if err != nil {
		t.Fatal(err)
	}
	w.clientCommand(t.Context(), cmd)
}

func keyChange(t *testing.T, w *profileWindow, action shortcuts.Action, s string) hotkeyView {
	t.Helper()
	h := &w.hotkeys
	keyCommand(t, w, h.current.view.Revision, action, s)
	if h.done != nil {
		var p pagesView
		h.pages(&p)
		if !p.Hotkeys.Saving || p.Hotkeys.ShowActive || p.Hotkeys.ToggleActive || h.current.session != nil {
			t.Fatal("uncommitted registration")
		}
		select {
		case result := <-h.done:
			h.current, h.done = result, nil
		case <-time.After(5 * time.Second):
			t.Fatal("save timeout")
		}
	}
	return h.current.view
}

func TestHotkeyOwnerConsentRestartAndDisable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	f := new(keyFixture)
	w := keyOwner(t, dir, f, true)
	if len(f.attempts) != 0 || w.hotkeys.current.view.Show != "" {
		t.Fatal("ambient override or default")
	}
	w.state.Visible = false
	keyCommand(t, w, "1", shortcuts.ShowMainWindow, "F10")
	w.state.Visible = true
	if w.hotkeys.done != nil {
		t.Fatal("hidden edit")
	}
	if _, err := w.source.DB.Exec("INSERT INTO settings VALUES('hk_group','F5'),('hk_toggle','F6'),('shortcuts','private')"); err != nil {
		t.Fatal(err)
	}
	v := keyChange(t, w, shortcuts.ShowMainWindow, "Ctrl+Shift+F9")
	if !v.ShowActive || v.ToggleActive || v.Revision != "2" {
		t.Fatal(v)
	}
	keyCommand(t, w, "1", shortcuts.ToggleConnection, "F10")
	if w.hotkeys.done != nil || w.hotkeys.current.view.Error != "changed" {
		t.Fatal("stale edit")
	}
	for _, bad := range []string{"x", "Shift+Z", "Ctrl+K, Ctrl+C"} {
		if v = keyChange(t, w, shortcuts.ToggleConnection, bad); v.Error != "invalid" {
			t.Fatal(v)
		}
	}
	if v = keyChange(t, w, shortcuts.ToggleConnection, "shift+ctrl+f9"); v.Error != "conflict" || len(f.attempts) != 1 {
		t.Fatal(v)
	}
	v = keyChange(t, w, shortcuts.ToggleConnection, "F10")
	if !v.ShowActive || !v.ToggleActive || v.Error != "" || v.Revision != "3" {
		t.Fatal(v)
	}
	w.hotkeys.close()
	if f.live != nil {
		t.Fatal("session leak")
	}
	w.source.DB.Close()
	next := keyOwner(t, dir, f, true)
	if next.hotkeys.current.view != v || len(f.attempts) != 3 || len(f.attempts[2]) != 2 {
		t.Fatal("wrong restart state")
	}
	v = keyChange(t, next, shortcuts.ShowMainWindow, "")
	if v.Show != "" || v.ShowActive || !v.ToggleActive || len(f.attempts[3]) != 1 {
		t.Fatal(v)
	}
	v = keyChange(t, next, shortcuts.ToggleConnection, "")
	if v.Toggle != "" || f.live != nil {
		t.Fatal(v)
	}
	var count int
	if next.source.DB.QueryRow("SELECT count(*) FROM settings WHERE (key,value) IN (('hk_group','F5'),('hk_toggle','F6'),('shortcuts','private'))").Scan(&count) != nil || count != 3 {
		t.Fatal("retired settings mutated")
	}
	next.source.DB.Close()
	last := keyOwner(t, dir, f, true)
	if last.hotkeys.current.view != v || f.live != nil {
		t.Fatal("disabled actions reappeared")
	}
}

func TestHotkeyConflictWriteFailureAndStaleStorage(t *testing.T) {
	f := &keyFixture{conflict: "F12"}
	w := keyOwner(t, filepath.Join(t.TempDir(), "copy"), f, true)
	keyChange(t, w, shortcuts.ShowMainWindow, "F8")
	v := keyChange(t, w, shortcuts.ToggleConnection, "F12")
	if v.Error != "conflict" || v.Toggle != "" || !v.ShowActive || f.live == nil || v.Revision != "2" {
		t.Fatal(v)
	}
	if _, err := w.source.DB.Exec("CREATE TRIGGER reject_update BEFORE UPDATE ON crown_hotkeys BEGIN SELECT RAISE(ABORT,'do not leak'); END"); err != nil {
		t.Fatal(err)
	}
	v = keyChange(t, w, shortcuts.ShowMainWindow, "F11")
	if v.Error != "save" || v.Show != "F8" || !v.ShowActive || v.Revision != "2" || f.attempts[len(f.attempts)-1]["hk_mw"] != "F8" {
		t.Fatal(v)
	}
	if v = keyChange(t, w, shortcuts.ShowMainWindow, ""); v.Error != "disable" || v.Show != "F8" || v.ShowActive || f.live != nil {
		t.Fatal("failed disable must release the key for this session", v)
	}
	if _, err := w.source.DB.Exec("DROP TRIGGER reject_update; UPDATE crown_hotkeys SET revision=revision+1, show_key=''"); err != nil {
		t.Fatal(err)
	}
	v = keyChange(t, w, shortcuts.ToggleConnection, "F9")
	if v.Error != "read" || f.live != nil || v.ShowActive || v.ToggleActive {
		t.Fatal("stale update rearmed keys", v)
	}
}

func TestHotkeyPartialRestartAndBusyEdit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "copy")
	f := new(keyFixture)
	w := keyOwner(t, dir, f, true)
	keyChange(t, w, shortcuts.ShowMainWindow, "F8")
	keyChange(t, w, shortcuts.ToggleConnection, "F9")
	w.hotkeys.close()
	w.source.DB.Close()

	f.conflict = "F9"
	next := keyOwner(t, dir, f, true)
	var pages pagesView
	next.hotkeys.pages(&pages)
	v := pages.Hotkeys
	if v == nil || !v.ShowActive || v.ToggleActive || v.Toggle != "F9" || v.Error != "conflict" {
		t.Fatal("partial restart", v)
	}
	f.conflict = ""
	keyCommand(t, next, v.Revision, shortcuts.ShowMainWindow, "F10")
	done := next.hotkeys.done
	keyCommand(t, next, v.Revision, shortcuts.ToggleConnection, "F11")
	if done == nil || next.hotkeys.done != done {
		t.Fatal("overlapping edit")
	}
	next.hotkeys.current, next.hotkeys.done = <-done, nil
	saved := next.hotkeys.current.view
	if !saved.ShowActive || saved.Show != "F10" || saved.ToggleActive || saved.Toggle != "F9" || len(f.attempts) != 4 || len(f.attempts[3]) != 1 {
		t.Fatal("failed shortcut rearmed by other edit", saved)
	}
	if saved = keyChange(t, next, shortcuts.ToggleConnection, "F9"); !saved.ToggleActive || !saved.ShowActive || saved.Error != "" {
		t.Fatal("explicit retry", saved)
	}
}

func TestHotkeyUnsupportedAndTestOverride(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "copy")
	f := new(keyFixture)
	w := keyOwner(t, dir, f, true)
	keyChange(t, w, shortcuts.ShowMainWindow, "Ctrl+A")
	w.hotkeys.close()
	w.source.DB.Close()
	vm := repairFixture(t, dir)
	vm.source.Shortcuts = map[string]string{"hk_startstop": "F9"}
	vm.hotkeys.open(t.Context(), vm.source, true, f.start)
	if vm.hotkeys.current.view.Revision != "" || f.attempts[1]["hk_startstop"] != "F9" {
		t.Fatal("test override")
	}
	vm.hotkeys.close()
	vm.source.DB.Close()
	other := keyOwner(t, dir, f, false)
	if v := keyChange(t, other, shortcuts.ToggleConnection, "F10"); v.Error != "unavailable" || v.Show != "Ctrl+A" || v.ShowActive {
		t.Fatal(v)
	}
	if v := keyChange(t, other, shortcuts.ShowMainWindow, ""); v.Error != "" || v.Show != "" || len(f.attempts) != 2 {
		t.Fatal(v)
	}
}

func TestHotkeyOwnerEventsAndSessionLoss(t *testing.T) {
	f := new(keyFixture)
	w := keyOwner(t, filepath.Join(t.TempDir(), "copy"), f, true)
	keyChange(t, w, shortcuts.ShowMainWindow, "Ctrl+A")
	keyChange(t, w, shortcuts.ToggleConnection, "Ctrl+B")
	// Nil renderer. Toggle can only cancel this synthetic operation.
	w.runner = nil
	w.state.Visible = false
	op, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.cancel = cancel
	f.live.actions <- shortcuts.ToggleConnection
	f.live.actions <- shortcuts.ShowMainWindow
	limit, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	if !w.serve(limit, nil, nil, nil, 3) || op.Err() == nil || !w.state.Visible || w.state.Phase != "stopping" {
		t.Fatal("actions bypassed normal handlers")
	}
	closed := f.live.closed
	close(f.live.actions)
	activate := make(chan activation)
	go func() {
		select {
		case <-limit.Done():
			return
		case <-closed:
		}
		select {
		case <-limit.Done():
		case activate <- activation{action: "SHOW", ack: make(chan struct{})}:
		}
	}()
	w.state.Visible = false
	if !w.serve(limit, nil, activate, nil, 3) || f.live != nil {
		t.Fatal("closed session was not detached")
	}
	w.runner = new(game.Runner)
	v := w.hotkeys.current.view
	if v.ShowActive || v.ToggleActive || v.Error != "unavailable" || len(f.attempts) != 2 {
		t.Fatal(v)
	}
	if v = keyChange(t, w, shortcuts.ShowMainWindow, "Ctrl+A"); !v.ShowActive || v.ToggleActive {
		t.Fatal("retry rearmed other action", v)
	}
}

func TestHotkeyWireWhitelist(t *testing.T) {
	for _, raw := range []string{
		`{"revision":"1","action":"show-main-window"}`, `{"revision":"1","action":"show-main-window","sequence":null}`,
		`{"revision":"1","action":"toggle-tun","sequence":"F9"}`, `{"revision":"1","action":"show-main-window","sequence":"F9","extra":false}`,
		`{"revision":"1","action":"show-main-window","sequence":"F9","sequence":"F8"}`,
		`{"revision":"01","action":"toggle-connection","sequence":"F9"}`, `{"revision":"1","action":"show-main-window","sequence":"` + strings.Repeat("X", 97) + `"}`,
	} {
		line := `{"id":2,"action":"pages","value":{"hotkeys":` + raw + `}}`
		if _, err := profileCommand(line, 1, profileProtocol, true); err == nil {
			t.Fatal("accepted invalid edit", raw)
		}
	}
	line := `{"id":2,"action":"pages","value":{"hotkeys":{"revision":"1","action":"show-main-window","sequence":"F9"}}}`
	if _, err := profileCommand(line, 1, protocolVersion, false); err == nil {
		t.Fatal("v2 accepted edit")
	}
}
