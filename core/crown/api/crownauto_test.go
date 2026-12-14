package api

import (
	"reflect"
	"testing"
	"time"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/overlay"
	"ThroneCore/crown/selector/crownauto"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
)

// typesOf are the outbound types of options by tag.
func typesOf(options *option.Options) map[string]string {
	types := map[string]string{}
	for _, outbound := range options.Outbounds {
		types[outbound.Tag] = outbound.Type
	}
	return types
}

// withCountry adds a country selector to the synthetic config, as the desktop builds it: the client's own, not tuned.
func withCountry(options *option.Options) {
	options.Outbounds = append(options.Outbounds, option.Outbound{
		Type: C.TypeAutoSelector, Tag: "DE",
		Options: &option.AutoSelectorOutboundOptions{
			Outbounds: []string{"pool-0", "pool-1"}, URL: "http://127.0.0.1:9/",
			Warm: []option.AutoSelectorWarmEntry{{Tag: "pool-1", RTT: 99, Age: 1}},
		},
	})
}

// Without the flag every auto-selector stays on auto-selector, the countries untuned.
func TestAdjustWithoutTheFlagKeepsAutoSelector(t *testing.T) {
	setProviders(t, overlay.ModeDefault, checkconfig.Bundled())
	forget(t)
	request := overlayRequest()
	request.CountrySelectorTags = []string{"DE"}
	prepare(t, request)
	start := TakeStart()
	options := parse(t)
	withCountry(options)
	start.Adjust(options)
	if start.err != nil {
		t.Fatal(start.err)
	}
	for tag, kind := range typesOf(options) {
		if kind == crownauto.Type {
			t.Fatalf("%s runs on %s without the flag", tag, kind)
		}
	}
	if country := selector(t, options, "DE"); country.Timeout != 0 || len(country.Warm) != 1 {
		t.Fatalf("the country was tuned without the flag: %+v", country)
	}
}

// With the flag «Авто», the overlay's copy of it and the country run on crown-auto-selector; the client's own selector
// stays. The country is tuned as the managed ones: no result of another network.
func TestAdjustWithTheFlagMovesCrownsSelectors(t *testing.T) {
	setProviders(t, overlay.ModeWhitelist, checkconfig.Config{ProbesAllowed: []string{"http://127.0.0.1:9/check"}})
	forget(t)
	request := overlayRequest()
	request.ManagedSelectorTags, request.AutoSelectorTag = []string{"proxy"}, "proxy"
	request.CrownAutoSelector = true
	request.CountrySelectorTags = []string{"DE"}
	prepare(t, request)
	start := TakeStart()
	options := parse(t)
	// «Авто» under the proxy tag with tiers, as the desktop emits it, so the overlay copies it.
	var outbounds []option.Outbound
	for _, outbound := range options.Outbounds {
		switch outbound.Tag {
		case "proxy":
			continue
		case "Авто":
			outbound.Tag = "proxy"
			auto := outbound.Options.(*option.AutoSelectorOutboundOptions)
			auto.Strategy, auto.Tiers = "priority", [][]string{{"pool-0"}}
		}
		outbounds = append(outbounds, outbound)
	}
	options.Outbounds = outbounds
	withCountry(options)
	start.Adjust(options)
	if start.err != nil {
		t.Fatal(start.err)
	}
	types := typesOf(options)
	for _, tag := range []string{"proxy", "proxy-whitelist", "DE"} {
		if types[tag] != crownauto.Type {
			t.Fatalf("%s runs on %q: %v", tag, types[tag], types)
		}
	}
	if types["mine"] != C.TypeAutoSelector {
		t.Fatalf("the client's own selector moved: %v", types)
	}
	if start.whitelistSelector != "proxy-whitelist" {
		t.Fatalf("the watcher's copy of «Авто» is %q", start.whitelistSelector)
	}
	for _, outbound := range options.Outbounds {
		own, ok := outbound.Options.(*crownauto.Options)
		if !ok {
			continue
		}
		switch outbound.Tag {
		case "proxy":
			if own.Strategy != "priority" || !reflect.DeepEqual(own.Tiers, [][]string{{"pool-0"}}) || len(own.Warm) != 0 {
				t.Fatalf("«Авто»: %+v", own)
			}
		case "proxy-whitelist":
			if !reflect.DeepEqual(own.Tiers, [][]string{{"pool-1"}, {"pool-0"}}) {
				t.Fatalf("the copy: %+v", own)
			}
		case "DE":
			if len(own.Warm) != 0 || own.RestoreSelected == nil || *own.RestoreSelected {
				t.Fatalf("the country keeps the results of another network: %+v", own)
			}
		}
	}
}

// The flag alone moves only what Crown built: a config without managed selectors or countries keeps its own.
func TestAdjustWithTheFlagLeavesTheClientsSelectors(t *testing.T) {
	setProviders(t, overlay.ModeDefault, checkconfig.Bundled())
	forget(t)
	prepare(t, &PrepareStartRequest{CrownAutoSelector: true})
	start := TakeStart()
	options := parse(t)
	start.Adjust(options)
	if start.err != nil {
		t.Fatal(start.err)
	}
	for tag, kind := range typesOf(options) {
		if kind == crownauto.Type {
			t.Fatalf("moved %s, which nobody named", tag)
		}
	}
}

func TestNetworkTrackerTellsBackFromChanged(t *testing.T) {
	wifi := netwatch.Network{Handle: 1, Since: time.Now()}
	lte := netwatch.Network{Handle: 2, Since: time.Now()}
	none := netwatch.Network{}
	var tracker networkTracker
	steps := []struct {
		event netwatch.Event
		want  crownauto.NetworkEvent
		ok    bool
	}{
		{netwatch.Event{Previous: none, Network: wifi}, crownauto.NetworkChanged, true},
		{netwatch.Event{Previous: wifi, Network: none}, crownauto.NetworkLost, true},
		{netwatch.Event{Previous: none, Network: wifi}, crownauto.NetworkBack, true},
		{netwatch.Event{Previous: wifi, Network: lte}, crownauto.NetworkChanged, true},
		{netwatch.Event{Previous: lte, Network: none}, crownauto.NetworkLost, true},
		{netwatch.Event{Previous: none, Network: wifi}, crownauto.NetworkChanged, true},
		{netwatch.Event{Previous: wifi, Network: wifi}, 0, false},
	}
	for i, step := range steps {
		got, ok := tracker.next(step.event)
		if got != step.want || ok != step.ok {
			t.Fatalf("step %d: got %d %t, want %d %t", i, got, ok, step.want, step.ok)
		}
	}
}
