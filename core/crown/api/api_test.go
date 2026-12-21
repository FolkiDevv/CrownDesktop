package api

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/autotune"
	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/keywords"
	"ThroneCore/crown/overlay"
	"ThroneCore/crown/selector/crownauto"

	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	singjson "github.com/sagernet/sing/common/json"
	"google.golang.org/protobuf/proto"
)

// The synthetic config: a sniff head rule, then the routing profile's rule; two members under a managed auto-selector
// with a stored result, and one more selector the client does not manage.
const configJSON = `{
  "log": {"level": "warn"},
  "inbounds": [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 0}],
  "outbounds": [
    {"type": "direct", "tag": "direct"},
    {"type": "direct", "tag": "proxy"},
    {"type": "direct", "tag": "pool-0"},
    {"type": "direct", "tag": "pool-1"},
    {"type": "auto-selector", "tag": "Авто", "outbounds": ["pool-0", "pool-1"], "url": "http://127.0.0.1:9/",
     "interval": "60s", "warm": [{"tag": "pool-0", "rtt": 4321, "age": 1}]},
    {"type": "auto-selector", "tag": "mine", "outbounds": ["pool-0", "pool-1"], "url": "http://127.0.0.1:9/",
     "interval": "60s", "warm": [{"tag": "pool-1", "rtt": 1234, "age": 1}]}
  ],
  "dns": {
    "servers": [{"type": "local", "tag": "dns-remote"}, {"type": "local", "tag": "dns-direct"}, {"type": "local", "tag": "dns-local"}],
    "rules": [{"domain": ["local.example"], "action": "predefined"}]
  },
  "route": {
    "rules": [{"action": "sniff"}, {"domain": ["profile.example"], "outbound": "direct"}],
    "final": "proxy"
  }
}`

// The profile's first rule follows the sniff rule; the overlay's DNS rules go after the config's one.
const (
	routeIndex = 1
	dnsIndex   = 1
)

func desktopTags() *OverlayTags {
	return &OverlayTags{Direct: "direct", Proxy: "proxy", DnsRemote: "dns-remote", DnsLocal: "dns-local", DnsDirect: "dns-direct"}
}

func overlayRequest() *PrepareStartRequest {
	return &PrepareStartRequest{
		Overlay:             true,
		OverlayRouteIndex:   routeIndex,
		OverlayDnsIndex:     dnsIndex,
		ManagedSelectorTags: []string{"Авто"},
		OverlayTags:         desktopTags(),
	}
}

func parse(t *testing.T) *option.Options {
	t.Helper()
	options, err := singjson.UnmarshalExtendedContext[option.Options](include.Context(context.Background()), []byte(configJSON))
	if err != nil {
		t.Fatal(err)
	}
	return &options
}

func marshal(t *testing.T, options *option.Options) string {
	t.Helper()
	content, err := singjson.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// call runs a method through Handlers, protobuf in and out, as the RPC dispatch table does.
func call[Resp proto.Message](t *testing.T, method string, request proto.Message, response Resp) error {
	t.Helper()
	payload, err := proto.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	handler, found := Handlers()[method]
	if !found {
		t.Fatalf("no handler for %s", method)
	}
	answer, err := handler(context.Background(), payload)
	if err != nil {
		return err
	}
	if err := proto.Unmarshal(answer, response); err != nil {
		t.Fatal(err)
	}
	return nil
}

func prepare(t *testing.T, request *PrepareStartRequest) {
	t.Helper()
	if err := call(t, "CrownPrepareStart", request, &PrepareStartResponse{}); err != nil {
		t.Fatal(err)
	}
}

// forget drops what an earlier test prepared and what this one leaves.
func forget(t *testing.T) {
	TakeStart()
	t.Cleanup(func() { TakeStart() })
}

func setProviders(t *testing.T, mode string, config checkconfig.Config) {
	t.Helper()
	initialMode, networkSince, checkConfig := InitialMode, NetworkSince, CheckConfig
	t.Cleanup(func() { InitialMode, NetworkSince, CheckConfig = initialMode, networkSince, checkConfig })
	InitialMode = func() string { return mode }
	CheckConfig = func() checkconfig.Config { return config }
}

func TestHandlersAreCrownMethods(t *testing.T) {
	handlers := Handlers()
	if len(handlers) != 16+13 {
		t.Fatalf("handlers: %v", handlers)
	}
	for name := range handlers {
		if !strings.HasPrefix(name, "Crown") {
			t.Fatalf("%s would share the namespace of Throne's methods", name)
		}
	}
}

func TestGetCheckConfig(t *testing.T) {
	config := checkconfig.Config{
		Version:       7,
		ProbesAllowed: []string{"not a url", "https://allowed.example/"},
		WLKeywords:    []string{"БС", "LTE"},
	}
	setProviders(t, overlay.ModeDefault, config)
	var response GetCheckConfigResponse
	if err := call(t, "CrownGetCheckConfig", &GetCheckConfigRequest{}, &response); err != nil {
		t.Fatal(err)
	}
	want := &GetCheckConfigResponse{
		Version:              7,
		WlKeywords:           []string{"БС", "LTE"},
		WhitelistTierPattern: keywords.Pattern(config.WLKeywords),
		OrdinaryTierPattern:  keywords.NotPattern(config.WLKeywords),
		ConnectivityUrl:      "https://allowed.example/",
	}
	if !proto.Equal(&response, want) {
		t.Fatalf("got %v, want %v", &response, want)
	}
}

func TestGetCheckConfigOfTheBundledCopy(t *testing.T) {
	bundled := checkconfig.Bundled()
	var response GetCheckConfigResponse
	if err := call(t, "CrownGetCheckConfig", &GetCheckConfigRequest{}, &response); err != nil {
		t.Fatal(err)
	}
	if int(response.GetVersion()) != bundled.Version || !reflect.DeepEqual(response.GetWlKeywords(), bundled.WLKeywords) ||
		response.GetConnectivityUrl() != autotune.ConnectivityURL(bundled) || response.GetWhitelistTierPattern() == "" {
		t.Fatalf("got %v for the bundled %+v", &response, bundled)
	}
}

func TestPrepareStartRoundTrip(t *testing.T) {
	forget(t)
	request := overlayRequest()
	request.OverlayRemoteDnsDisableIpv6 = true
	prepare(t, request)
	start := TakeStart()
	want := &Start{
		overlay: &overlay.Params{
			RouteIndex: routeIndex, DNSIndex: dnsIndex,
			Direct: "direct", Proxy: "proxy", DNSRemote: "dns-remote", DNSLocal: "dns-local", DNSDirect: "dns-direct",
			RemoteDNSDisableIPv6: true,
		},
		managedTags:  []string{"Авто"},
		serviceRules: true,
	}
	if !reflect.DeepEqual(start, want) {
		t.Fatalf("prepared %+v, want %+v", start, want)
	}
}

func TestPreparedStartHoldsForOneStart(t *testing.T) {
	forget(t)
	prepare(t, overlayRequest())
	if TakeStart() == nil {
		t.Fatal("the Start after CrownPrepareStart has nothing prepared")
	}
	if start := TakeStart(); start != nil {
		t.Fatalf("the next Start still has %+v", start)
	}
}

func TestPrepareStartReplacesTheEarlierOne(t *testing.T) {
	forget(t)
	prepare(t, overlayRequest())
	prepare(t, &PrepareStartRequest{ManagedSelectorTags: []string{"mine"}})
	start := TakeStart()
	if start.overlay != nil || !reflect.DeepEqual(start.managedTags, []string{"mine"}) {
		t.Fatalf("prepared %+v", start)
	}
}

func TestPrepareStartRefusesAnIncompleteOverlay(t *testing.T) {
	for name, change := range map[string]func(*PrepareStartRequest){
		"no tags":              func(r *PrepareStartRequest) { r.OverlayTags = nil },
		"no proxy tag":         func(r *PrepareStartRequest) { r.OverlayTags.Proxy = "" },
		"negative route index": func(r *PrepareStartRequest) { r.OverlayRouteIndex = -1 },
		"negative DNS index":   func(r *PrepareStartRequest) { r.OverlayDnsIndex = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			forget(t)
			prepare(t, &PrepareStartRequest{ManagedSelectorTags: []string{"mine"}})
			request := overlayRequest()
			change(request)
			if err := call(t, "CrownPrepareStart", request, &PrepareStartResponse{}); err == nil {
				t.Fatal("refused nothing")
			}
			if start := TakeStart(); start == nil || !reflect.DeepEqual(start.managedTags, []string{"mine"}) {
				t.Fatalf("the earlier request is gone: %+v", start)
			}
		})
	}
}

func TestStartWithoutPrepareLeavesTheConfig(t *testing.T) {
	forget(t)
	start := TakeStart()
	options := parse(t)
	before := marshal(t, options)
	start.Adjust(options)
	if after := marshal(t, options); after != before {
		t.Fatalf("the config changed:\n%s\n%s", before, after)
	}
	if err := start.Started(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAdjustAppliesOverlayAndTuning(t *testing.T) {
	setProviders(t, overlay.ModeWhitelist, checkconfig.Config{ProbesAllowed: []string{"http://127.0.0.1:9/check"}})
	forget(t)
	prepare(t, overlayRequest())
	start := TakeStart()
	options := parse(t)
	start.Adjust(options)
	if start.err != nil {
		t.Fatal(start.err)
	}

	// The overlay: as overlay.Apply puts it, in the mode of the session.
	want := parse(t)
	if err := overlay.Apply(want, overlay.Params{
		RouteIndex: routeIndex, DNSIndex: dnsIndex,
		Direct: "direct", Proxy: "proxy", DNSRemote: "dns-remote", DNSLocal: "dns-local", DNSDirect: "dns-direct",
		InitialMode: overlay.ModeWhitelist,
	}); err != nil {
		t.Fatal(err)
	}
	if got, wanted := marshal(t, &option.Options{Route: options.Route, DNS: options.DNS}),
		marshal(t, &option.Options{Route: want.Route, DNS: want.DNS}); got != wanted {
		t.Fatalf("route and DNS:\n%s\nwant\n%s", got, wanted)
	}
	if mode := options.Experimental.ClashAPI.DefaultMode; mode != overlay.ModeWhitelist {
		t.Fatalf("starts in %q", mode)
	}

	// The managed selector runs on crown-auto-selector with no stored result of another network; the client's own
	// stays on auto-selector as built.
	managed, mine := own(t, options, "Авто"), selector(t, options, "mine")
	if len(managed.Warm) != 0 || managed.RestoreSelected == nil || *managed.RestoreSelected {
		t.Fatalf("managed selector not tuned: %s", marshal(t, &option.Options{Outbounds: options.Outbounds}))
	}
	if mine.Timeout != 0 || mine.ConnectivityURL != "" || len(mine.Warm) != 1 {
		t.Fatalf("the client's own selector was tuned: %s", marshal(t, &option.Options{Outbounds: options.Outbounds}))
	}
}

func TestAdjustTuningKeepsResultsOfThisNetwork(t *testing.T) {
	setProviders(t, overlay.ModeDefault, checkconfig.Bundled())
	NetworkSince = func() time.Time { return time.Now().Add(-time.Hour) }
	forget(t)
	prepare(t, &PrepareStartRequest{ManagedSelectorTags: []string{"Авто"}})
	start := TakeStart()
	options := parse(t)
	start.Adjust(options)
	if start.err != nil {
		t.Fatal(start.err)
	}
	if warm := own(t, options, "Авто").Warm; len(warm) != 1 {
		t.Fatalf("a result taken a second ago in the network seen for an hour was dropped: %v", warm)
	}
	if options.Experimental != nil {
		t.Fatal("tuning alone put a mode manager on the config")
	}
}

func TestAdjustFailureLeavesAnEmptyConfig(t *testing.T) {
	for name, request := range map[string]*PrepareStartRequest{
		"route index past the rules": {Overlay: true, OverlayRouteIndex: 5, OverlayDnsIndex: dnsIndex, OverlayTags: desktopTags()},
		"managed tag of a direct":    {ManagedSelectorTags: []string{"pool-0"}},
	} {
		t.Run(name, func(t *testing.T) {
			forget(t)
			prepare(t, request)
			start := TakeStart()
			options := parse(t)
			start.Adjust(options)
			if !reflect.DeepEqual(*options, option.Options{}) {
				t.Fatalf("the config to start is not empty: %s", marshal(t, options))
			}
			if err := start.Started(context.Background()); err == nil {
				t.Fatal("Started let the Start go on")
			}
		})
	}
}

func selector(t *testing.T, options *option.Options, tag string) *option.AutoSelectorOutboundOptions {
	t.Helper()
	for _, outbound := range options.Outbounds {
		if outbound.Tag == tag {
			return outbound.Options.(*option.AutoSelectorOutboundOptions)
		}
	}
	t.Fatalf("no outbound %q", tag)
	return nil
}

// own is the crown-auto-selector of options with tag.
func own(t *testing.T, options *option.Options, tag string) *crownauto.Options {
	t.Helper()
	for _, outbound := range options.Outbounds {
		if outbound.Tag == tag {
			if outbound.Type != crownauto.Type {
				t.Fatalf("%q runs on %q", tag, outbound.Type)
			}
			return outbound.Options.(*crownauto.Options)
		}
	}
	t.Fatalf("no outbound %q", tag)
	return nil
}

// autoWithTiers puts the managed «Авто» under the proxy tag with its tiers, as the desktop emits it.
func autoWithTiers(options *option.Options) {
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
}

// The whitelist rules go through «Авто» itself (no copy of it): started under them, «Авто» puts the servers for
// whitelists first from the start.
func TestAdjustStartsTheWhitelistRulesOnAutoItself(t *testing.T) {
	for _, mode := range []string{overlay.ModeWhitelist, overlay.ModeDefault} {
		t.Run(mode, func(t *testing.T) {
			setProviders(t, mode, checkconfig.Config{ProbesAllowed: []string{"http://127.0.0.1:9/check"}})
			forget(t)
			request := overlayRequest()
			request.ManagedSelectorTags, request.AutoSelectorTag = []string{"proxy"}, "proxy"
			prepare(t, request)
			start := TakeStart()
			options := parse(t)
			autoWithTiers(options)
			before := len(options.Outbounds)
			start.Adjust(options)
			if start.err != nil {
				t.Fatal(start.err)
			}
			if len(options.Outbounds) != before {
				t.Fatalf("the overlay added outbounds: %v", typesOf(options))
			}
			auto := own(t, options, "proxy")
			if !reflect.DeepEqual(auto.Tiers, [][]string{{"pool-0"}}) || auto.PreferLast != (mode == overlay.ModeWhitelist) {
				t.Fatalf("«Авто» in %s: %+v", mode, auto)
			}
			if route := marshal(t, &option.Options{Route: options.Route}); strings.Contains(route, "proxy-whitelist") {
				t.Fatalf("a rule goes to a copy of «Авто»: %s", route)
			}
		})
	}
}
