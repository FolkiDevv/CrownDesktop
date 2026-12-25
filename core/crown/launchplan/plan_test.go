package launchplan

import (
	"strings"
	"testing"

	"ThroneCore/internal/boxmain"

	"github.com/sagernet/sing-box/option"
)

// checkConfig runs boxmain.Check, the code of the CheckConfig RPC. A feature the test binary was built without (uTLS
// needs with_utls, which CI does not pass) leaves the core parser as the check; the full tags of script/build_go.sh
// check it all.
func checkConfig(t *testing.T, plan []byte) {
	t.Helper()
	err := boxmain.Check(plan)
	if err != nil && strings.Contains(err.Error(), "not included in this build") {
		t.Logf("CheckConfig needs a build tag: %v", err)
		return
	}
	if err != nil {
		t.Fatalf("CheckConfig refused the plan: %v\n%s", err, plan)
	}
}

// checkedPlan builds the plan, runs it through boxmain.Check (the CheckConfig RPC) and the core's parser, and checks
// what holds for every server: the server is the only outbound and the final, the listener is the loopback one.
func checkedPlan(t *testing.T, server Server) option.Outbound {
	t.Helper()
	plan, err := ProxyOnly(server, localPort)
	if err != nil {
		t.Fatalf("%s was refused: %v", server.TypeID(), err)
	}
	checkConfig(t, plan)
	again, err := ProxyOnly(server, localPort)
	if err != nil || string(again) != string(plan) {
		t.Fatalf("the same input gave another plan")
	}
	options := parse(t, plan)
	if len(options.Outbounds) != 1 || options.Outbounds[0].Tag != tagProxy {
		t.Fatalf("outbounds = %+v, want the selected server only", options.Outbounds)
	}
	if options.Route == nil || options.Route.Final != tagProxy || len(options.Route.Rules) != 0 {
		t.Fatalf("route = %+v, want final %s and no rules", options.Route, tagProxy)
	}
	if len(options.Inbounds) != 1 || options.Inbounds[0].Type != "mixed" || len(options.Endpoints) != 0 {
		t.Fatalf("the plan has listeners or endpoints beyond the mixed one")
	}
	if options.Experimental != nil {
		t.Fatalf("the plan has experimental options without Settings.Stats")
	}
	return options.Outbounds[0]
}

type refusal struct {
	name   string
	server Server
	code   Code
	field  string
}

func checkRefusals(t *testing.T, cases []refusal) {
	t.Helper()
	for _, c := range cases {
		plan, err := ProxyOnly(c.server, localPort)
		if plan != nil {
			t.Errorf("%s: a refused plan still returned %d bytes", c.name, len(plan))
		}
		refused, ok := err.(*Error)
		if !ok {
			t.Errorf("%s: err = %v, want an Error %s", c.name, err, c.code)
			continue
		}
		if refused.Code != c.code || c.field != "" && refused.Field != c.field {
			t.Errorf("%s: %s (%s), want %s (%s): %s", c.name, refused.Code, refused.Field, c.code, c.field, refused.Message)
		}
	}
}

// The SOCKS server of the dependencies input of #296 (experiments/qt-296/fixtures.py).
var goldenSOCKS = SOCKSServer{Host: "203.0.113.12", Port: 1081}

func TestSOCKSPlans(t *testing.T) {
	out := checkedPlan(t, goldenSOCKS)
	socks, ok := out.Options.(*option.SOCKSOutboundOptions)
	if out.Type != "socks" || !ok || socks.Server != "203.0.113.12" || socks.ServerPort != 1081 {
		t.Fatalf("outbound = %s %+v, want the golden SOCKS server", out.Type, out.Options)
	}
	if socks.Version != "" || socks.Username != "" || socks.UDPOverTCP != nil || socks.Network != "" {
		t.Errorf("the plan sets options the input did not ask for: %+v", socks)
	}

	for _, server := range []SOCKSServer{
		{Host: "socks.example.net", Port: 1080, Version: "5", Username: "user", Password: "p@ss:<&>", Network: "tcp"},
		{Host: "192.0.2.1", Port: 1080, Version: "4a", Username: "user"},
		{Host: "192.0.2.1", Port: 1080, Version: "4"},
		{Host: "2001:db8::1", Port: 1080, UDPOverTCP: true},
		{Host: "192.0.2.1", Port: 1080, UDPOverTCP: true, UoTVersion: 1, Network: "udp"},
	} {
		out := checkedPlan(t, server)
		socks := out.Options.(*option.SOCKSOutboundOptions)
		if socks.Username != server.Username || socks.Password != server.Password {
			t.Errorf("%+v: credentials changed on the way", server)
		}
		if want := strings.TrimPrefix(server.Version, "5"); socks.Version != want {
			t.Errorf("%+v: version %q, want %q", server, socks.Version, want)
		}
		if server.UDPOverTCP != (socks.UDPOverTCP != nil && socks.UDPOverTCP.Enabled) {
			t.Errorf("%+v: UDP over TCP lost", server)
		}
		if server.UoTVersion != 0 && int(socks.UDPOverTCP.Version) != server.UoTVersion {
			t.Errorf("%+v: UoT version %d", server, socks.UDPOverTCP.Version)
		}
	}
}

func TestSOCKSRefusals(t *testing.T) {
	ok := goldenSOCKS
	with := func(change func(*SOCKSServer)) SOCKSServer { s := ok; change(&s); return s }
	checkRefusals(t, []refusal{
		{"no host", with(func(s *SOCKSServer) { s.Host = "" }), CodeHost, "server"},
		{"no port", with(func(s *SOCKSServer) { s.Port = 0 }), CodePort, "server_port"},
		{"own listener", with(func(s *SOCKSServer) { s.Host, s.Port = "127.0.0.1", localPort }), CodeLoop, "server"},
		{"version 6", with(func(s *SOCKSServer) { s.Version = "6" }), CodeOption, "version"},
		{"SOCKS4 password", with(func(s *SOCKSServer) { s.Version, s.Username, s.Password = "4", "u", "p" }), CodeConflict, "password"},
		{"password alone", with(func(s *SOCKSServer) { s.Password = "p" }), CodeConflict, "password"},
		{"network quic", with(func(s *SOCKSServer) { s.Network = "quic" }), CodeOption, "network"},
		{"UoT version 3", with(func(s *SOCKSServer) { s.UDPOverTCP, s.UoTVersion = true, 3 }), CodeOption, "udp_over_tcp.version"},
		{"UoT version alone", with(func(s *SOCKSServer) { s.UoTVersion = 2 }), CodeConflict, "udp_over_tcp.version"},
		{"UoT over tcp only", with(func(s *SOCKSServer) { s.UDPOverTCP, s.Network = true, "tcp" }), CodeConflict, "udp_over_tcp"},
		{"long password", with(func(s *SOCKSServer) { s.Username, s.Password = "u", strings.Repeat("p", maxSecret+1) }), CodePassword, "password"},
	})
}

func TestHTTPPlans(t *testing.T) {
	out := checkedPlan(t, HTTPServer{Host: "192.0.2.2", Port: 8080})
	plain := out.Options.(*option.HTTPOutboundOptions)
	if out.Type != "http" || plain.TLS != nil || plain.Path != "" || len(plain.Headers) != 0 {
		t.Fatalf("plain http = %+v, want no TLS, path or headers", plain)
	}

	server := HTTPServer{Host: "proxy.example.net", Port: 443, Username: "user", Password: "secret",
		Path: "/connect", Headers: map[string]string{"X-Token": "abc", "User-Agent": "curl/8"},
		TLS: &TLS{ServerName: "cdn.example.net", ALPN: []string{"h2", "http/1.1"}, MinVersion: "1.2", Fingerprint: "Firefox"}}
	out = checkedPlan(t, server)
	https := out.Options.(*option.HTTPOutboundOptions)
	tls := https.TLS
	if tls == nil || !tls.Enabled || tls.ServerName != "cdn.example.net" || tls.MinVersion != "1.2" || len(tls.ALPN) != 2 {
		t.Fatalf("tls = %+v, want the input's", tls)
	}
	if tls.UTLS == nil || !tls.UTLS.Enabled || tls.UTLS.Fingerprint != "firefox" {
		t.Errorf("utls = %+v, want firefox", tls.UTLS)
	}
	if https.Path != "/connect" || len(https.Headers) != 2 || https.Username != "user" {
		t.Errorf("http options lost on the way: %+v", https)
	}
}

func TestHTTPAndTLSRefusals(t *testing.T) {
	ok := HTTPServer{Host: "192.0.2.2", Port: 443, TLS: &TLS{}}
	with := func(change func(*HTTPServer)) HTTPServer { s := ok; tls := *ok.TLS; s.TLS = &tls; change(&s); return s }
	checkRefusals(t, []refusal{
		{"password alone", with(func(s *HTTPServer) { s.Password = "p" }), CodeConflict, "password"},
		{"relative path", with(func(s *HTTPServer) { s.Path = "connect" }), CodeOption, "path"},
		{"path with space", with(func(s *HTTPServer) { s.Path = "/a b" }), CodeOption, "path"},
		{"header name", with(func(s *HTTPServer) { s.Headers = map[string]string{"Bad Name": "v"} }), CodeOption, "headers"},
		{"header split", with(func(s *HTTPServer) { s.Headers = map[string]string{"X": "a\r\nHost: evil"} }), CodeOption, "headers.X"},
		{"server name", with(func(s *HTTPServer) { s.TLS.ServerName = "bad name" }), CodeOption, "tls.server_name"},
		{"alpn", with(func(s *HTTPServer) { s.TLS.ALPN = []string{"h2,http/1.1"} }), CodeOption, "tls.alpn"},
		{"tls 1.4", with(func(s *HTTPServer) { s.TLS.MinVersion = "1.4" }), CodeOption, "tls.min_version"},
		{"min above max", with(func(s *HTTPServer) { s.TLS.MinVersion, s.TLS.MaxVersion = "1.3", "1.2" }), CodeConflict, "tls.min_version"},
		{"fingerprint", with(func(s *HTTPServer) { s.TLS.Fingerprint = "netscape" }), CodeOption, "tls.utls.fingerprint"},
		{"reality key", with(func(s *HTTPServer) { s.TLS.Reality = &Reality{PublicKey: "short"} }), CodeOption, "tls.reality.public_key"},
		{"reality short id", with(func(s *HTTPServer) { s.TLS.Reality = &Reality{PublicKey: realityKey, ShortID: "abc"} }), CodeOption, "tls.reality.short_id"},
		{"reality no sni", with(func(s *HTTPServer) { s.TLS.DisableSNI = true; s.TLS.Reality = &Reality{PublicKey: realityKey} }), CodeConflict, "tls.disable_sni"},
	})
}

// A made-up X25519 public key (32 bytes, URL-safe base64 without padding).
const realityKey = "jNXHt1yRo0vDuchQlIP6Z0ZvjT3KtzVI-T4E7RoLJS0"

func TestStatsAddsAClashAPIWithoutAListener(t *testing.T) {
	plan, err := Plan(goldenSOCKS, Settings{LocalPort: localPort, Stats: true})
	if err != nil {
		t.Fatal(err)
	}
	options := parse(t, plan)
	clash := options.Experimental.ClashAPI
	if clash == nil || clash.ExternalController != "" || clash.ExternalUI != "" || clash.Secret != "" {
		t.Fatalf("clash_api = %+v, want one without a controller, UI or secret", clash)
	}
	if options.Experimental.CacheFile != nil || options.Experimental.V2RayAPI != nil || len(options.Services) != 0 {
		t.Errorf("stats added a cache file, V2Ray API or service")
	}
	if !strings.HasSuffix(string(plan), `"experimental":{"clash_api":{}}}`) {
		t.Errorf("plan = %s, want the bare clash_api at the end", plan)
	}
	without, _ := ProxyOnly(goldenSOCKS, localPort)
	if strings.Contains(string(without), "experimental") {
		t.Errorf("a plan without stats has experimental options")
	}
}

func TestPlanRefusesNoServerAndNoListener(t *testing.T) {
	if _, err := Plan(nil, Settings{LocalPort: localPort}); codeOf(err) != CodeUnknownType {
		t.Errorf("nil server: %v", err)
	}
	if _, err := Plan(goldenSOCKS, Settings{}); codeOf(err) != CodeLocalPort {
		t.Errorf("no local port: %v", err)
	}
}
