package overlay

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/sagernet/sing-box/experimental/clashmode"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json"
)

// The fixtures are configs of the desktop generator (Throne -dump-configs) for one socks server at a documentation
// address and a smart-like routing profile: private networks and .ru direct, everything else through the proxy.
// desktop-race.json has two remote DNS servers, which race, and IPv6 off for the remote and the direct DNS.
const (
	fixture     = "testdata/desktop.json"
	raceFixture = "testdata/desktop-race.json"
)

// The fixtures' positions: after sniff, the DNS hijack and the dns-in reject; after the localhost answers.
const (
	fixtureRouteIndex = 3
	fixtureDNSIndex   = 2
)

func desktopParams() Params {
	return Params{
		RouteIndex:  fixtureRouteIndex,
		DNSIndex:    fixtureDNSIndex,
		Direct:      "direct",
		Proxy:       "proxy",
		DNSRemote:   "dns-remote",
		DNSLocal:    "dns-local",
		DNSDirect:   "dns-direct",
		InitialMode: ModeDefault,
	}
}

func load(t *testing.T, path string) *option.Options {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	options, err := json.UnmarshalExtendedContext[option.Options](include.Context(context.Background()), content)
	if err != nil {
		t.Fatal(err)
	}
	return &options
}

func applied(t *testing.T, path string, p Params) *option.Options {
	t.Helper()
	options := load(t, path)
	if err := Apply(options, p); err != nil {
		t.Fatal(err)
	}
	return options
}

// asJSON is a value as sing-box writes it back: a route action and a one-item list come out in their short form.
func asJSON(t *testing.T, v any) map[string]any {
	t.Helper()
	content, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(content, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func rulesJSON[T any](t *testing.T, rules []T) []map[string]any {
	out := make([]map[string]any, len(rules))
	for i, rule := range rules {
		out[i] = asJSON(t, rule)
	}
	return out
}

// AutoRegimeConfigTest.whitelistRulesComeFirstUnderTheirClashMode.
func TestWhitelistRulesComeFirstUnderTheirClashMode(t *testing.T) {
	before := rulesJSON(t, load(t, fixture).Route.Rules)
	rules := rulesJSON(t, applied(t, fixture, desktopParams()).Route.Rules)

	var tagged []int
	for i, rule := range rules {
		if _, has := rule["clash_mode"]; has {
			tagged = append(tagged, i)
		}
	}
	if !reflect.DeepEqual(tagged, []int{fixtureRouteIndex, fixtureRouteIndex + 1}) {
		t.Fatalf("private networks direct, then the catch-all, at the profile's first rule: %v", rules)
	}
	want := []map[string]any{
		{"clash_mode": ModeWhitelist, "ip_is_private": true, "outbound": "direct"},
		{"clash_mode": ModeWhitelist, "outbound": "proxy"},
	}
	if got := rules[fixtureRouteIndex : fixtureRouteIndex+2]; !reflect.DeepEqual(got, want) {
		t.Fatalf("overlay rules: got %v, want %v", got, want)
	}
	// Behind sniffing and the DNS hijack, ahead of every rule of the smart profile, which keep their order.
	if !reflect.DeepEqual(rules[:fixtureRouteIndex], before[:fixtureRouteIndex]) ||
		!reflect.DeepEqual(rules[fixtureRouteIndex+2:], before[fixtureRouteIndex:]) {
		t.Fatalf("the config's own rules moved: before %v, after %v", before, rules)
	}
	if rules[0]["action"] != "sniff" || rules[1]["action"] != "hijack-dns" {
		t.Fatalf("head rules: %v", rules[:2])
	}
}

// AutoRegimeConfigTest.whitelistDnsGoesThroughTheTunnel.
func TestWhitelistDNSGoesThroughTheTunnel(t *testing.T) {
	before := rulesJSON(t, load(t, fixture).DNS.Rules)
	rules := rulesJSON(t, applied(t, fixture, desktopParams()).DNS.Rules)
	if len(rules) != len(before)+2 {
		t.Fatalf("the whitelist rule and the marker more: %v", rules)
	}
	want := map[string]any{"clash_mode": ModeWhitelist, "server": "dns-remote"}
	if !reflect.DeepEqual(rules[fixtureDNSIndex], want) {
		t.Fatalf("DNS rule at %d: got %v, want %v", fixtureDNSIndex, rules[fixtureDNSIndex], want)
	}
	// Ahead of the smart profile's direct sites, which then reach the direct DNS only outside the whitelists.
	if !reflect.DeepEqual(rules[:fixtureDNSIndex], before[:fixtureDNSIndex]) ||
		!reflect.DeepEqual(rules[fixtureDNSIndex+2:], before[fixtureDNSIndex:]) {
		t.Fatalf("the config's own DNS rules moved: before %v, after %v", before, rules)
	}
	if rules[fixtureDNSIndex+2]["server"] != "dns-direct" {
		t.Fatalf("the direct sites' rule should follow: %v", rules)
	}
}

// appendDnsRoute: the AAAA guard and the race the config's remote DNS rules have, under a race tag of their own.
func TestWhitelistDNSRacesBehindTheIPv6GuardLikeTheRemoteDNS(t *testing.T) {
	before := rulesJSON(t, load(t, raceFixture).DNS.Rules)
	p := desktopParams()
	p.RemoteDNSDisableIPv6 = true // as the fixture was generated
	rules := rulesJSON(t, applied(t, raceFixture, p).DNS.Rules)
	w := ModeWhitelist
	want := []map[string]any{
		{"clash_mode": w, "query_type": "AAAA", "action": "predefined"},
		{"clash_mode": w, "action": "evaluate", "server": "dns-remote", "tag": "race1-0"},
		{"clash_mode": w, "action": "evaluate", "server": "dns-remote-1", "tag": "race1-1"},
		{"match_response": "race1-0", "response_rcode": "NOERROR", "action": "respond", "race": true},
		{"match_response": "race1-1", "response_rcode": "NOERROR", "action": "respond", "race": true},
		{"match_response": "race1-0", "response_rcode": "NXDOMAIN", "action": "respond", "race": true},
		{"match_response": "race1-1", "response_rcode": "NXDOMAIN", "action": "respond", "race": true},
		{"clash_mode": w, "action": "predefined", "rcode": "SERVFAIL"},
		markerJSON,
	}
	end := fixtureDNSIndex + len(want)
	if len(rules) != len(before)+len(want) || !reflect.DeepEqual(rules[fixtureDNSIndex:end], want) {
		t.Fatalf("overlay DNS rules:\ngot  %v\nwant %v", rules[fixtureDNSIndex:min(end, len(rules))], want)
	}
	if !reflect.DeepEqual(rules[end:], before[fixtureDNSIndex:]) {
		t.Fatalf("the config's own DNS rules moved: before %v, after %v", before, rules)
	}
}

func TestWhitelistDNSSendsAAAAOnWhenIPv6IsOn(t *testing.T) {
	// The setting decides, not the guards the config's own remote DNS rules have.
	for _, rule := range rulesJSON(t, applied(t, raceFixture, desktopParams()).DNS.Rules) {
		if _, guard := rule["query_type"]; guard && rule["clash_mode"] == ModeWhitelist {
			t.Fatalf("an AAAA guard with IPv6 on: %v", rule)
		}
	}
}

func directOutbound(t *testing.T, options *option.Options) *option.DirectOutboundOptions {
	t.Helper()
	for _, outbound := range options.Outbounds {
		if outbound.Tag == "direct" {
			return outbound.Options.(*option.DirectOutboundOptions)
		}
	}
	t.Fatal("no direct outbound")
	return nil
}

// AutoRegimeConfigTest.serverHostnamesResolveThroughTheNetworksOwnDns (FolkiDevv/Crown#109).
func TestServerHostnamesResolveThroughTheNetworksOwnDNS(t *testing.T) {
	options := applied(t, fixture, desktopParams())
	if resolver := options.Route.DefaultDomainResolver; resolver == nil || resolver.Server != "dns-local" {
		t.Fatalf("default_domain_resolver: %+v", resolver)
	}
	// The direct DNS still serves direct connections to a hostname.
	if resolver := directOutbound(t, options).DomainResolver; resolver == nil || resolver.Server != "dns-direct" {
		t.Fatalf("direct outbound domain_resolver: %+v", resolver)
	}
}

// AutoRegimeConfigTest.serverHostnameResolverKeepsTheDirectStrategy.
func TestServerHostnameResolverKeepsTheDirectStrategy(t *testing.T) {
	before := *load(t, raceFixture).Route.DefaultDomainResolver
	options := applied(t, raceFixture, desktopParams())
	if got := options.Route.DefaultDomainResolver.Strategy; got != before.Strategy || got.String() != "ipv4_only" {
		t.Fatalf("strategy: got %q, want the direct resolver's %q", got, before.Strategy)
	}
	if got := *directOutbound(t, options).DomainResolver; got != before {
		t.Fatalf("direct outbound domain_resolver: got %+v, want %+v", got, before)
	}
}

// AutoRegimeConfigTest.aRawDnsObjectKeepsTheDirectResolver: a DNS section of the user's own has neither dns-local nor
// dns-remote; the route rules still go on.
func TestOwnDNSSectionKeepsItsResolverAndRules(t *testing.T) {
	options := load(t, fixture)
	options.DNS = &option.DNSOptions{RawDNSOptions: option.RawDNSOptions{Servers: []option.DNSServerOptions{{Tag: "dns-direct", Type: "local"}}}}
	resolver := *options.Route.DefaultDomainResolver
	if err := Apply(options, Params{RouteIndex: fixtureRouteIndex, Direct: "direct", Proxy: "proxy", DNSRemote: "dns-remote", DNSLocal: "dns-local", DNSDirect: "dns-direct"}); err != nil {
		t.Fatal(err)
	}
	if *options.Route.DefaultDomainResolver != resolver || directOutbound(t, options).DomainResolver != nil {
		t.Fatalf("resolvers changed: %+v, %+v", options.Route.DefaultDomainResolver, directOutbound(t, options).DomainResolver)
	}
	if len(options.DNS.Rules) != 1 || !reflect.DeepEqual(asJSON(t, options.DNS.Rules[0]), markerJSON) {
		t.Fatalf("DNS rules: %v", rulesJSON(t, options.DNS.Rules))
	}
	if options.Route.Rules[fixtureRouteIndex].DefaultOptions.ClashMode != ModeWhitelist {
		t.Fatal("no route rules of the overlay")
	}
}

// AutoRegimeConfigTest.noOverlayNoClashMode: the generator's config itself has no clash mode and no Clash API.
func TestFixtureHasNoClashModeOfItsOwn(t *testing.T) {
	for _, path := range []string{fixture, raceFixture} {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(content), "clash_mode") || strings.Contains(string(content), "clash_api") {
			t.Fatalf("%s already carries a clash mode", path)
		}
	}
}

// sing-box builds its mode manager only with a Clash API: an empty one, listening nowhere, in InitialMode.
func TestModeManagerWithoutController(t *testing.T) {
	for _, mode := range []string{"", ModeDefault, ModeWhitelist, "WHITELIST"} {
		p := desktopParams()
		p.InitialMode = mode
		api := applied(t, fixture, p).Experimental.ClashAPI
		want := ModeDefault
		if mode != "" && mode != ModeDefault {
			want = ModeWhitelist
		}
		if api == nil || !reflect.DeepEqual(*api, option.ClashAPIOptions{DefaultMode: want}) {
			t.Fatalf("initial mode %q: clash_api %+v", mode, api)
		}
	}
}

// A Clash API the user turned on keeps its controller; only the mode is the client's.
func TestUsersClashAPIKeepsItsController(t *testing.T) {
	options := load(t, fixture)
	options.Experimental.ClashAPI = &option.ClashAPIOptions{ExternalController: "127.0.0.1:9090", Secret: "s", DefaultMode: "Global"}
	p := desktopParams()
	p.InitialMode = ModeWhitelist
	if err := Apply(options, p); err != nil {
		t.Fatal(err)
	}
	want := option.ClashAPIOptions{ExternalController: "127.0.0.1:9090", Secret: "s", DefaultMode: ModeWhitelist}
	if got := *options.Experimental.ClashAPI; !reflect.DeepEqual(got, want) {
		t.Fatalf("clash_api: got %+v, want %+v", got, want)
	}
}

func TestApplyTwiceChangesNothing(t *testing.T) {
	for _, path := range []string{fixture, raceFixture} {
		options := applied(t, path, desktopParams())
		once := asJSON(t, options)
		if err := Apply(options, desktopParams()); err != nil {
			t.Fatal(err)
		}
		if twice := asJSON(t, options); !reflect.DeepEqual(once, twice) {
			t.Fatalf("%s: a second Apply changed the config:\nonce  %v\ntwice %v", path, once, twice)
		}
	}
}

func TestIndexOutOfRangeFailsStart(t *testing.T) {
	routes := len(load(t, fixture).Route.Rules)
	dnsRules := len(load(t, fixture).DNS.Rules)
	for _, c := range []struct {
		name       string
		route, dns int
		message    string
	}{
		{"negative route", -1, 0, "route rule index -1 is out of range"},
		{"route past the end", routes + 1, 0, "route rule index 6 is out of range, the config has 5 route rules"},
		{"negative DNS", 0, -1, "DNS rule index -1 is out of range"},
		{"DNS past the end", 0, dnsRules + 1, "DNS rule index 5 is out of range, the config has 4 DNS rules"},
	} {
		options := load(t, fixture)
		before := asJSON(t, options)
		p := desktopParams()
		p.RouteIndex, p.DNSIndex = c.route, c.dns
		err := Apply(options, p)
		if err == nil || !strings.Contains(err.Error(), c.message) {
			t.Fatalf("%s: got %v, want %q", c.name, err, c.message)
		}
		if after := asJSON(t, options); !reflect.DeepEqual(before, after) {
			t.Fatalf("%s: a failed Apply changed the config", c.name)
		}
	}
	// The ends are positions too: before every rule and after the last.
	for _, p := range []Params{{RouteIndex: 0, DNSIndex: 0}, {RouteIndex: routes, DNSIndex: dnsRules}} {
		params := desktopParams()
		params.RouteIndex, params.DNSIndex = p.RouteIndex, p.DNSIndex
		applied(t, fixture, params)
	}
}

func TestParamsAreChecked(t *testing.T) {
	noProxy := desktopParams()
	noProxy.Proxy = ""
	unknownMode := desktopParams()
	unknownMode.InitialMode = "Global"
	for _, p := range []Params{noProxy, unknownMode} {
		options := load(t, fixture)
		if err := Apply(options, p); err == nil {
			t.Fatalf("%+v: no error", p)
		}
	}
}

// Apply adds a Clash API, which only a core built with with_clash_api can create: the desktop and the Android builds.
func TestCoreBuildsIncludeClashAPI(t *testing.T) {
	for _, script := range []string{"../../../script/build_go.sh", "../../../script/build_android.sh"} {
		content, err := os.ReadFile(script)
		if err != nil {
			t.Fatal(err)
		}
		var tags string
		for _, line := range strings.Split(string(content), "\n") {
			if strings.HasPrefix(line, "TAGS=") {
				tags = line
				break
			}
		}
		if !strings.Contains(tags, "with_clash_api") {
			t.Fatalf("%s builds the core without with_clash_api: %q", script, tags)
		}
	}
}

// defaultModeMarker as the config carries it.
var markerJSON = map[string]any{
	"type": "logical", "mode": "and", "action": "reject",
	"rules": []any{map[string]any{"clash_mode": ModeDefault}, map[string]any{"clash_mode": ModeWhitelist}},
}

// Whatever mode the core starts in, it can switch to the other: sing-box lists only the modes the rules name.
func TestCoreListsBothModes(t *testing.T) {
	for _, mode := range []string{ModeDefault, ModeWhitelist} {
		p := desktopParams()
		p.InitialMode = mode
		modes := clashmode.CalculateModeList(*applied(t, fixture, p))
		if !hasMode(modes, ModeDefault) || !hasMode(modes, ModeWhitelist) {
			t.Fatalf("initial mode %s: modes %v", mode, modes)
		}
	}
}

// A rule of the profile that names the whitelist mode is not the overlay: the catch-all still goes in.
func TestProfileRuleNamingTheModeIsNotTheOverlay(t *testing.T) {
	options := load(t, fixture)
	own := options.Route.Rules[fixtureRouteIndex]
	own.DefaultOptions.ClashMode = ModeWhitelist
	options.Route.Rules[fixtureRouteIndex] = own
	if err := Apply(options, desktopParams()); err != nil {
		t.Fatal(err)
	}
	rules := rulesJSON(t, options.Route.Rules)
	if want := (map[string]any{"clash_mode": ModeWhitelist, "outbound": "proxy"}); !reflect.DeepEqual(rules[fixtureRouteIndex+1], want) {
		t.Fatalf("no catch-all of the overlay: %v", rules)
	}
}

// A failed Apply leaves a config without route or DNS section as it was.
func TestFailedApplyAddsNoSections(t *testing.T) {
	options := &option.Options{}
	p := desktopParams()
	p.RouteIndex = 1
	if err := Apply(options, p); err == nil || options.Route != nil || options.DNS != nil {
		t.Fatalf("err %v, route %v, dns %v", err, options.Route, options.DNS)
	}
}

// With IPv6 off and no rule of the config sending queries to the remote DNS (the final DNS goes direct), the guard is
// still there: the config cannot tell, the setting can.
func TestIPv6GuardWithoutRemoteDNSRules(t *testing.T) {
	options := load(t, fixture)
	options.DNS.Rules = options.DNS.Rules[:len(options.DNS.Rules)-1] // the final rule to dns-remote
	p := desktopParams()
	p.RemoteDNSDisableIPv6 = true
	if err := Apply(options, p); err != nil {
		t.Fatal(err)
	}
	rules := rulesJSON(t, options.DNS.Rules)
	want := []map[string]any{
		{"clash_mode": ModeWhitelist, "query_type": "AAAA", "action": "predefined"},
		{"clash_mode": ModeWhitelist, "server": "dns-remote"},
	}
	if !reflect.DeepEqual(rules[fixtureDNSIndex:fixtureDNSIndex+2], want) {
		t.Fatalf("overlay DNS rules: %v", rules)
	}
}
