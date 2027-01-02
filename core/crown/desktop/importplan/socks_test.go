package importplan

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/launchplan"
	"ThroneCore/crown/subscription"
)

const (
	westDocumentation = "socks://192.0.2.21:1081#West"
	westNamed         = "socks://west.example.test:1081#West"
)

func TestLocalSOCKSProjection(t *testing.T) {
	const host = "west.example.test"
	token := base64.StdEncoding.EncodeToString([]byte("user:synthetic:pair"))
	settings := launchplan.Settings{LocalPort: 2080}
	for i, tc := range []struct {
		raw  string
		want launchplan.SOCKSServer
	}{
		{westNamed, launchplan.SOCKSServer{Host: host, Port: 1081}},
		// Qt treats positive uot values as a switch and leaves the UoT version unset.
		{"socks://west.example.test?uot=1#West", launchplan.SOCKSServer{Host: host, Port: 1080, UDPOverTCP: true}},
		{"socks://west.example.test?version=4a&uot=2#West", launchplan.SOCKSServer{Host: host, Port: 1080, Version: "4a", UDPOverTCP: true}},
		{"socks4://user@west.example.test#West", launchplan.SOCKSServer{Host: host, Port: 1080, Version: "4", Username: "user"}},
		{"socks4a://west.example.test:1081#West", launchplan.SOCKSServer{Host: host, Port: 1081, Version: "4a"}},
		{"socks5://west.example.test?version=4a#West", launchplan.SOCKSServer{Host: host, Port: 1080, Version: "4a"}},
		{"socks4://us%40er:syn%3Athetic+pair@west.example.test?version=5#West", launchplan.SOCKSServer{Host: host, Port: 1080, Username: "us@er", Password: "syn:thetic+pair"}},
		{"socks5://" + token + ":@west.example.test#West", launchplan.SOCKSServer{Host: host, Port: 1080, Username: "user", Password: "synthetic:pair"}},
		{"socks5://user:@west.example.test#West", launchplan.SOCKSServer{Host: host, Port: 1080, Username: "user"}},
		{"socks5://" + token + ":real@west.example.test#West", launchplan.SOCKSServer{Host: host, Port: 1080, Username: token, Password: "real"}},
		{`{"type":"socks","tag":"West","server":"west.example.test","server_port":1081,"network":"udp"}`, launchplan.SOCKSServer{Host: host, Port: 1081, Network: "udp"}},
		{"proxies:\n - {name: West, type: socks5, server: west.example.test, port: 1081, udp: false}", launchplan.SOCKSServer{Host: host, Port: 1081, Network: "tcp"}},
	} {
		p := Classify(tc.raw, subscription.SourceText)
		if p.Kind != subscription.PlanServers || len(p.Entries) != 1 || Unavailable(p) != 0 || p.Entries[0].Name != "West" {
			t.Fatalf("case %d: missing local server", i)
		}
		e := p.Entries[0]
		want, err := launchplan.Plan(tc.want, settings)
		if err != nil {
			t.Fatalf("case %d: invalid test fixture", i)
		}
		got, err := e.Plan(settings)
		if err != nil || !bytes.Equal(got, want) || !e.Check().Available() {
			t.Errorf("case %d: link changed the requested plan", i)
		}
		kind, raw, ok := catalog.ImportedOutbound(e)
		rows := subscription.ParseBody([]byte(raw))
		if !ok || kind != "socks" || len(rows) != 1 || rows[0].Name != e.Name || rows[0].Check() != e.Check() {
			t.Fatalf("case %d: projection changed the server", i)
		}
	}
}

func TestLocalSOCKSStorageOnly(t *testing.T) {
	for i, tc := range []struct {
		raw, reason string
	}{
		{westDocumentation, subscription.ReasonUnroutable},
		{"socks://localhost:1081", subscription.ReasonPlaceholder},
		{"socks4://user:synthetic@west.example.test", subscription.ReasonOption},
		{"socks5://:synthetic@west.example.test", subscription.ReasonOption},
		{"socks://west.example.test?gateway=1", subscription.ReasonOption},
		{"socks://west.example.test?network=tcp", subscription.ReasonOption},
		{"socks://west.example.test?version=4&version=5", subscription.ReasonOption},
		{"socks4://dTpw:@west.example.test", subscription.ReasonOption},
	} {
		p := Classify(tc.raw+"\r\n"+westNamed, subscription.SourceDrop)
		if p.Kind != subscription.PlanServers || len(p.Entries) != 2 || Unavailable(p) != 1 || !p.Entries[1].Check().Available() {
			t.Errorf("case %d: wrong disclosure for mixed input", i)
			continue
		}
		e := p.Entries[0]
		if e.Check().Reason != tc.reason {
			t.Errorf("case %d: unexpected availability", i)
		}
		if _, err := e.Plan(launchplan.Settings{LocalPort: 2080}); err == nil {
			t.Errorf("case %d: blocked link produced a plan", i)
		}
		if kind, raw, ok := catalog.ImportedOutbound(e); ok || kind != "unavailable" || strings.Contains(raw, "synthetic") {
			t.Errorf("case %d: unsafe projection", i)
		}
	}
}

func TestLocalSOCKSInvalidNativeUoTVersion(t *testing.T) {
	const raw = `{"outbounds":[
		{"type":"socks","tag":"East","server":"east.example.test","server_port":1080,"udp_over_tcp":{"enabled":true,"version":3}},
		{"type":"socks","tag":"West","server":"west.example.test","server_port":1081,"udp_over_tcp":{"enabled":true,"version":2}}
	]}`
	p := Classify(raw, subscription.SourceDrop)
	if p.Kind != subscription.PlanServers || len(p.Entries) != 2 || Unavailable(p) != 1 || !p.Entries[1].Check().Available() {
		t.Fatal("invalid UoT version affected the valid server")
	}
	e := p.Entries[0]
	if e.Check().Reason != subscription.ReasonOption || e.Detail != "udp_over_tcp.version" {
		t.Fatal("invalid UoT version was not identified")
	}
	if _, err := e.Plan(launchplan.Settings{LocalPort: 2080}); err == nil {
		t.Fatal("invalid UoT version produced a plan")
	}
	if kind, _, ok := catalog.ImportedOutbound(e); ok || kind != "unavailable" {
		t.Fatal("invalid UoT version reached the catalog as a runnable server")
	}
}

func TestLocalSOCKSNormalization(t *testing.T) {
	const authority = "dTpw:@west.example.test"
	const tail = "?version=5&%75ot=%30%32&gateway=0#West%20%26%20East"
	p := Classify("socks5://"+authority+tail, subscription.SourceQR)
	if len(p.Entries) != 1 || Unavailable(p) != 0 || p.Entries[0].Raw != "socks5://dTpw@west.example.test?version=5&%75ot=1&gateway=0#West%20%26%20East" {
		t.Fatal("lost authority, options or fragment")
	}
	e := p.Entries[0]
	server, err := e.LaunchServer()
	if err != nil {
		t.Fatal(err)
	}
	s, ok := server.(launchplan.SOCKSServer)
	if !ok || !s.UDPOverTCP || s.UoTVersion != 0 {
		t.Fatal("expected UoT enabled without an explicit version")
	}
	if kind, _, ok := catalog.ImportedOutbound(e); !ok || kind != "socks" {
		t.Fatal("normalized SOCKS link did not reach the catalog")
	}
	for i, raw := range []string{westDocumentation, "socks://" + authority + "?uot=2&gateway=1", "socks://" + authority + "?uot=2&uot=0"} {
		p := Classify(raw, subscription.SourceFile)
		if len(p.Entries) != 1 || p.Entries[0].Raw != raw || Unavailable(p) != 1 {
			t.Errorf("case %d: changed a previously blocked link", i)
		}
	}
	invalid := strings.ReplaceAll(base64.StdEncoding.EncodeToString([]byte("user:\xff")), "/", "%2F")
	p = Classify(westNamed+"\n"+"socks://"+invalid+":@west.example.test", subscription.SourceText)
	if p.Kind != subscription.PlanRejected || p.Reason != subscription.ReasonMalformed || len(p.Entries) != 0 {
		t.Fatal("malformed credentials did not reject the whole input")
	}
}
