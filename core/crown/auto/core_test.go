package auto

import (
	"context"
	"testing"

	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/overlay"
	"ThroneCore/crown/regime"
	"ThroneCore/crown/selector/crownauto"

	"github.com/sagernet/sing-box/experimental/clashmode"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing/service"
)

func TestBoxCoreSwitchesTheModeManager(t *testing.T) {
	ctx := context.Background()
	manager := clashmode.NewManager(ctx, log.NewNOPFactory().Logger(), overlay.ModeDefault, []string{overlay.ModeDefault, overlay.ModeWhitelist})
	ctx = service.ContextWithPtr(ctx, manager)
	core := BoxCore(ctx)
	if got := core.Modes(); len(got) != 2 || core.Mode() != overlay.ModeDefault {
		t.Fatalf("modes %q, mode %q", got, core.Mode())
	}
	// overlay.SetMode itself, with a real switch, is tested on a running box in overlay.
	if changed, err := core.SetMode(overlay.ModeDefault); err != nil || changed {
		t.Fatalf("SetMode to the mode in force: changed %v, err %v", changed, err)
	}
	if _, err := core.SetMode("global"); err == nil {
		t.Fatal("SetMode to a mode the core lacks")
	}
	// Without a box behind the context: nothing to hear, nothing to put first, and no failure.
	core.Listen(func(crownauto.Event) { t.Fatal("an event without a box") })()
	core.PreferWhitelists("auto", true)

	empty := BoxCore(context.Background())
	if empty.Modes() != nil || empty.Mode() != "" {
		t.Fatal("modes without a mode manager")
	}
}

// A core whose config does not carry the overlay routes by its profile: sync leaves it and says the whitelist rules
// do not run.
func TestSyncLeavesACoreWithoutTheOverlay(t *testing.T) {
	w := New(Options{Network: &fakeNetwork{}, Logf: t.Logf})
	w.SetTrafficMode(&auto, 1, false)
	if w.WantedMode() != overlay.ModeDefault {
		t.Fatal("whitelist rules without a session")
	}
	// A session in network A that found whitelists there, without its goroutines.
	w.session = &session{network: netA}
	w.record = &regime.Record[netwatch.Handle]{Regime: ptr(regime.Whitelist), Network: netA}
	if w.WantedMode() != overlay.ModeWhitelist {
		t.Fatal("whitelists found here do not ask for the whitelist rules")
	}
	core := &fakeCore{modes: []string{overlay.ModeDefault}, mode: overlay.ModeDefault}
	w.Attach(Running{Core: core})
	if len(core.switched()) != 0 || w.State().WhitelistRules {
		t.Fatalf("switches %q, whitelist rules %v", core.switched(), w.State().WhitelistRules)
	}
}

// The state of a managed selector the hints read comes from its events: «Авто» first, then «Авто · белые списки»;
// events of other selectors and of a core that stopped are not heard.
func TestManagedStatusFromEvents(t *testing.T) {
	w := New(Options{Network: &fakeNetwork{}, Logf: t.Logf})
	core := newCore(overlay.ModeDefault)
	w.Attach(Running{Core: core, AutoTag: "auto", AutoWhitelistTag: "auto-wl"})
	status := func() regime.SelectorStatus {
		w.access.Lock()
		defer w.access.Unlock()
		if w.core == nil {
			return regime.SelectorStatus{Phase: regime.SelectorIdle, SelectedPriority: -1}
		}
		return w.managedStatusLocked(w.core)
	}
	if got := status(); got.Phase != regime.SelectorIdle || regime.HintSignal(got) != "" {
		t.Fatalf("nothing heard: %+v", got)
	}
	core.emit(crownauto.Event{Policy: "other", Kind: crownauto.EventNoAnswer},
		crownauto.Event{Policy: "auto-wl", Kind: crownauto.EventSelected, Server: "x", Tier: 0})
	if got := status(); got.SelectorTag != "auto-wl" || got.SelectedPriority != 0 || regime.HintSignal(got) != regime.HintOrdinaryTier {
		t.Fatalf("«Авто · белые списки»: %+v", got)
	}
	steps := []struct {
		event  crownauto.Event
		signal regime.HintReason
		tier   int
	}{
		{onTier(1), regime.HintWhitelistTier, 1},
		{crownauto.Event{Policy: "auto", Kind: crownauto.EventNoAnswer}, regime.HintNoneAlive, 1},
		{crownauto.Event{Policy: "auto", Kind: crownauto.EventAnswersAgain}, regime.HintWhitelistTier, 1},
		// A check of a server the selection is not on says nothing of the tier.
		{crownauto.Event{Policy: "auto", Kind: crownauto.EventChecked, Server: "o", Tier: 0, OK: true}, regime.HintWhitelistTier, 1},
		// The ordinary servers answer again while the servers for whitelists go first: the way back.
		{crownauto.Event{Policy: "auto", Kind: crownauto.EventTierAnswers, Tier: 0}, regime.HintOrdinaryTier, 0},
		{onTier(1), regime.HintWhitelistTier, 1},
		{crownauto.Event{Policy: "auto", Kind: crownauto.EventChecked, Server: "o", Tier: 0, OK: true, Selected: true}, regime.HintOrdinaryTier, 0},
		{crownauto.Event{Policy: "auto", Kind: crownauto.EventSelected, Server: "o", Tier: 0, Pinned: true}, "", 0},
	}
	for i, step := range steps {
		core.emit(step.event)
		got := status()
		if got.SelectorTag != "auto" || regime.HintSignal(got) != step.signal || got.SelectedPriority != step.tier {
			t.Fatalf("step %d (%s): %+v, signal %q", i, step.event.Kind, got, regime.HintSignal(got))
		}
	}
	w.Detach()
	if core.listening() != 0 {
		t.Fatal("still listening after the stop")
	}
}

// The whitelist rules go through «Авто» itself: while they run its servers for whitelists go first, and back last
// when the rules of the routing profile return.
func TestSyncPutsTheServersForWhitelistsFirst(t *testing.T) {
	w := New(Options{Network: &fakeNetwork{}, Logf: t.Logf})
	w.SetTrafficMode(&auto, 1, false)
	w.session = &session{network: netA}
	w.record = &regime.Record[netwatch.Handle]{Regime: ptr(regime.Whitelist), Network: netA}
	core := newCore(overlay.ModeDefault)
	w.Attach(Running{Core: core, AutoTag: "proxy"})
	if !core.prefers("proxy") || core.Mode() != overlay.ModeWhitelist {
		t.Fatalf("whitelist rules: prefers %v, mode %q", core.prefers("proxy"), core.Mode())
	}
	w.record = &regime.Record[netwatch.Handle]{Regime: ptr(regime.Normal), Network: netA}
	w.sync("test")
	if core.prefers("proxy") || core.Mode() != overlay.ModeDefault {
		t.Fatalf("rules of the profile: prefers %v, mode %q", core.prefers("proxy"), core.Mode())
	}
	w.Detach()
}
