package subscription

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"ThroneCore/crown/launchplan"
)

const testUUID = "6c2b2d3e-1f4a-4b5c-8d9e-0a1b2c3d4e5f"

// Links in the forms the Qt parser reads (3x-ui, v2rayN, subconverter, mihomo exports). Addresses are private.
func TestParseTypedLinks(t *testing.T) {
	vmessJSON := base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"VM ws","add":"10.1.0.3","port":"443","id":"` +
		strings.ToUpper(testUUID) + `","aid":"0","scy":"auto","net":"ws","type":"none","host":"cdn.test","path":"/ws?ed=2048","tls":"tls","sni":"cdn.test","alpn":"h2,http/1.1","fp":"chrome"}`))
	cases := []struct {
		link, typ, name, address string
		check                    func(t *testing.T, s launchplan.Server)
	}{
		{"socks5://user:pa%3Ass@10.1.0.1:1080#SOCKS", "socks", "SOCKS", "10.1.0.1:1080", func(t *testing.T, s launchplan.Server) {
			if v := s.(launchplan.SOCKSServer); v.Username != "user" || v.Password != "pa:ss" {
				t.Errorf("socks credentials %q", v.Username)
			}
		}},
		{"socks://" + base64.StdEncoding.EncodeToString([]byte("u:p")) + "@10.1.0.1#v2rayN", "socks", "v2rayN", "10.1.0.1:1080", func(t *testing.T, s launchplan.Server) {
			if v := s.(launchplan.SOCKSServer); v.Username != "u" || v.Password != "p" || v.Port != 1080 {
				t.Errorf("v2rayN socks: user %q port %d", v.Username, v.Port)
			}
		}},
		{"socks4a://10.1.0.1:1081", "socks", "", "10.1.0.1:1081", func(t *testing.T, s launchplan.Server) {
			if s.(launchplan.SOCKSServer).Version != "4a" {
				t.Error("version")
			}
		}},
		{"https://:token@proxy.test#HTTPS", "http", "HTTPS", "proxy.test:443", func(t *testing.T, s launchplan.Server) {
			if v := s.(launchplan.HTTPServer); v.TLS == nil || v.Username != "token" || v.Port != 443 {
				t.Errorf("https: %+v", v.TLS)
			}
		}},
		{"trojan://pass+word@10.1.0.2:443?sni=t.test&type=ws&path=%2Fws&host=t.test#Trojan%20WS", "trojan", "Trojan WS", "10.1.0.2:443", func(t *testing.T, s launchplan.Server) {
			v := s.(launchplan.TrojanServer)
			if v.Password != "pass+word" || v.TLS == nil || v.TLS.ServerName != "t.test" || v.Transport.Type != "ws" || v.Transport.Path != "/ws" || v.Transport.Headers["Host"] != "t.test" {
				t.Errorf("trojan: %+v", v.Transport)
			}
		}},
		{"trojan://pw@10.1.0.2:8443?ws=1&wspath=%2Fsc%3Fed%3D2048&sni=t.test#subconverter", "trojan", "subconverter", "10.1.0.2:8443", func(t *testing.T, s launchplan.Server) {
			v := s.(launchplan.TrojanServer)
			if v.Transport.Type != "ws" || v.Transport.Path != "/sc" || v.Transport.MaxEarlyData != 2048 || v.Transport.Headers["Host"] != "t.test" {
				t.Errorf("subconverter ws: %+v", v.Transport)
			}
		}},
		{"vless://" + testUUID + "@10.1.0.4:443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.test&fp=chrome&pbk=" +
			"SbVKOEMjK0sIlbwg4akyBg5mL5KZwwB-ed4eEE7YnRc&sid=6ba85179e30d4fc2&spx=%2F&type=tcp&headerType=none#Reality", "vless", "Reality", "10.1.0.4:443", func(t *testing.T, s launchplan.Server) {
			v := s.(launchplan.VLESSServer)
			if v.Flow != "xtls-rprx-vision" || v.TLS == nil || v.TLS.Reality == nil || v.TLS.Reality.ShortID != "6ba85179e30d4fc2" || v.PacketEncoding != "xudp" {
				t.Errorf("vless reality: %+v", v)
			}
		}},
		{"vless://" + testUUID + "@[fd00::4]:8443?security=tls&type=grpc&serviceName=svc&mode=gun#gRPC", "vless", "gRPC", "[fd00::4]:8443", func(t *testing.T, s launchplan.Server) {
			if v := s.(launchplan.VLESSServer); v.Transport.ServiceName != "svc" || v.Host != "fd00::4" {
				t.Errorf("vless grpc: %+v", v.Transport)
			}
		}},
		{"vmess://" + vmessJSON, "vmess", "VM ws", "10.1.0.3:443", func(t *testing.T, s launchplan.Server) {
			v := s.(launchplan.VMessServer)
			if v.UUID != testUUID || v.Transport.Path != "/ws" || v.Transport.MaxEarlyData != 2048 || v.TLS == nil || len(v.TLS.ALPN) != 2 {
				t.Errorf("vmess v2rayN: %+v", v)
			}
		}},
		{"hysteria2://secret@10.1.0.5:443,20000-30000/?sni=h.test&obfs=salamander&obfs-password=ob&insecure=1#HY2", "hysteria", "HY2", "10.1.0.5:443", func(t *testing.T, s launchplan.Server) {
			v := s.(launchplan.Hysteria2Server)
			if v.Password != "secret" || v.ObfsPassword != "ob" || len(v.ServerPorts) != 1 || v.ServerPorts[0] != "20000:30000" || !v.TLS.Insecure {
				t.Errorf("hysteria2: %+v", v)
			}
		}},
		{"hy2://secret@10.1.0.5?sni=h.test", "hysteria", "", "10.1.0.5:443", nil},
		{"tuic://" + testUUID + ":pw@10.1.0.6:443?congestion_control=bbr&udp_relay_mode=native&alpn=h3&sni=q.test#TUIC", "tuic", "TUIC", "10.1.0.6:443", func(t *testing.T, s launchplan.Server) {
			if v := s.(launchplan.TUICServer); v.CongestionControl != "bbr" || v.Password != "pw" {
				t.Errorf("tuic: %+v", v)
			}
		}},
	}
	for _, c := range cases {
		e := parseLink(c.link)
		if e.Reason != "" || e.Type != c.typ || e.Name != c.name || e.Address != c.address || e.Raw != c.link {
			t.Errorf("%s: %+v", c.name, e)
			continue
		}
		if !e.Launchable() || e.Usable() {
			t.Errorf("%s: launchable %v usable %v", c.name, e.Launchable(), e.Usable())
		}
		s, err := e.LaunchServer()
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if _, err := launchplan.ProxyOnly(s, 2080); err != nil {
			t.Errorf("%s: plan %v", c.name, err)
		}
		if c.check != nil {
			c.check(t, s)
		}
	}
}

func TestTypedPortZeroAndOmitted(t *testing.T) {
	for _, c := range []struct{ prefix, port string }{
		{"socks5://", "1080"}, {"http://", "80"}, {"https://", "443"}, {"trojan://pw@", "443"},
		{"vless://" + testUUID + "@", "443"}, {"vmess://" + testUUID + "@", "443"},
		{"hy2://pw@", "443"}, {"tuic://" + testUUID + ":pw@", "443"},
	} {
		link := c.prefix + "proxy.test"
		if e := parseLink(link + ":0"); !e.Placeholder() || e.Address != "proxy.test:0" || e.Check().Available() {
			t.Errorf("%s: explicit zero got %q, %q", c.prefix, e.Address, e.Reason)
		}
		if e := parseLink(link + ":"); e.Reason != ReasonMalformed {
			t.Errorf("%s: empty port got %q", c.prefix, e.Reason)
		}
		if e := parseLink(link); e.Address != "proxy.test:"+c.port || !e.Check().Available() {
			t.Errorf("%s: omitted port got %q, %q", c.prefix, e.Address, e.Reason)
		}
	}
}

// What Crown cannot honour stays, with a reason and the option's name, and never runs; values do not reach Detail.
func TestParseTypedRefusals(t *testing.T) {
	cases := []struct{ link, reason, detail string }{
		{"vless://" + testUUID + "@10.1.0.4:443?security=tls&ech=AEX0secretECH#ECH", ReasonOption, "ech"},
		{"vless://" + testUUID + "@10.1.0.4:443?security=reality&pbk=k&pqv=secretPQV#PQ", ReasonOption, "pqv"},
		{"vless://" + testUUID + "@10.1.0.4:443?type=xhttp&security=tls#XHTTP", ReasonOption, "type"},
		{"vless://" + testUUID + "@10.1.0.4:443?encryption=mlkem768x25519plus.secret#Enc", ReasonOption, "encryption"},
		{"vless://not-a-uuid@10.1.0.4:443#Bad", ReasonMalformed, "user:uuid"},
		{"hysteria2://pw@10.1.0.5:443?pinSHA256=AB:CD#Pinned", ReasonOption, "pinSHA256"},
		{"hysteria2+realm://tok@10.1.0.5/r?auth=pw", ReasonProtocol, ""},
		{"hysteria://10.1.0.5:443?auth=pw", ReasonProtocol, ""},
		{"trojan://pw@10.1.0.2:443?security=xtls#X", ReasonOption, "security"},
		{"trojan://pw@10.1.0.2:443?security=tls&security=none#Dup", ReasonOption, "security"},
		{"socks5://10.1.0.1:1080?gateway=true", ReasonOption, "gateway"},
		{"tuic://" + testUUID + ":pw@127.0.0.1:443#Expired", ReasonPlaceholder, ""},
		{"trojan://pw@203.0.113.5:443#Doc", ReasonUnroutable, ""},
		{"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"add":"10.1.0.3","port":443,"id":"`+testUUID+`","net":"kcp"}`)), ReasonOption, "type"},
		{"vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"add":"10.1.0.3","port":443,"id":"`+testUUID+`","tls":"xtls"}`)), ReasonOption, "tls"},
		{"vmess://bm90IGpzb24", ReasonMalformed, "user:uuid"},
		{"trojan://pw@10.1.0.2:99999#Port", ReasonMalformed, ""},
		{"trojan://@10.1.0.2:443#NoPassword", ReasonMalformed, "password:password"},
	}
	for _, c := range cases {
		e := parseLink(c.link)
		if e.Reason != c.reason || e.Detail != c.detail || e.Launchable() || e.Type != "" || e.Raw != c.link {
			t.Errorf("%q: %+v", c.link, e)
		}
		if _, err := e.LaunchServer(); err == nil {
			t.Errorf("%q: a refused entry gave a server", c.link)
		}
		for _, secret := range []string{"secret", "pw@", "AEX0"} {
			if strings.Contains(e.Detail, secret) || strings.Contains(e.Reason, secret) {
				t.Errorf("%q: a value in the reason", c.link)
			}
		}
	}
}

// A Clash (mihomo) subscription: every proxy becomes an entry, the unknown ones stay with their text.
func TestParseClashDocument(t *testing.T) {
	body := `mixed-port: 7890
proxies:
  - {name: "SS", type: ss, server: 10.2.0.1, port: 8388, cipher: AES-256-GCM, password: "p", udp: true}
  - name: VLESS
    type: vless
    server: 10.2.0.2
    port: 443
    uuid: ` + testUUID + `
    network: ws
    tls: true
    servername: v.test
    client-fingerprint: chrome
    ws-opts:
      path: /ws
      headers:
        Host: v.test
  - name: HY2
    type: hysteria2
    server: 10.2.0.3
    port: 443
    password: p
    sni: h.test
  - {name: Snell, type: snell, server: 10.2.0.4, port: 443, psk: p}
  - {name: Plugin, type: ss, server: 10.2.0.5, port: 8388, cipher: aes-128-gcm, password: p, plugin: obfs}
  - {name: XHTTP, type: vless, server: 10.2.0.6, port: 443, uuid: ` + testUUID + `, network: xhttp}
proxy-groups:
  - {name: G, type: url-test, proxies: [SS], url: https://check.test/health}
`
	entries := ParseBody([]byte(body))
	want := []struct{ name, typ, reason string }{
		{"SS", "shadowsocks", ""}, {"VLESS", "vless", ""}, {"HY2", "hysteria", ""},
		{"Snell", "", ReasonProtocol}, {"Plugin", "", ReasonPlugin}, {"XHTTP", "", ReasonOption},
	}
	if len(entries) != len(want) {
		t.Fatalf("%d entries: %+v", len(entries), entries)
	}
	for i, w := range want {
		e := entries[i]
		if e.Name != w.name || e.Type != w.typ || e.Reason != w.reason || e.Scheme != "clash" || e.Raw == "" {
			t.Errorf("entry %d: %+v", i, e)
		}
	}
	if !entries[0].Usable() || entries[0].Server.Method != "aes-256-gcm" {
		t.Errorf("clash ss is not the first path's server: %+v", entries[0].Server)
	}
	if s, err := entries[1].LaunchServer(); err != nil || s.(launchplan.VLESSServer).Transport.Headers["Host"] != "v.test" {
		t.Errorf("vless: %v", err)
	}
}

func TestDocumentOptionsCannotBeDropped(t *testing.T) {
	const ss = `"type":"shadowsocks","method":"aes-128-gcm","password":"p"`
	const clashSS = "type: ss, cipher: aes-128-gcm, password: p"
	for _, c := range []struct{ fields, option string }{
		{ss + `,"network":"tcp"`, "network"},
		{ss + `,"network":["udp"]`, "network"},
		{ss + `,"tls":{"enabled":true}`, "tls"},
		{`"type":"http","network":"udp"`, "network"},
		{`"type":"socks","network":["tcp"]`, "network"},
		{`"type":"socks","tls":{"enabled":true,"server_name":"proxy.test"}`, "tls"},
		{`"type":"socks","tls":true`, "tls"},
		{`"type":"trojan","password":"p","transport":{"type":"ws","headers":{"Host":["a.test","b.test"]}}`, "transport.headers"},
		{clashSS + ", udp: false", "udp"},
		{clashSS + ", udp-over-tcp: true, udp-over-tcp-version: 2", "udp-over-tcp"},
		{clashSS + ", tls: true", "tls"},
		{clashSS + ", tfo: true", "tfo"},
		{clashSS + ", interface-name: eth0", "interface-name"},
		{clashSS + ", ip-version: ipv4", "ip-version"},
		{clashSS + ", routing-mark: 123", "routing-mark"},
		{"type: socks5, tls: true, sni: proxy.test", "tls"},
	} {
		body := "proxies:\n  - {server: proxy.test, port: 1080, " + c.fields + "}"
		if strings.HasPrefix(c.fields, `"`) {
			body = `{"server":"proxy.test","server_port":1080,` + c.fields + "}"
		}
		entries := ParseBody([]byte(body))
		if len(entries) != 1 {
			t.Fatalf("%s: %d entries", c.fields, len(entries))
		}
		e := entries[0]
		if e.Reason != ReasonOption || e.Detail != c.option || e.Raw == "" || e.Usable() || e.Launchable() || e.Check().Available() {
			t.Errorf("%s: reason %q, detail %q", c.fields, e.Reason, e.Detail)
		}
	}
}

func TestDocumentNetworkAndTLS(t *testing.T) {
	ws := ParseBody([]byte(`{"type":"trojan","server":"proxy.test","server_port":443,"password":"p",
		"network":"udp","transport":{"type":"ws","headers":{"Host":["cdn.test"]}}}`))
	if len(ws) != 1 {
		t.Fatal("expected one WebSocket entry")
	}
	s, err := ws[0].LaunchServer()
	trojan, ok := s.(launchplan.TrojanServer)
	if err != nil || !ok || trojan.Transport.Headers["Host"] != "cdn.test" || trojan.Network != "udp" {
		t.Errorf("sing-box lost the WebSocket host or network, err %v", err)
	}
	entries := ParseBody([]byte(`proxies:
  - {type: ss, server: proxy.test, port: 8388, cipher: aes-128-gcm, password: p, udp-over-tcp: false}
  - {type: socks5, server: proxy.test, port: 1080, udp: false, tls: false}
  - {type: trojan, server: proxy.test, port: 443, password: p, udp: false}
  - {type: tuic, server: proxy.test, port: 443, uuid: ` + testUUID + `, sni: tls.test, udp: false}
`))
	if len(entries) != 4 || !entries[0].Usable() {
		t.Fatal("expected four entries including plain Shadowsocks")
	}
	for _, e := range entries[1:] {
		plan, err := e.Plan(launchplan.Settings{LocalPort: 2080})
		if err != nil || !strings.Contains(string(plan), `"network":"tcp"`) {
			t.Errorf("%s: TCP restriction missing, err %v", e.Type, err)
		}
		if e.Type == "tuic" && !strings.Contains(string(plan), `"server_name":"tls.test"`) {
			t.Error("TUIC lost its TLS server name")
		}
	}
}

// A sing-box document: servers become entries, direct and groups are skipped, an Xray document stays one record.
func TestParseSingBoxDocument(t *testing.T) {
	body := `{"outbounds":[
 {"type":"selector","tag":"select","outbounds":["a"]},
 {"type":"direct","tag":"direct"},
 {"type":"shadowsocks","tag":"SS","server":"10.3.0.1","server_port":8388,"method":"2022-blake3-aes-128-gcm","password":"` +
		base64.StdEncoding.EncodeToString(make([]byte, 16)) + `"},
 {"type":"vless","tag":"VL","server":"10.3.0.2","server_port":443,"uuid":"` + testUUID + `","flow":"xtls-rprx-vision",
  "tls":{"enabled":true,"server_name":"v.test","utls":{"enabled":true,"fingerprint":"chrome"},
  "reality":{"enabled":true,"public_key":"SbVKOEMjK0sIlbwg4akyBg5mL5KZwwB-ed4eEE7YnRc","short_id":"ab"}}},
 {"type":"tuic","tag":"TU","server":"10.3.0.3","server_port":443,"uuid":"` + testUUID + `","password":"p","tls":{"enabled":true,"server_name":"q.test"}},
 {"type":"wireguard","tag":"WG","server":"10.3.0.4","server_port":51820},
 {"type":"trojan","tag":"TR","server":"10.3.0.5","server_port":443,"password":"p","tls":{"enabled":true,"certificate":"pinned"}}
]}`
	entries := ParseBody([]byte(body))
	want := []struct{ name, typ, reason, detail string }{
		{"SS", "shadowsocks", "", ""}, {"VL", "vless", "", ""}, {"TU", "tuic", "", ""},
		{"WG", "", ReasonProtocol, ""}, {"TR", "", ReasonOption, "tls.certificate"},
	}
	if len(entries) != len(want) {
		t.Fatalf("%d entries: %+v", len(entries), entries)
	}
	for i, w := range want {
		e := entries[i]
		if e.Name != w.name || e.Type != w.typ || e.Reason != w.reason || e.Detail != w.detail || e.Scheme != "sing-box" {
			t.Errorf("entry %d: %+v", i, e)
		}
	}
	xray := ParseBody([]byte(`{"outbounds":[{"protocol":"vless","settings":{}}]}`))
	if len(xray) != 1 || xray[0].Reason != ReasonFormat {
		t.Errorf("xray document: %+v", xray)
	}
}

// A base64 subscription of mixed types; the records keep their IDs and the unknown one across an update, and the
// typed server survives a JSON round trip of the store.
func TestTypedEntriesReconcileAndStore(t *testing.T) {
	lines := []string{
		"vless://" + testUUID + "@10.4.0.1:443?security=tls&sni=a.test#A",
		"tuic://" + testUUID + ":pw@10.4.0.2:443?sni=b.test#B",
		"mieru://x@10.4.0.3:443#Mieru",
	}
	body := base64.StdEncoding.EncodeToString([]byte(strings.Join(lines, "\n")))
	old := recordsOf(ParseBody([]byte(body)))
	if len(old) != 3 || !old[0].Launchable() || !old[1].Launchable() || old[2].Reason != ReasonProtocol {
		t.Fatalf("old: %+v", old)
	}
	// The same servers with a new SNI and new names: the IDs stay.
	incoming := ParseBody([]byte(strings.Join([]string{
		"vless://" + testUUID + "@10.4.0.1:443?security=tls&sni=a2.test#A renamed",
		"tuic://" + testUUID + ":pw2@10.4.0.2:443?sni=b.test#B",
		"mieru://x@10.4.0.3:443#Mieru",
	}, "\n")))
	r := Reconcile(old, incoming, counter(100))
	for i := range old {
		if r.Records[i].ID != old[i].ID {
			t.Errorf("record %d: id %d, want %d", i, r.Records[i].ID, old[i].ID)
		}
	}
	if len(r.Added) != 0 || len(r.Removed) != 0 {
		t.Errorf("added %v removed %v", r.Added, r.Removed)
	}
	// A typed-only answer replaces a group: it can run.
	if d := Decide(old, &Answer{Entries: incoming}, nil); !d.Apply || d.Notice != "" {
		t.Errorf("decide: %+v", d)
	}
	data, err := json.Marshal(r.Records)
	if err != nil {
		t.Fatal(err)
	}
	var back []Record
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	s, err := back[1].LaunchServer()
	if err != nil || s.(launchplan.TUICServer).Password != "pw2" {
		t.Fatalf("stored tuic: %v", err)
	}
	if strings.Contains(back[1].Entry.Detail+back[1].Entry.Address, "pw2") {
		t.Error("the password left the raw text")
	}
}
