package catalog

import (
	"strings"
	"testing"

	"ThroneCore/crown/subscription"
)

func TestImportedOutboundPreservesNativePlans(t *testing.T) {
	const id = "40aaad2d-3e94-4a46-801f-e4fa1f94773b"
	const common = `"tag":"DE","server":"one.example.test","server_port":444,`
	for _, spec := range []string{
		`"type":"shadowsocks","method":"aes-128-gcm","password":"trial"`,
		`"type":"http","username":"u","password":"trial"`,
		`"type":"socks","version":"5","username":"u","password":"trial"`,
		`"type":"trojan","password":"trial","tls":{"enabled":true,"server_name":"one.example.test"}`,
		`"type":"vless","uuid":"` + id + `","tls":{"enabled":true,"server_name":"one.example.test"}`,
		`"type":"vmess","uuid":"` + id + `","security":"auto","tls":{"enabled":true,"server_name":"one.example.test"}`,
	} {
		entries := subscription.ParseBody([]byte("{" + common + spec + "}"))
		if len(entries) != 1 {
			t.Fatal("missing entry")
		}
		e := entries[0]
		original := e.Check()
		kind, raw, ok := ImportedOutbound(e)
		if !ok || !original.Available() || kind != original.Type || raw != e.Raw || qtEntry([]byte(raw)).Check() != original {
			t.Errorf("projection of %q changed the plan, reason %q", e.Type, original.Reason)
		}
		e.Raw = strings.Replace(e.Raw, "one.example.test", "elsewhere.example.test", 1)
		if _, _, ok := ImportedOutbound(e); ok {
			t.Error("accepted a stale record", e.Type)
		}
	}
}

func TestImportedOutboundRefusesResolver(t *testing.T) {
	entries := subscription.ParseBody([]byte(`{"type":"shadowsocks","tag":"DE","server":"one.example.test","server_port":444,"method":"aes-128-gcm","password":"private-field","domain_resolver":"custom"}`))
	if len(entries) != 1 {
		t.Fatal("missing entry")
	}
	kind, raw, ok := ImportedOutbound(entries[0])
	if ok || kind != "unavailable" || strings.Contains(raw, "private-field") || qtEntry([]byte(raw)).Check().Available() {
		t.Fatal("lost custom resolver or exposed credentials")
	}
}
