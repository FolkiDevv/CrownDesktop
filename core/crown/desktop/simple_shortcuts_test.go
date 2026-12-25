package desktop

import (
	"context"
	"testing"
	"time"

	"ThroneCore/crown/desktop/shortcuts"
)

func TestShortcutUsesCoordinatorState(t *testing.T) {
	s := testSimple(t)
	s.shortcut(shortcuts.ToggleConnection)
	if s.state.Phase != "empty" {
		t.Fatal("connected without a saved server")
	}
	s.preview(standURL)
	s.shortcut(shortcuts.ToggleConnection)
	if s.pending != standURL || !s.busy() || s.finished != nil {
		t.Fatal("shortcut affected confirmation")
	}
	s.handle(command{Action: "confirm"})
	s.shortcut(shortcuts.ToggleConnection)
	if s.state.Phase != "importing" {
		t.Fatal("shortcut interrupted import")
	}
	complete(t, s)
	s.tunnel = func(ctx context.Context, _, _ string, _ []byte, updates chan<- sample) error {
		updates <- sample{5, 17, 29}
		<-ctx.Done()
		return ctx.Err()
	}
	s.handle(command{Action: "hide"})
	s.shortcut(shortcuts.ToggleConnection)
	select {
	case sample := <-s.updates:
		s.progress(sample)
	case <-time.After(2 * time.Second):
		t.Fatal("shortcut did not start connection")
	}
	if s.state.Visible || s.state.Phase != "connected" || s.state.Tx != 29 {
		t.Fatal("wrong background state")
	}
	s.shortcut(shortcuts.ShowMainWindow)
	s.shortcut("toggle-tun")
	if !s.state.Visible || s.state.Phase != "connected" {
		t.Fatal("show or retired binding changed the connection")
	}
	s.shortcutsUnavailable()
	if s.state.Error == "" || s.state.Phase != "connected" {
		t.Fatal("shortcut loss changed connection")
	}
	s.shortcut(shortcuts.ToggleConnection)
	s.shortcut(shortcuts.ToggleConnection)
	if s.state.Phase != "stopping" {
		t.Fatal("repeated shortcut restarted while stopping")
	}
	complete(t, s)
	if s.state.Phase != "ready" {
		t.Fatal("shortcut did not stop")
	}
}

func TestShortcutRegistrationFailureDoesNotHideNetworkError(t *testing.T) {
	s := testSimple(t)
	s.fail("network")
	s.state.Visible = false
	s.shortcutsUnavailable()
	if s.state.Error != "network" || !s.state.Visible {
		t.Fatal("lost original error")
	}
}
