package launchplan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"ThroneCore/internal/boxmain"

	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"
)

// The stand of script/crown/test-subscription.py: aes-128-gcm, a password new on each run, ports from 18400, the
// server on the machine's own network address. The values here are made up (TEST-NET-1).
const (
	standHost     = "192.0.2.10"
	standPort     = 18400
	standMethod   = "aes-128-gcm"
	standPassword = "made-up-password_1"
	localPort     = 12080
)

func standPlan(t *testing.T) []byte {
	t.Helper()
	plan, err := Shadowsocks(standHost, standPort, standMethod, standPassword, localPort)
	if err != nil {
		t.Fatalf("the stand server was refused: %v", err)
	}
	return plan
}

// The core's own parser, as CheckConfig and Start read the plan.
func parse(t *testing.T, plan []byte) option.Options {
	t.Helper()
	options, err := sjson.UnmarshalExtendedContext[option.Options](include.Context(context.Background()), plan)
	if err != nil {
		t.Fatalf("sing-box does not read the plan: %v\n%s", err, plan)
	}
	return options
}

func TestStandPlanPassesCheckConfig(t *testing.T) {
	// boxmain.Check is what the CheckConfig RPC runs: it creates the box without starting it.
	if err := boxmain.Check(standPlan(t)); err != nil {
		t.Fatalf("CheckConfig refused the plan: %v", err)
	}
}

func TestStandPlanHasOnlyTheLoopbackListener(t *testing.T) {
	options := parse(t, standPlan(t))
	if len(options.Inbounds) != 1 {
		t.Fatalf("inbounds = %d, want the mixed listener only", len(options.Inbounds))
	}
	in := options.Inbounds[0]
	mixed, ok := in.Options.(*option.HTTPMixedInboundOptions)
	if in.Type != "mixed" || in.Tag != tagMixedIn || !ok {
		t.Fatalf("inbound = %s %s, want mixed %s", in.Type, in.Tag, tagMixedIn)
	}
	if mixed.Listen == nil || mixed.Listen.Build(loopbackListener).String() != "127.0.0.1" || mixed.ListenPort != localPort {
		t.Errorf("listener = %v:%d, want 127.0.0.1:%d", mixed.Listen, mixed.ListenPort, localPort)
	}
	if mixed.SetSystemProxy || len(mixed.Users) != 0 {
		t.Errorf("the listener sets the system proxy (%v) or has users (%d)", mixed.SetSystemProxy, len(mixed.Users))
	}
	if options.Endpoints != nil || options.Services != nil || options.Experimental != nil || options.NTP != nil {
		t.Errorf("the plan has sections beyond the proxy-only plan")
	}
}

func TestStandPlanHasNoWayAroundTheServer(t *testing.T) {
	options := parse(t, standPlan(t))
	if len(options.Outbounds) != 1 {
		t.Fatalf("outbounds = %d, want the selected server only (no direct, no block)", len(options.Outbounds))
	}
	out := options.Outbounds[0]
	ss, ok := out.Options.(*option.ShadowsocksOutboundOptions)
	if out.Type != "shadowsocks" || out.Tag != tagProxy || !ok {
		t.Fatalf("outbound = %s %s, want shadowsocks %s", out.Type, out.Tag, tagProxy)
	}
	if ss.Server != standHost || ss.ServerPort != standPort || ss.Method != standMethod || ss.Password != standPassword {
		t.Errorf("server = %s:%d %s, want the stand's", ss.Server, ss.ServerPort, ss.Method)
	}
	if ss.Detour != "" || ss.Plugin != "" || ss.Multiplex != nil || ss.UDPOverTCP != nil {
		t.Errorf("the server has a detour, plugin, multiplex or UoT the input did not ask for")
	}
	route := options.Route
	if route == nil || route.Final != tagProxy || len(route.Rules) != 0 || len(route.RuleSet) != 0 {
		t.Fatalf("route = %+v, want final %s and no rules", route, tagProxy)
	}
	if route.AutoDetectInterface || route.DefaultInterface != "" {
		t.Errorf("the route binds an interface; that is the TUN adapter's part")
	}
}

func TestStandPlanResolvesOnlyTheServerName(t *testing.T) {
	options := parse(t, standPlan(t))
	dns := options.DNS
	if dns == nil || len(dns.Servers) != 1 || dns.Servers[0].Type != "local" || dns.Servers[0].Tag != tagDNS || dns.Final != tagDNS {
		t.Fatalf("dns = %+v, want one local resolver %s", dns, tagDNS)
	}
	if len(dns.Rules) != 0 {
		t.Errorf("dns has rules")
	}
	resolver := options.Route.DefaultDomainResolver
	if resolver == nil || resolver.Server != tagDNS {
		t.Errorf("default_domain_resolver = %+v, want %s", resolver, tagDNS)
	}
}

func TestHostNamePlanPassesCheckConfig(t *testing.T) {
	plan, err := Shadowsocks("ss.example.net.", 443, "2022-blake3-aes-128-gcm", "AAAAAAAAAAAAAAAAAAAAAA==", 2080)
	if err != nil {
		t.Fatal(err)
	}
	if err := boxmain.Check(plan); err != nil {
		t.Fatalf("CheckConfig refused the plan: %v", err)
	}
}

func TestEveryQtMethodPassesCheckConfig(t *testing.T) {
	for _, method := range ShadowsocksMethods {
		password := "secret"
		switch method {
		case "2022-blake3-aes-128-gcm":
			password = "AAAAAAAAAAAAAAAAAAAAAA==:AQEBAQEBAQEBAQEBAQEBAQ=="
		case "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305":
			password = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
		case "none":
			password = ""
		}
		plan, err := Shadowsocks("2001:db8::1", 8388, method, password, 2080)
		if err != nil {
			t.Errorf("%s: %v", method, err)
			continue
		}
		if err := boxmain.Check(plan); err != nil {
			t.Errorf("%s: CheckConfig refused the plan: %v", method, err)
		}
	}
}

func TestPlanIsTheSameForTheSameInput(t *testing.T) {
	first, second := standPlan(t), standPlan(t)
	if !bytes.Equal(first, second) {
		t.Fatalf("two plans differ:\n%s\n%s", first, second)
	}
}

// The JSON Qt's generator gives for the same server in «Только прокси», reduced to what this plan sets: tags,
// listener and the outbound of shadowsocks::Build. Qt adds its own sections (log level from the settings, NTP,
// certificate store, cache file, stats service) that the parent adds or drops on purpose: see launchplan.md.
func TestOutboundAndListenerMatchQt(t *testing.T) {
	var plan map[string]any
	if err := json.Unmarshal(standPlan(t), &plan); err != nil {
		t.Fatal(err)
	}
	wantOutbound := map[string]any{
		"type": "shadowsocks", "tag": "proxy", "server": standHost, "server_port": float64(standPort),
		"method": standMethod, "password": standPassword,
	}
	wantInbound := map[string]any{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": float64(localPort)}
	if got := plan["outbounds"].([]any)[0]; !reflect.DeepEqual(got, wantOutbound) {
		t.Errorf("outbound = %v, want %v", got, wantOutbound)
	}
	if got := plan["inbounds"].([]any)[0]; !reflect.DeepEqual(got, wantInbound) {
		t.Errorf("inbound = %v, want %v", got, wantInbound)
	}
	if got := plan["route"].(map[string]any)["final"]; got != "proxy" {
		t.Errorf("final = %v, want proxy", got)
	}
}

func TestPasswordKeepsItsCharacters(t *testing.T) {
	const password = `a<b>&c"d\e é`
	plan, err := Shadowsocks(standHost, standPort, standMethod, password, localPort)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(plan, []byte(`a<b>&c\"d\\e é`)) {
		t.Errorf("the password was escaped beyond JSON: %s", plan)
	}
	ss := parse(t, plan).Outbounds[0].Options.(*option.ShadowsocksOutboundOptions)
	if ss.Password != password {
		t.Errorf("password = %q, want %q", ss.Password, password)
	}
}

// shadowsocksMethodName of the Qt parser.
func TestMethodNamesAsQtNormalizesThem(t *testing.T) {
	cases := map[string]string{
		"AES-128-GCM":             "aes-128-gcm",
		" aes-256-gcm ":           "aes-256-gcm",
		"chacha20-poly1305":       "chacha20-ietf-poly1305",
		"XChaCha20-Poly1305":      "xchacha20-ietf-poly1305",
		"chacha20-ietf-poly1305":  "chacha20-ietf-poly1305",
		"2022-BLAKE3-AES-128-GCM": "2022-blake3-aes-128-gcm",
	}
	for in, want := range cases {
		if got := NormalizeShadowsocksMethod(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
	plan, err := Shadowsocks(standHost, standPort, "AES-128-GCM", standPassword, localPort)
	if err != nil {
		t.Fatal(err)
	}
	if ss := parse(t, plan).Outbounds[0].Options.(*option.ShadowsocksOutboundOptions); ss.Method != "aes-128-gcm" {
		t.Errorf("method = %q, want aes-128-gcm", ss.Method)
	}
}

func TestRefusals(t *testing.T) {
	key16, key32 := "AAAAAAAAAAAAAAAAAAAAAA==", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	cases := []struct {
		name             string
		host             string
		port             uint16
		method, password string
		local            uint16
		code             Code
	}{
		{"no host", "", 1, standMethod, "x", 2080, CodeHost},
		{"spaces only", "  ", 1, standMethod, "x", 2080, CodeHost},
		{"unspecified v4", "0.0.0.0", 1, standMethod, "x", 2080, CodeHost},
		{"unspecified v6", "::", 1, standMethod, "x", 2080, CodeHost},
		{"zone", "fe80::1%eth0", 1, standMethod, "x", 2080, CodeHost},
		{"brackets", "[2001:db8::1]", 1, standMethod, "x", 2080, CodeHost},
		{"host with port", "example.net:443", 1, standMethod, "x", 2080, CodeHost},
		{"control character", "exa\nmple.net", 1, standMethod, "x", 2080, CodeHost},
		{"url", "http://example.net", 1, standMethod, "x", 2080, CodeHost},
		{"empty label", "a..b", 1, standMethod, "x", 2080, CodeHost},
		{"hyphen edge", "-a.net", 1, standMethod, "x", 2080, CodeHost},
		{"long label", strings.Repeat("a", 64) + ".net", 1, standMethod, "x", 2080, CodeHost},
		{"unicode", "пример.рф", 1, standMethod, "x", 2080, CodeHost},
		{"no port", standHost, 0, standMethod, "x", 2080, CodePort},
		{"no local port", standHost, 1, standMethod, "x", 0, CodeLocalPort},
		{"own listener", "127.0.0.1", 2080, standMethod, "x", 2080, CodeLoop},
		{"own listener by name", "LocalHost.", 2080, standMethod, "x", 2080, CodeLoop},
		{"own listener mapped", "::ffff:127.0.0.1", 2080, standMethod, "x", 2080, CodeLoop},
		{"no method", standHost, 1, " ", "x", 2080, CodeMethod},
		{"unknown method", standHost, 1, "aes-128-ocb", "x", 2080, CodeMethod},
		{"plugin in method", standHost, 1, "aes-128-gcm;obfs", "x", 2080, CodeMethod},
		{"no password", standHost, 1, standMethod, "", 2080, CodePassword},
		{"long password", standHost, 1, standMethod, strings.Repeat("x", maxSecret+1), 2080, CodePassword},
		{"2022 short key", standHost, 1, "2022-blake3-aes-128-gcm", key32, 2080, CodePassword},
		{"2022 long key", standHost, 1, "2022-blake3-aes-256-gcm", key16, 2080, CodePassword},
		{"2022 not base64", standHost, 1, "2022-blake3-aes-128-gcm", "plain-password", 2080, CodePassword},
		{"2022 url alphabet", standHost, 1, "2022-blake3-aes-128-gcm", "____________________w==", 2080, CodePassword},
		{"2022 no padding", standHost, 1, "2022-blake3-aes-128-gcm", strings.TrimRight(key16, "="), 2080, CodePassword},
		{"2022 line break", standHost, 1, "2022-blake3-aes-256-gcm", key32[:20] + "\n" + key32[20:], 2080, CodePassword},
		{"2022 empty item", standHost, 1, "2022-blake3-aes-128-gcm", key16 + ":", 2080, CodePassword},
		{"2022 chacha two keys", standHost, 1, "2022-blake3-chacha20-poly1305", key32 + ":" + key32, 2080, CodePassword},
	}
	for _, c := range cases {
		plan, err := Shadowsocks(c.host, c.port, c.method, c.password, c.local)
		var refused *Error
		if !errors.As(err, &refused) || refused.Code != c.code {
			t.Errorf("%s: err = %v, want code %s", c.name, err, c.code)
		}
		if plan != nil {
			t.Errorf("%s: a refused plan still has a configuration", c.name)
		}
	}
}

func TestAcceptedEdges(t *testing.T) {
	cases := []struct {
		name             string
		host             string
		port             uint16
		method, password string
		local            uint16
	}{
		{"loopback server on another port", "127.0.0.1", 18400, standMethod, "x", 2080},
		{"trimmed host", "  192.0.2.1 ", 1, standMethod, "x", 2080},
		{"underscore label", "ss_1.example.net", 1, standMethod, "x", 2080},
		{"punycode", "xn--e1afmkfd.xn--p1ai", 1, standMethod, "x", 2080},
		{"none without password", standHost, 1, "none", "", 2080},
		{"2022 two aes keys", standHost, 1, "2022-blake3-aes-256-gcm", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=", 2080},
	}
	for _, c := range cases {
		plan, err := Shadowsocks(c.host, c.port, c.method, c.password, c.local)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if err := boxmain.Check(plan); err != nil {
			t.Errorf("%s: CheckConfig refused the plan: %v", c.name, err)
		}
	}
}

// A control for the tests above: the same check refuses a plan whose outbound the core cannot build.
func TestCheckConfigRefusesABrokenPlan(t *testing.T) {
	broken := proxyOnlyConfig([]any{outbound{Type: "shadowsocks", Tag: tagProxy, Server: standHost, ServerPort: standPort, Method: "bogus", Password: "x"}}, nil, localPort)
	plan, err := broken.marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := boxmain.Check(plan); err == nil {
		t.Fatal("CheckConfig accepted an unknown method")
	}
	broken = proxyOnlyConfig([]any{outbound{Type: "shadowsocks", Tag: tagProxy, Server: standHost, ServerPort: standPort, Method: standMethod, Password: standPassword}}, nil, localPort)
	broken.Route.Final = "direct"
	if plan, err = broken.marshal(); err != nil {
		t.Fatal(err)
	}
	if err := boxmain.Check(plan); err == nil {
		t.Fatal("CheckConfig accepted a final outbound that the plan does not have")
	}
}

// log_level defaults to "info" in Qt (SettingsValues.h); the core reads it as its own level.
func TestLogLevelIsQtsDefault(t *testing.T) {
	options := parse(t, standPlan(t))
	if options.Log == nil || options.Log.Level != "info" || options.Log.Disabled {
		t.Errorf("log = %+v, want level info", options.Log)
	}
}
