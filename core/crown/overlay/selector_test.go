package overlay

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"ThroneCore/internal/boxmain"

	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing/common/json/badoption"
	"github.com/sagernet/sing/service"
)

// The managed «Авто» as the desktop builds it: ordinary servers in its tier, the servers for whitelists after it.
func autoSelector() *option.AutoSelectorOutboundOptions {
	return &option.AutoSelectorOutboundOptions{
		Outbounds:     []string{"ordinary-1", "ordinary-2", "wl-1", "wl-2"},
		URL:           "https://probe.example/generate_204",
		Interval:      badoption.Duration(time.Minute),
		WatchInterval: badoption.Duration(5 * time.Second),
		Timeout:       badoption.Duration(3500 * time.Millisecond),
		Strategy:      group.StrategyPriority,
		Tiers:         [][]string{{"ordinary-1", "ordinary-2"}},
		Warm:          []option.AutoSelectorWarmEntry{{Tag: "wl-1", RTT: 80}},
	}
}

// withAuto is the fixture with «Авто» under the proxy tag, the way the desktop generator emits it.
func withAuto(t *testing.T, path string) *option.Options {
	t.Helper()
	options := load(t, path)
	options.Outbounds = []option.Outbound{{Type: C.TypeAutoSelector, Tag: "proxy", Options: autoSelector()}}
	for _, member := range []string{"ordinary-1", "ordinary-2", "wl-1", "wl-2", "direct"} {
		options.Outbounds = append(options.Outbounds, option.Outbound{Type: C.TypeDirect, Tag: member, Options: &option.DirectOutboundOptions{}})
	}
	return options
}

func autoParams() Params {
	p := desktopParams()
	p.AutoSelector = "proxy"
	return p
}

func outbound(options *option.Options, tag string) *option.Outbound {
	for i := range options.Outbounds {
		if options.Outbounds[i].Tag == tag {
			return &options.Outbounds[i]
		}
	}
	return nil
}

// The user's report «подключение сразу в БС — сервер не из БС»: «Авто» runs ordinary servers first, so the whitelist
// rules reached a server for whitelists only after every ordinary one failed. They now route through a copy of «Авто»
// with the servers for whitelists first, and so does their remote DNS; «Авто» itself is left as it was.
func TestWhitelistRulesRouteThroughTheCopyOfAuto(t *testing.T) {
	options := withAuto(t, fixture)
	if err := Apply(options, autoParams()); err != nil {
		t.Fatal(err)
	}
	if got := WhitelistSelectorOf(options, autoParams()); got != "proxy-whitelist" {
		t.Fatalf("WhitelistSelectorOf = %q", got)
	}
	copied := outbound(options, "proxy-whitelist")
	if copied == nil || copied.Type != C.TypeAutoSelector {
		t.Fatalf("no copy of «Авто»: %+v", options.Outbounds)
	}
	got := copied.Options.(*option.AutoSelectorOutboundOptions)
	want := autoSelector()
	want.Tiers = [][]string{{"wl-1", "wl-2"}, {"ordinary-1", "ordinary-2"}}
	// A cold start picks the first member listed.
	want.Outbounds = []string{"wl-1", "wl-2", "ordinary-1", "ordinary-2"}
	// The watch of the selected server runs with the tier: no probes of its own while the copy carries nothing.
	want.WatchInterval = want.Interval
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the copy:\n got %+v\nwant %+v", got, want)
	}
	if auto := outbound(options, "proxy").Options.(*option.AutoSelectorOutboundOptions); !reflect.DeepEqual(auto, autoSelector()) {
		t.Fatalf("«Авто» changed: %+v", auto)
	}

	rules := rulesJSON(t, options.Route.Rules)
	if catchAll := rules[fixtureRouteIndex+1]; catchAll["clash_mode"] != ModeWhitelist || catchAll["outbound"] != "proxy-whitelist" {
		t.Fatalf("the whitelist catch-all: %v", catchAll)
	}
	// The routing profile's own rules still go to the proxy, «Авто».
	if final := options.Route.Final; final != "proxy" {
		t.Fatalf("final %q", final)
	}

	var remote *option.DNSServerOptions
	for i := range options.DNS.Servers {
		if options.DNS.Servers[i].Tag == "dns-remote-whitelist" {
			remote = &options.DNS.Servers[i]
		}
	}
	if remote == nil {
		t.Fatalf("no remote DNS through the copy: %+v", options.DNS.Servers)
	}
	https := remote.Options.(*option.RemoteHTTPSDNSServerOptions)
	if https.Detour != "proxy-whitelist" || https.Server != "8.8.8.8" || https.Path != "/dns-query" {
		t.Fatalf("the remote DNS through the copy: %+v", https)
	}
	for _, server := range options.DNS.Servers {
		if original, isHTTPS := server.Options.(*option.RemoteHTTPSDNSServerOptions); isHTTPS && server.Tag == "dns-remote" && original.Detour != "proxy" {
			t.Fatalf("the remote DNS of the routing profile moved to %q", original.Detour)
		}
	}
	dnsRules := rulesJSON(t, options.DNS.Rules)
	if rule := dnsRules[fixtureDNSIndex]; rule["clash_mode"] != ModeWhitelist || rule["server"] != "dns-remote-whitelist" {
		t.Fatalf("the whitelist DNS rule: %v", rule)
	}

	// Applied again: nothing doubles.
	outbounds, servers := len(options.Outbounds), len(options.DNS.Servers)
	if err := Apply(options, autoParams()); err != nil {
		t.Fatal(err)
	}
	if len(options.Outbounds) != outbounds || len(options.DNS.Servers) != servers {
		t.Fatalf("a second Apply added %d outbounds and %d DNS servers", len(options.Outbounds)-outbounds, len(options.DNS.Servers)-servers)
	}
}

// With racing remote DNS servers each one that dials through «Авто» gets its copy.
func TestEveryRacingRemoteDNSGoesThroughTheCopy(t *testing.T) {
	options := withAuto(t, raceFixture)
	if err := Apply(options, autoParams()); err != nil {
		t.Fatal(err)
	}
	servers := map[string]string{}
	for _, server := range options.DNS.Servers {
		if dialer, ok := server.Options.(option.DialerOptionsWrapper); ok {
			servers[server.Tag] = dialer.TakeDialerOptions().Detour
		}
	}
	for _, tag := range []string{"dns-remote", "dns-remote-1"} {
		if servers[tag] != "proxy" || servers[tag+"-whitelist"] != "proxy-whitelist" {
			t.Fatalf("%s: %v", tag, servers)
		}
	}
	var evaluated []string
	for _, rule := range rulesJSON(t, options.DNS.Rules) {
		if rule["action"] == "evaluate" && rule["clash_mode"] == ModeWhitelist {
			evaluated = append(evaluated, rule["server"].(string))
		}
	}
	if !slices.Equal(evaluated, []string{"dns-remote-whitelist", "dns-remote-1-whitelist"}) {
		t.Fatalf("the race of the whitelist DNS queries %v", evaluated)
	}
}

// A server that already has the copy's tag but goes elsewhere is not taken for the copy: that remote DNS server stays.
func TestATakenDNSTagIsNotTheCopy(t *testing.T) {
	options := withAuto(t, raceFixture)
	index := slices.IndexFunc(options.DNS.Servers, func(server option.DNSServerOptions) bool { return server.Tag == "dns-remote" })
	direct, ok := dialingThrough(options.DNS.Servers[index], "proxy", "")
	if !ok {
		t.Fatal("dns-remote does not dial through the proxy")
	}
	direct.Tag = "dns-remote-whitelist"
	options.DNS.Servers = append(options.DNS.Servers, direct)
	if err := Apply(options, autoParams()); err != nil {
		t.Fatal(err)
	}
	var evaluated []string
	for _, rule := range rulesJSON(t, options.DNS.Rules) {
		if rule["action"] == "evaluate" && rule["clash_mode"] == ModeWhitelist {
			evaluated = append(evaluated, rule["server"].(string))
		}
	}
	if !slices.Equal(evaluated, []string{"dns-remote", "dns-remote-1-whitelist"}) {
		t.Fatalf("the race of the whitelist DNS queries %v", evaluated)
	}
}

// Where the copy cannot stand in for «Авто», the whitelist rules route through the proxy as before.
func TestNoCopyWhereItCannotStandInForAuto(t *testing.T) {
	for name, c := range map[string]struct {
		params Params
		edit   func(*option.Options)
	}{
		"no managed «Авто»": {desktopParams(), func(*option.Options) {}},
		// An exit or a chain in front of «Авто»: the copy would bypass it.
		"«Авто» behind the proxy": {change(autoParams(), func(p *Params) { p.AutoSelector = "chain-selector" }), func(o *option.Options) {
			outbound(o, "proxy").Tag = "chain-selector"
			o.Outbounds = append(o.Outbounds, option.Outbound{Type: C.TypeDirect, Tag: "proxy", Options: &option.DirectOutboundOptions{}})
		}},
		"no tiers": {autoParams(), func(o *option.Options) {
			selector := outbound(o, "proxy").Options.(*option.AutoSelectorOutboundOptions)
			selector.Strategy, selector.Tiers = "", nil
		}},
		"no server for whitelists": {autoParams(), func(o *option.Options) {
			selector := outbound(o, "proxy").Options.(*option.AutoSelectorOutboundOptions)
			selector.Tiers = [][]string{{"ordinary-1", "ordinary-2"}, {"wl-1", "wl-2"}}
		}},
		"the tag taken": {autoParams(), func(o *option.Options) {
			o.Outbounds = append(o.Outbounds, option.Outbound{Type: C.TypeDirect, Tag: "proxy-whitelist", Options: &option.DirectOutboundOptions{}})
		}},
	} {
		t.Run(name, func(t *testing.T) {
			options := withAuto(t, fixture)
			c.edit(options)
			outbounds, servers := len(options.Outbounds), len(options.DNS.Servers)
			if err := Apply(options, c.params); err != nil {
				t.Fatal(err)
			}
			if WhitelistSelectorOf(options, c.params) != "" || len(options.Outbounds) != outbounds || len(options.DNS.Servers) != servers {
				t.Fatalf("a copy was added: %d outbounds, %d DNS servers", len(options.Outbounds)-outbounds, len(options.DNS.Servers)-servers)
			}
			if catchAll := rulesJSON(t, options.Route.Rules)[fixtureRouteIndex+1]; catchAll["outbound"] != "proxy" {
				t.Fatalf("the whitelist catch-all: %v", catchAll)
			}
		})
	}
}

func change[T any](v T, edit func(*T)) T {
	edit(&v)
	return v
}

// A running core with the copy, its «Авто» run as the desktop builds it, in the whitelist mode from the start: the
// copy picks a server for whitelists before any check, while «Авто» starts on an ordinary one, which here does not
// answer. Connections of the whitelist rules go through the copy at once.
//
// No check answers while the test looks: the first check of «Авто» finds the servers for whitelists alive and moves it
// there, its last tier, as it should, and that check must not race the test. The probe server holds every check, and
// neither a check's timeout nor the watch of the selected server ends the hold while the test runs.
func TestCopyCarriesTheWhitelistRulesFromTheStart(t *testing.T) {
	probe := heldProbeServer(t)
	dead := freePort(t)
	dir := boxDir(t)
	content, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	mixedPort := freePort(t)
	var (
		applyErr error
		rules    []option.Rule
	)
	box, cancel, err := boxmain.Create(content, nil, func(options *option.Options) {
		selector := autoSelector()
		selector.URL = probe
		selector.Timeout = selector.Interval
		selector.WatchInterval = selector.Interval
		selector.Warm = nil
		selector.RestoreSelected = new(false)
		options.Outbounds = []option.Outbound{{Type: C.TypeAutoSelector, Tag: "proxy", Options: selector}}
		for _, member := range []string{"ordinary-1", "ordinary-2"} {
			// Nothing listens there: an ordinary server that whitelists closed.
			options.Outbounds = append(options.Outbounds, option.Outbound{Type: C.TypeSOCKS, Tag: member, Options: &option.SOCKSOutboundOptions{
				ServerOptions: option.ServerOptions{Server: "127.0.0.1", ServerPort: dead},
			}})
		}
		for _, member := range []string{"wl-1", "wl-2", "direct"} {
			options.Outbounds = append(options.Outbounds, option.Outbound{Type: C.TypeDirect, Tag: member, Options: &option.DirectOutboundOptions{}})
		}
		p := autoParams()
		p.InitialMode = ModeWhitelist
		if applyErr = Apply(options, p); applyErr != nil {
			return
		}
		for i := range options.Inbounds {
			switch typed := options.Inbounds[i].Options.(type) {
			case *option.HTTPMixedInboundOptions:
				typed.ListenPort = mixedPort
			case *option.DirectInboundOptions:
				typed.ListenPort = 0
			}
		}
		options.Experimental.CacheFile.Path = filepath.Join(dir, "cache.db")
		options.Log = &option.LogOptions{Level: "info", Output: filepath.Join(dir, "box.log"), DisableColor: true}
		rules = options.Route.Rules
	})
	if box != nil {
		t.Cleanup(func() { box.CloseWithTimeout(cancel, 5*time.Second, t.Log, true) })
	}
	if applyErr != nil {
		t.Fatal(applyErr)
	}
	skipWithoutClashAPI(t, err)
	if err != nil {
		t.Fatal(err)
	}
	s := &started{box: box, rules: rules}
	if mode := s.mode(t); mode != ModeWhitelist {
		t.Fatalf("started in %q", mode)
	}
	selected := func(tag string) string {
		outbounds := service.FromContext[adapter.OutboundManager](box.Context())
		selector, _ := outbounds.Outbound(tag)
		return selector.(group.AutoSelectorGroup).Status().Selected
	}
	if got := selected("proxy-whitelist"); got != "wl-1" {
		t.Fatalf("the copy of «Авто» starts on %q, not on the server for whitelists", got)
	}
	if got := selected("proxy"); got != "ordinary-1" {
		t.Fatalf("«Авто» starts on %q", got)
	}
	// The first connection of the whitelist rules answers through the copy, on a server for whitelists. Through «Авто»
	// it would answer too, after its dial to the dead server failed over, so the route is checked as well.
	_, port, _ := net.SplitHostPort(echoServer(t))
	echo := net.JoinHostPort("localhost", port)
	if route := s.route(t, echo); route != "proxy-whitelist" {
		t.Fatalf("the whitelist rules route %s through %q", echo, route)
	}
	if !alive(dialThrough(t, "127.0.0.1:"+strconv.Itoa(int(mixedPort)), echo)) {
		t.Fatal("no echo through the whitelist rules")
	}
	if got, start := selected("proxy-whitelist"), selected("proxy"); got != "wl-1" || start != "ordinary-1" {
		t.Fatalf("after the connection the copy is on %q and «Авто» on %q", got, start)
	}
}

// heldProbeServer takes the selectors' checks and answers none of them until the test ends.
func heldProbeServer(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	held := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-held:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusNoContent)
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Shutdown(context.Background()) })
	// Cleanups run last first: the checks are let go before the server waits for them to finish.
	t.Cleanup(func() { close(held) })
	return "http://" + listener.Addr().String() + "/generate_204"
}
