package shortcuts

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPortableText(t *testing.T) {
	for raw, want := range map[string]chord{
		"Ctrl+Alt+W": {ctrl | alt, 'W'}, "meta+shift+ф": {meta | shift, 'Ф'},
		"Alt++": {alt, '+'}, "Ctrl+,": {ctrl, ','}, "Ctrl+Num+1": {ctrl | keypad, '1'},
		"F1": {0, f1}, "Shift+F35": {shift, f1 + 34}, "Alt+PgDown": {alt, 0x01000017},
		"Meta+Space": {meta, ' '}, "Volume Up": {0, 0x01000072},
	} {
		if got, ok := parseChord(raw); !ok || got != want {
			t.Errorf("%q => %v, %v", raw, got, ok)
		}
	}
	for _, raw := range []string{"", "Z", "Shift+1", "Num+3", "Tab", "Shift+Esc", "Ctrl", "Alt+",
		"Ctrl+Ctrl+W", "Alt+Shift", "Ctrl+\\x00", "Ctrl+\x00", "Ctrl+\xff", "Ctrl+K, Ctrl+C",
		"Ctrl+W,", "F0", "F01", "F36", "Win+Q", "Ctrl+++", "Ctrl+Unknown", strings.Repeat("x", 100)} {
		if _, ok := parseChord(raw); ok {
			t.Errorf("accepted %q", raw)
		}
	}
}

type fakeBackend struct {
	attempts []Action
	fail     Action
	events   chan Action
	closed   bool
}

func (f *fakeBackend) open() (backend, error) { return f, nil }
func (f *fakeBackend) register(a Action, _ chord) error {
	f.attempts = append(f.attempts, a)
	if a == f.fail {
		return ErrConflict
	}
	return nil
}
func (f *fakeBackend) close() { f.closed = true }
func (f *fakeBackend) next(ctx context.Context) (Action, bool) {
	select {
	case <-ctx.Done():
		return "", false
	case a, ok := <-f.events:
		return a, ok
	}
}

func TestOnlyQtGlobals(t *testing.T) {
	settings := map[string]string{
		"shortcuts": `{"m1":"Ctrl+A","show-main-window":"Ctrl+B"}`,
		"hk_group":  "Ctrl+G", "hk_route": "Ctrl+R", "hk_spmenu": "Ctrl+M", "hk_toggle": "Ctrl+P", "hk_tun": "Ctrl+T",
		"show-main-window": "Ctrl+W", "toggle-connection": "Ctrl+C", "HK_MW": "F10",
	}
	noOpen := func() (backend, error) { panic("opened backend without a valid preference") }
	for _, raw := range []string{"", "A", "Ctrl+B, Ctrl+C"} {
		settings["hk_mw"] = raw
		s, failures := start(settings, noOpen)
		s.Close()
		if s.Actions() != nil || (raw == "") != (failures == nil) {
			t.Fatal(failures)
		}
	}
	settings["hk_mw"], settings["hk_startstop"] = "Ctrl+W", "Alt+F9"
	original := maps.Clone(settings)
	f := &fakeBackend{events: make(chan Action, 4)}
	s, failures := start(settings, f.open)
	defer s.Close()
	if failures != nil || !slices.Equal(f.attempts, []Action{ShowMainWindow, ToggleConnection}) || !maps.Equal(original, settings) {
		t.Fatal(failures, f.attempts, settings)
	}
	f.events <- "toggle-tun"
	f.events <- "show-main-window"
	f.events <- "toggle-connection"
	close(f.events)
	for _, want := range []Action{ShowMainWindow, ToggleConnection, ""} {
		select {
		case got := <-s.Actions():
			if got != want {
				t.Fatalf("%q, want %q", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("no event")
		}
	}
	s.Close()
	if !f.closed {
		t.Fatal("lost session kept registrations")
	}
}

func TestConflictAndShutdown(t *testing.T) {
	prefs := map[string]string{"hk_mw": "Ctrl+Alt+C", "hk_startstop": "alt+ctrl+c"}
	f := &fakeBackend{}
	s, failures := start(prefs, f.open)
	s.Close()
	if failures[ToggleConnection] != ErrConflict || !slices.Equal(f.attempts, []Action{ShowMainWindow}) {
		t.Fatal(failures)
	}

	prefs["hk_startstop"] = "F8"
	f = &fakeBackend{fail: ShowMainWindow, events: make(chan Action)}
	s, failures = start(prefs, f.open)
	defer s.Close()
	if failures[ShowMainWindow] != ErrConflict || len(failures) != 1 {
		t.Fatal(failures)
	}
	f.events <- ShowMainWindow
	f.events <- ToggleConnection
	if got := <-s.Actions(); got != ToggleConnection {
		t.Fatal(got)
	}
	f.events <- ToggleConnection // coordinator stops reading before shutdown
	s.Close()
	if _, ok := <-s.Actions(); ok || !f.closed {
		t.Fatal("not released")
	}
}

func TestNoBackend(t *testing.T) {
	s, failures := start(map[string]string{"hk_mw": "Shift+A", "hk_startstop": "F8"}, func() (backend, error) { return nil, ErrUnsupported })
	s.Close()
	if failures[ShowMainWindow] != ErrInvalid || failures[ToggleConnection] != ErrUnsupported || s.Actions() != nil {
		t.Fatal(failures)
	}
}
