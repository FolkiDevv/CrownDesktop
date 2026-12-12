package auto

import (
	"context"
	"testing"

	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/overlay"
	"ThroneCore/crown/regime"

	"github.com/sagernet/sing-box/experimental/clashmode"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/protocol/group"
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
	if core.Selectors() != nil {
		t.Fatal("selectors without an outbound manager")
	}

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

func TestManagedStatus(t *testing.T) {
	statuses := []group.AutoSelectorStatus{
		{Tag: "other", Phase: "ready", RoundsCompleted: 1},
		{Tag: "auto-wl", Phase: "ready", RoundsCompleted: 1},
		{
			Tag: "auto", Phase: "probing", Suspended: true, RoundsCompleted: 3, MembersProbed: 4, MembersAlive: 2,
			Pinned: "b", Selected: "b",
			Members: []group.AutoSelectorMemberStatus{{Tag: "a", Priority: 0}, {Tag: "b", Priority: 1}},
		},
	}
	_, status := managedStatus(statuses, "auto", "auto-wl")
	want := regime.SelectorStatus{
		Phase: regime.SelectorRunning, Suspended: true, CorePhase: "probing", RoundsCompleted: 3, MembersProbed: 4,
		MembersAlive: 2, Pinned: "b", SelectedPriority: 1, SelectorTag: "auto",
	}
	if status != want {
		t.Fatalf("status %+v, want %+v", status, want)
	}
	if _, status := managedStatus(statuses, "", "auto-wl"); status.SelectorTag != "auto-wl" || status.SelectedPriority != -1 {
		t.Fatalf("«Авто · белые списки»: %+v", status)
	}
	if _, status := managedStatus(statuses[:1], "auto", "auto-wl"); status.Phase != regime.SelectorIdle || regime.HintSignal(status) != "" {
		t.Fatalf("no managed selector: %+v", status)
	}
}

// The state names the running core's copy of «Авто» for the whitelist rules, whose server the client shows while they
// run; nothing once the core stopped.
func TestStateNamesTheCopyOfAutoOfTheRunningCore(t *testing.T) {
	w := New(Options{Network: &fakeNetwork{}, Logf: t.Logf})
	w.Attach(Running{Core: newCore(overlay.ModeDefault), AutoTag: "proxy", WhitelistSelector: "proxy-whitelist"})
	if got := w.State().WhitelistSelector; got != "proxy-whitelist" {
		t.Fatalf("state's copy of «Авто» %q", got)
	}
	w.Detach()
	if got := w.State().WhitelistSelector; got != "" {
		t.Fatalf("state's copy of «Авто» after the stop %q", got)
	}
}
