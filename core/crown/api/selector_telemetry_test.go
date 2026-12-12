package api

import (
	"testing"

	"ThroneCore/crown/auto"

	"github.com/sagernet/sing-box/protocol/group"
)

// selectorsCore is a running core that has only auto-selectors.
type selectorsCore struct {
	auto.Core
	statuses []group.AutoSelectorStatus
}

func (c selectorsCore) Selectors() []group.AutoSelectorStatus { return c.statuses }

// The connection events follow the selector that carries the traffic: «Авто», or its copy while the whitelist rules
// run.
func TestTelemetryReadsTheCopyOfAutoWhileTheWhitelistRulesRun(t *testing.T) {
	core := selectorsCore{statuses: []group.AutoSelectorStatus{
		{Tag: "proxy", Selected: "ordinary"}, {Tag: "proxy-whitelist", Selected: "wl"},
	}}
	rules := false
	read := autoSelector(core, "proxy", "proxy-whitelist", func() bool { return rules })
	if status, ok := read(); !ok || status.Selected != "ordinary" {
		t.Fatalf("the routing profile's rules: %+v %v", status, ok)
	}
	rules = true
	if status, ok := read(); !ok || status.Selected != "wl" {
		t.Fatalf("the whitelist rules: %+v %v", status, ok)
	}
	// A core without the copy: «Авто» whatever the rules.
	if status, ok := autoSelector(core, "proxy", "", func() bool { return true })(); !ok || status.Selected != "ordinary" {
		t.Fatalf("no copy: %+v %v", status, ok)
	}
}
