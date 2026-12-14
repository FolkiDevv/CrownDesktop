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

// Every selector Crown built runs on crown-auto-selector: «Авто» and the country, the country tuned as the managed
// ones (no result of another network); the client's own selector stays on auto-selector.
func TestAdjustMovesCrownsSelectors(t *testing.T) {
	setProviders(t, overlay.ModeDefault, checkconfig.Config{ProbesAllowed: []string{"http://127.0.0.1:9/check"}})
	forget(t)
	request := overlayRequest()
	request.ManagedSelectorTags, request.AutoSelectorTag = []string{"proxy"}, "proxy"
	request.CountrySelectorTags = []string{"DE"}
	prepare(t, request)
	start := TakeStart()
	options := parse(t)
	autoWithTiers(options)
	withCountry(options)
	start.Adjust(options)
	if start.err != nil {
		t.Fatal(start.err)
	}
	types := typesOf(options)
	if types["mine"] != C.TypeAutoSelector {
		t.Fatalf("the client's own selector moved: %v", types)
	}
	if auto := own(t, options, "proxy"); auto.Strategy != "priority" || !reflect.DeepEqual(auto.Tiers, [][]string{{"pool-0"}}) ||
		len(auto.Warm) != 0 || auto.PreferLast {
		t.Fatalf("«Авто»: %+v", auto)
	}
	if country := own(t, options, "DE"); len(country.Warm) != 0 || country.RestoreSelected == nil || *country.RestoreSelected {
		t.Fatalf("the country keeps the results of another network: %+v", country)
	}
}

// A config without managed selectors or countries keeps its own selectors.
func TestAdjustLeavesTheClientsSelectors(t *testing.T) {
	setProviders(t, overlay.ModeDefault, checkconfig.Bundled())
	forget(t)
	prepare(t, &PrepareStartRequest{})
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
