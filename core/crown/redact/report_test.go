package redact

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/net/idna"
)

// The cleaning of the «Починка» report (connection-repair "Отчёт без секретов") on a synthetic report: a password, a
// UUID, keys, the servers' addresses (a domain, a public and a private IP), a URL with a server's domain as its host,
// a subscription link (also JSON-escaped) — none of them may be left, and the labels stay consistent. The scenarios
// of ReportRedactorTest.kt.

const (
	password          = "hunter2-Sup3rSecret"
	uuid              = "b831381d-6324-4d53-ad4f-8cda48b30811"
	publicKey         = "Z84J2IelR9ch3k8VtlVhhs5ycBUlXA7wHBWcBrjqnAw"
	privateKey        = "yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk="
	serverDomain      = "vpn.example-provider.net"
	sni               = "front.example-provider.net"
	serverIP          = "203.0.113.45"
	privateServerIP   = "192.168.77.10"
	subscriptionHost  = "sub.provider-panel.io"
	subscriptionToken = "AbCdEf0123456789xyzTOKENqwerty"
	subscription      = "https://" + subscriptionHost + "/api/sub/" + subscriptionToken
	shortID           = "6ba85179e30d4fc2"
	seed              = "kcp-seed-Batch9"
)

var profile = `{"type":"vless","name":"NL 1","server":"` + serverDomain + `","server_port":443,"uuid":"` + uuid + `",
 "tls":{"enabled":true,"server_name":"` + sni + `","reality":{"enabled":true,"public_key":"` + publicKey + `","short_id":"0123abcd"}},
 "transport":{"type":"ws","host":"` + sni + `","path":"/ws?ed=2048"}}`

func concat(lists ...[]string) []string {
	var out []string
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

func newRedactor() *Redactor {
	servers := concat(
		ServerNames(serverDomain, profile),
		ServerNames(serverIP, `{"type":"shadowsocks","server":"`+serverIP+`","password":"`+password+`"}`),
		ServerNames(privateServerIP, `{"type":"wireguard","peers":[{"address":"`+privateServerIP+`:51820"}]}`),
	)
	return New(servers, []string{subscription}, nil, nil, nil)
}

// plain is a redactor with the given servers and secrets only.
func plain(servers []string, secrets ...string) *Redactor {
	return New(servers, nil, secrets, nil, nil)
}

// report is a report as the export puts it together: report lines, core log lines, a one-line config.
var report = []string{
	"note: IOException: connect to " + serverDomain + ":443 failed",
	"[Info] outbound/vless[proxy]: handshake with " + serverDomain + ":443 failed: EOF",
	"[Info] outbound/vless[proxy]: dial tcp cdn." + serverDomain + ":443: i/o timeout",
	"[Debug] dns: exchanged " + serverDomain + " A 60",
	"[Info] connection to " + serverIP + ":8388 refused",
	"[Info] wireguard: peer " + privateServerIP + ":51820 handshake did not complete",
	"[Info] http: GET https://" + serverDomain + ":8443/ws?ed=2048 -> 502",
	"[Info] url test: https://user:" + password + "@" + serverDomain + "/probe failed",
	"[Info] subscription: fetching " + subscription,
	"[Info] subscription: host " + subscriptionHost + " answered 200",
	"[Info] import vless://" + uuid + "@" + serverDomain + ":443?security=reality&pbk=" + publicKey + "&sni=" + sni + "#NL",
	"[Info] url test https://www.gstatic.com/generate_204 via proxy: 120 ms",
	"[Info] clash api listening at http://127.0.0.1:9090/ui",
	"[Warn] shadowsocks: password=" + password + " rejected",
	"[Warn] wireguard private key " + privateKey,
	`{"outbounds":[{"type":"vless","server":"` + serverDomain + `","uuid":"` + uuid + `","tls":{"server_name":"` + sni + `","reality":{"public_key":"` + publicKey + `"}}}],"route":{"rule_set":[{"url":"https:\/\/` + subscriptionHost + `\/api\/sub\/` + subscriptionToken + `"}]}}`,
	`{"remote":"https:\/\/` + serverDomain + `\/dns-query"}`,
	// Xray's own spelling of the Reality settings and the mKCP seed.
	`[Info] Start Xray: {"realitySettings":{"serverName":"` + sni + `","publicKey":"` + publicKey + `","shortId":"` + shortID + `","shortIds":["` + shortID + `"]},"kcpSettings":{"seed":"` + seed + `"}}`,
}

var secrets = []string{
	password, uuid, publicKey, privateKey, serverDomain, sni, serverIP, privateServerIP, subscriptionHost,
	subscriptionToken, subscription, "example-provider", "provider-panel", shortID, seed,
}

func assertNotContains(t *testing.T, out string, gone ...string) {
	t.Helper()
	lower := strings.ToLower(out)
	for _, g := range gone {
		if strings.Contains(lower, strings.ToLower(g)) {
			t.Errorf("left: %q in\n%s", g, out)
		}
	}
}

func assertEq(t *testing.T, want, got string) {
	t.Helper()
	if want != got {
		t.Errorf("\nwant %q\n got %q", want, got)
	}
}

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	return v
}

// path walks a decoded JSON document by keys and indexes.
func path(v any, steps ...any) any {
	for _, s := range steps {
		switch k := s.(type) {
		case string:
			v = v.(map[string]any)[k]
		case int:
			v = v.([]any)[k]
		}
	}
	return v
}

func TestNoSecretIsLeft(t *testing.T) {
	out := newRedactor().RedactText(strings.Join(report, "\n"))
	assertNotContains(t, out, secrets...)
}

func TestServersAndLinksBecomeLabels(t *testing.T) {
	r := newRedactor()
	// A server's domain anywhere, as the host of a URL and its subdomains: one label.
	assertEq(t, "[Info] outbound/vless[proxy]: handshake with <server-1>:443 failed: EOF", r.Redact(report[1]))
	assertEq(t, "[Info] outbound/vless[proxy]: dial tcp <server-1>:443: i/o timeout", r.Redact(report[2]))
	assertEq(t, "[Info] http: GET https://<server-1>:8443/<redacted> -> 502", r.Redact(report[6]))
	assertEq(t, "[Info] url test: https://<redacted>@<server-1>/<redacted> failed", r.Redact(report[7]))
	// A private address the log export keeps is a server here.
	if out := r.Redact(report[5]); !strings.Contains(out, "peer <server-") {
		t.Error(out)
	}
	// The subscription link whole, its host alone.
	assertEq(t, "[Info] subscription: fetching <subscription-1>", r.Redact(report[8]))
	assertEq(t, "[Info] subscription: host <subscription-1-host> answered 200", r.Redact(report[9]))
	// A host no profile names: a label of its own; the same host, the same label.
	gstatic := r.Redact(report[11])
	if !strings.Contains(gstatic, "https://<host-1>/<redacted>") {
		t.Error(gstatic)
	}
	assertEq(t, gstatic, r.Redact(report[11]))
	// Loopback stays readable.
	if out := r.Redact(report[12]); !strings.Contains(out, "http://127.0.0.1:9090/<redacted>") {
		t.Error(out)
	}
}

func TestXrayCamelCaseSecrets(t *testing.T) {
	out := newRedactor().Redact(report[17])
	json := decode(t, out[strings.Index(out, "Start Xray: ")+len("Start Xray: "):])
	assertEq(t, "<redacted>", path(json, "realitySettings", "shortId").(string))
	assertEq(t, "<redacted>", path(json, "realitySettings", "shortIds", 0).(string))
	assertEq(t, "<redacted>", path(json, "realitySettings", "serverName").(string))
	assertEq(t, "<redacted>", path(json, "kcpSettings", "seed").(string))
}

// The final configuration: one JSON document that still parses, with nothing of the servers in it.
func TestConfigStaysValidJSON(t *testing.T) {
	config := strings.ReplaceAll(`{"sing_box":{"log":{"level":"info"},
	  "inbounds":[{"type":"tun","tag":"tun-in","address":["172.19.0.1/30","fdfe:dcba:9876::1/126"],"auto_route":true,"mtu":9000}],
	  "outbounds":[{"type":"vless","tag":"proxy","server":"`+serverDomain+`","server_port":443,"uuid":"`+uuid+`",
	    "tls":{"enabled":true,"server_name":"`+sni+`","reality":{"enabled":true,"public_key":"`+publicKey+`","short_id":"`+shortID+`"}},
	    "transport":{"type":"ws","path":"/ws","headers":{"Host":"`+sni+`"}}},
	   {"type":"shadowsocks","tag":"ss","server":"`+privateServerIP+`","server_port":8388,"password":"`+password+`"},
	   {"type":"hysteria2","tag":"hy","server":"`+serverIP+`","up_mbps":100,"auth_timeout":30,"obfs":{"type":"salamander","password":"`+password+`"}}],
	  "route":{"rule_set":[{"tag":"sub","type":"remote","url":"`+subscription+`"}],"rules":[{"wifi_ssid":["Home WiFi"],"outbound":"direct"}]},
	  "dns":{"servers":[{"tag":"dns-remote","address":"https://`+serverDomain+`/dns-query"}]}},
	 "xray":[{"outbounds":[{"protocol":"vless","settings":{"vnext":[{"address":"`+serverDomain+`","port":443,"users":[{"id":"`+uuid+`"}]}]},
	   "streamSettings":{"realitySettings":{"serverName":"`+sni+`","publicKey":"`+publicKey+`","shortId":"`+shortID+`","spiderX":"/"},"kcpSettings":{"seed":"`+seed+`"}}}]}]}`, "\n", "")
	out := newRedactor().RedactJSON(config)
	assertNotContains(t, out, append(secrets, "Home WiFi")...)
	json := decode(t, out)
	tun := path(json, "sing_box", "inbounds", 0)
	if path(tun, "mtu").(float64) != 9000 || path(tun, "type").(string) != "tun" {
		t.Error(tun)
	}
	if path(json, "sing_box", "outbounds", 0, "server_port").(float64) != 443 {
		t.Error(out)
	}
	if strings.Count(out, "\n") < 10 {
		t.Error(out)
	}
}

// Free text at the end of a JSON string ("…auth: xyz") must not take the closing quote with it.
func TestFreeTextInJSONStringsKeepsTheJSONValid(t *testing.T) {
	r := newRedactor()
	out := r.RedactJSON(`{"note":"IOException: invalid auth: ` + password + `","error":"connect failed, address: ` + serverDomain + `","values":{"latency_ms":120}}`)
	json := decode(t, out)
	assertNotContains(t, out, password, serverDomain)
	if !strings.HasPrefix(json["note"].(string), "IOException: invalid auth: ") {
		t.Error(out)
	}
	if path(json, "values", "latency_ms").(float64) != 120 {
		t.Error(out)
	}
	// The error object of config(): the message alone is cleaned, the JSON is built around it.
	message := r.Redact("IllegalStateException: bad password: " + password)
	assertNotContains(t, message, password)
}

// Xray's gRPC `serviceName` (camelCase) like the sing-box `service_name`, in the config and in a log line.
func TestGRPCServiceName(t *testing.T) {
	r := newRedactor()
	serviceName := "grpc-Svc-b9secret"
	config := `{"sing_box":{"outbounds":[{"type":"vless","transport":{"type":"grpc","service_name":"` + serviceName + `"}}]},` +
		`"xray":[{"outbounds":[{"streamSettings":{"network":"grpc","grpcSettings":{"serviceName":"` + serviceName + `","multiMode":true}}}]}]}`
	out := r.RedactJSON(config)
	assertNotContains(t, out, serviceName)
	grpc := path(decode(t, out), "xray", 0, "outbounds", 0, "streamSettings", "grpcSettings")
	assertEq(t, "<redacted>", path(grpc, "serviceName").(string))
	if path(grpc, "multiMode") != true {
		t.Error(out)
	}
	line := r.Redact(`[Info] Start Xray: {"grpcSettings":{"serviceName":"` + serviceName + `"}}`)
	assertNotContains(t, line, serviceName)
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// Xray's own debug lines name the gRPC service and the server in plain words: the profile's secret values go
// anywhere, and a server name after "tcp:" gets its label.
func TestXrayDebugLines(t *testing.T) {
	xrayService := "XrSvc-b9rv-3390"
	xrayHost := "xr.b9vx-test.example"
	vcn := "vcn.b9vx-test.example"
	xrayProfile := `{"type":"vless","server":"` + xrayHost + `","server_port":443,"uuid":"` + uuid + `",
		"tls":{"enabled":true,"server_name":"` + sni + `","verifyPeerCertByName":"` + vcn + `"},
		"transport":{"type":"grpc","serviceName":"` + xrayService + `"}}`
	values := SecretValues(xrayProfile)
	if !contains(values, uuid) || !contains(values, xrayService) || contains(values, xrayHost) {
		t.Error(values)
	}
	r := New(ServerNames(xrayHost, xrayProfile), nil, values, nil, nil)
	assertEq(t, "[Debug] transport/internet/grpc: using gRPC tun mode service name: `<redacted>` stream name: `Tun`",
		r.Redact("[Debug] transport/internet/grpc: using gRPC tun mode service name: `"+xrayService+"` stream name: `Tun`"))
	assertEq(t, "[Debug] transport/internet: dialing to tcp:<server-1>:443", r.Redact("[Debug] transport/internet: dialing to tcp:"+xrayHost+":443"))
	config := r.RedactJSON(`{"xray":[{"streamSettings":{"tlsSettings":{"verifyPeerCertByName":"` + vcn + `"},"grpcSettings":{"serviceName":"` + xrayService + `"}}}]}`)
	assertNotContains(t, config, xrayService, vcn, "b9vx-test")
	decode(t, config)
	// Short config words are no secrets: "/ws" under "path" stays readable elsewhere.
	if contains(SecretValues(`{"transport":{"path":"/ws"}}`), "/ws") {
		t.Error("/ws is a secret")
	}
}

// A key that names a server (DNS hosts) is cleaned like a value; the document stays JSON.
func TestHostKeysAreCleaned(t *testing.T) {
	out := newRedactor().RedactJSON(`{"dns":{"hosts":{"` + serverDomain + `":["` + serverIP + `"],"` + sni + `":"` + privateServerIP + `"}}}`)
	assertNotContains(t, out, serverDomain, sni, serverIP, privateServerIP)
	hosts := path(decode(t, out), "dns", "hosts").(map[string]any)
	if _, ok := hosts["<server-1>"]; !ok {
		t.Error(out)
	}
	if _, ok := hosts["<server-2>"]; !ok {
		t.Error(out)
	}
}

// A password with an "@": LogRedactor cuts the credentials at the first one; nothing of the rest may stay.
func TestPasswordWithAtSign(t *testing.T) {
	url := "[Info] url test: https://user:pa@ssword@" + serverDomain + "/probe failed"
	expected := "[Info] url test: https://<redacted>@<server-1>/<redacted> failed"
	assertEq(t, expected, newRedactor().Redact(url))
	assertEq(t, expected, plain(ServerNames(serverDomain, profile), "pa@ssword").Redact(url))
	// An unknown host behind such credentials gets a label too.
	assertEq(t, "https://<redacted>@<host-1>:8443/<redacted>", plain(nil).Redact("https://u:p@ss@intranet.example.org:8443/x"))
}

// Every URL host but loopback is labelled, also one that free text would not take for a host.
func TestSingleLabelURLHosts(t *testing.T) {
	r := plain(nil)
	assertEq(t, "[Info] GET http://<host-1>:8080/<redacted> -> 200", r.Redact("[Info] GET http://gateway:8080/status -> 200"))
	assertEq(t, "[Info] GET http://<host-2>/<redacted>", r.Redact("[Info] GET http://router.lan.example/admin"))
	assertEq(t, "[Info] GET http://<host-1>/<redacted>", r.Redact("[Info] GET http://GATEWAY/"))
	// Loopback stays readable (LogRedactor's own "host:" rule takes the port after "localhost" — not this pass).
	localhost := r.Redact("[Info] GET http://localhost:9090/ui")
	if !strings.HasPrefix(localhost, "[Info] GET http://localhost:") || strings.Contains(localhost, "<host-") {
		t.Error(localhost)
	}
	assertEq(t, "[Info] GET http://[::1]:9090/<redacted>", r.Redact("[Info] GET http://[::1]:9090/ui"))
}

// A secret with an IP-like part: masked before LogRedactor turns that part into "<ip>".
func TestSecretWithAnIPInside(t *testing.T) {
	secret := "pw-203.0.113.9-Zq"
	p := `{"type":"shadowsocks","server":"` + serverDomain + `","password":"` + secret + `"}`
	r := New(ServerNames(serverDomain, p), nil, SecretValues(p), nil, nil)
	for _, line := range []string{
		"[Warn] auth failed for " + secret,
		"[Info] ss://aes:" + secret + "@" + serverDomain + ":8388 failed",
		`{"note":"bad ` + secret + ` here"}`,
	} {
		out := r.Redact(line)
		assertNotContains(t, out, secret, "pw-", "-Zq", "203.0.113.9", "")
		if !strings.Contains(out, "<redacted>") {
			t.Error(out)
		}
	}
}

// A server with a single-label name ("gateway"): labelled as a host and as a plain word.
func TestSingleLabelServer(t *testing.T) {
	p := `{"type":"vless","server":"gateway","server_port":443,"uuid":"` + uuid + `","transport":{"type":"ws","host":"none"}}`
	names := ServerNames("gateway:443", p)
	if !reflect.DeepEqual([]string{"gateway"}, names) {
		t.Error(names)
	}
	r := plain(concat(names, ServerNames("vpn", "{}")))
	assertEq(t, "[Debug] dialing to tcp:<server-1>:443", r.Redact("[Debug] dialing to tcp:gateway:443"))
	assertEq(t, "[Info] connect to <server-1>:8443 failed", r.Redact("[Info] connect to GATEWAY:8443 failed"))
	assertEq(t, "[Info] GET http://<server-1>/<redacted>", r.Redact("[Info] GET http://gateway/status"))
	if out := r.Redact("[Info] import vless://" + uuid + "@gateway:443?type=ws#gw"); !strings.Contains(out, "vless://<redacted>@<server-1>:443") {
		t.Error(out)
	}
	if out := r.Redact("[Info] user@vpn connected"); !strings.Contains(out, "user@<server-2>") {
		t.Error(out)
	}
	// Even a generic name is the user's server: as a plain word it is labelled too.
	assertEq(t, "[Info] the <server-1> is down, <server-2> service on", r.Redact("[Info] the gateway is down, VPN service on"))
	// The server's own address counts whatever it is called; under the keys a "no address" word or a port does not.
	if got := ServerNames("none", `{"address":"auto","endpoint":"8080"}`); !reflect.DeepEqual([]string{"none"}, got) {
		t.Error(got)
	}
}

// Every single-label server name ("mybox7", "дача5", also the generic "proxy") is replaced as a whole word, never
// inside a longer word or the report's own labels.
func TestDistinctiveSingleLabelServer(t *testing.T) {
	names := concat(ServerNames("mybox7", "{}"), ServerNames("дача5", "{}"), ServerNames("proxy", "{}"))
	if !reflect.DeepEqual([]string{"mybox7", "дача5", "proxy"}, names) {
		t.Error(names)
	}
	r := plain(names)
	assertEq(t, "[Info] <server-1> handshake failed", r.Redact("[Info] mybox7 handshake failed"))
	assertEq(t, "[Info] outbound <server-1> down", r.Redact("[Info] outbound MYBOX7 down"))
	assertEq(t, "[Info] сервер <server-2> не отвечает", r.Redact("[Info] сервер дача5 не отвечает"))
	assertEq(t, "[Info] tcp:<server-1>:443 and https://<server-1>/<redacted>", r.Redact("[Info] tcp:mybox7:443 and https://mybox7/x"))
	// Part of a longer word is not the name.
	assertEq(t, "[Info] mybox77 and xmybox7 and дача55", r.Redact("[Info] mybox77 and xmybox7 and дача55"))
	// A generic name is labelled as a word and as a host.
	assertEq(t, "[Info] <server-3> started, dial tcp:<server-3>:1080", r.Redact("[Info] proxy started, dial tcp:proxy:1080"))
	// Labels stay whole even for servers called "server" or "host".
	assertEq(t, "[Info] password=<redacted> uuid <uuid>", r.Redact("[Info] password=secret12 uuid "+uuid))
	labelled := plain([]string{"server", "host", "vpn.example.org"})
	assertEq(t, "[Info] <server-1> <server-2> at <server-3> https://<host-1>/<redacted>",
		labelled.Redact("[Info] server host at vpn.example.org https://other.example.net/x"))
}

// Servers named like a label ("server-1", "redacted") or with one character ("x") are kept and labelled as whole
// words; the labels already in the text stay intact.
func TestLabelLikeAndOneCharacterServers(t *testing.T) {
	names := distinct(concat(ServerNames("server-1", "{}"), ServerNames("x", "{}"), ServerNames("redacted", `{"address":"server-1"}`)))
	if !reflect.DeepEqual([]string{"server-1", "x", "redacted"}, names) {
		t.Error(names)
	}
	r := plain(names)
	assertEq(t, "[Info] <server-1> handshake failed", r.Redact("[Info] server-1 handshake failed"))
	assertEq(t, "[Info] GET https://<server-1>/<redacted> and <server-1>", r.Redact("[Info] GET https://server-1/x and server-1"))
	assertEq(t, "[Info] <server-2> is down; box x2 x-ray x.y password=<redacted>", r.Redact("[Info] X is down; box x2 x-ray x.y password=pw1"))
	assertEq(t, "[Info] password=<redacted> <server-3> <uuid>", r.Redact("[Info] password=secret12 redacted "+uuid))
	// A configured loopback server is labelled too; an unconfigured one stays readable.
	loopback := plain([]string{"127.0.0.1:1080"})
	assertEq(t, "socks5://<server-1>:1080 http://127.0.0.2:9/<redacted>", loopback.Redact("socks5://127.0.0.1:1080 http://127.0.0.2:9/x"))
}

// Short credentials are masked too: up to 5 characters as a whole token anywhere, with or without a credential word
// before; parts of longer words and numbers stay.
func TestShortCredentials(t *testing.T) {
	p := `{"type":"shadowsocks","server":"` + serverDomain + `","password":"12345","users":[{"id":"7"}],"transport":{"path":"/ws"}}`
	values := SecretValues(p)
	if !contains(values, "12345") || !contains(values, "7") || contains(values, "/ws") {
		t.Error(values)
	}
	r := New(ServerNames(serverDomain, p), nil, values, nil, nil)
	assertEq(t, "[Warn] authentication failed for credential <redacted>", r.Redact("[Warn] authentication failed for credential 12345"))
	assertEq(t, "[Info] port 123456 open, 12345ms", r.Redact("[Info] port 123456 open, 12345ms"))
	assertEq(t, "[Warn] password <redacted> rejected", r.Redact("[Warn] password 7 rejected"))
	assertEq(t, "[Warn] user=<redacted> ok, id: <redacted>", r.Redact("[Warn] user=7 ok, id: 7"))
	assertEq(t, "[Warn] authentication failed for <redacted>", r.Redact("[Warn] authentication failed for 7"))
	assertEq(t, "[Info] connected <redacted> times in 17 s", r.Redact("[Info] connected 7 times in 17 s"))
	assertEq(t, "[Info] 17 7ms v7 x7y 1.7 7.5 10.0.0.7", r.Redact("[Info] 17 7ms v7 x7y 1.7 7.5 10.0.0.7"))
	// A numeric credential in the profile JSON counts as well.
	if !contains(SecretValues(`{"type":"socks","password":4321}`), "4321") {
		t.Error("4321")
	}
}

// A secret spelled like a URL scheme or a network prefix ("https", "tcp") must not hide the URL or the address from
// the later passes: the host is labelled, the credentials go, and the secret itself is masked at the end.
func TestSecretsSpelledLikeSchemes(t *testing.T) {
	vpn := "vpn.example.net"
	p := `{"type":"vless","server":"` + vpn + `","password":"https","uuid":"tcp"}`
	r := New(concat(ServerNames(vpn, p), ServerNames("fd00::1", "{}")), nil, SecretValues(p), nil, nil)
	url := r.Redact("[Info] GET https://user:https@" + vpn + "/x failed")
	assertEq(t, "[Info] GET <redacted>://<redacted>@<server-1>/<redacted> failed", url)
	assertNotContains(t, url, "https", "user", vpn)
	assertEq(t, "[Debug] dialing to <redacted>:<server-1>:443", r.Redact("[Debug] dialing to tcp:"+vpn+":443"))
	assertEq(t, "[Debug] dialing to <redacted>:<server-2>", r.Redact("[Debug] dialing to tcp:fd00:0::1"))
	assertEq(t, "[Debug] dialing to <redacted>:<ip>", r.Redact("[Debug] dialing to tcp:2a00:1450::1"))
	// Labels are never touched by the second pass, and an IP-like secret before ":" is still masked first.
	assertEq(t, "[Warn] bad <redacted>: denied", plain(nil, "pw-1.2.3.4").Redact("[Warn] bad pw-1.2.3.4: denied"))
	// A dotted scheme (RFC 3986) before "://" is left for the URL pass as well.
	dottedURL := plain(nil, "foo.bar").Redact("GET foo.bar://unlisted.example.net/account/opaque-access-value")
	assertEq(t, "GET <redacted>://<host-1>/<redacted>", dottedURL)
	assertNotContains(t, dottedURL, "foo.bar", "unlisted", "opaque")
	// A secret that is no network word, masked first right before an address: the address is still recognized.
	assertEq(t, "[Debug] via <redacted>:<server-1>", plain(ServerNames("fd00::1", "{}"), "pw-x").Redact("[Debug] via pw-x:fd00:0::1"))
}

// A secret that is part of a configured server name must not hide the name: all matchers see the same text, and the
// name (which contains the secret) wins; the secret alone is still masked.
func TestSecretInsideServerName(t *testing.T) {
	server := "vpn-alpha.example.net"
	p := `{"type":"trojan","server":"` + server + `","password":"alpha","uuid":"example"}`
	r := New(ServerNames(server, p), nil, SecretValues(p), nil, nil)
	assertEq(t, "[Debug] dialing to tcp:<server-1>:443, auth with <redacted> failed", r.Redact("[Debug] dialing to tcp:"+server+":443, auth with alpha failed"))
	assertEq(t, "[Info] GET https://<server-1>/<redacted> for <redacted>", r.Redact("[Info] GET https://"+server+"/x for example"))
	assertEq(t, "[Info] cdn <server-1> up", r.Redact("[Info] cdn cdn."+server+" up"))
}

// A UUID secret that is the first label of a server name, and an IP-like secret used as a URL scheme, neither hide
// the name / URL — in free text and in JSON.
func TestShapedSecretsInsideNamesAndSchemes(t *testing.T) {
	server := uuid + ".customer-42.example.net"
	p := `{"type":"vless","server":"` + server + `","uuid":"` + uuid + `","password":"pw-1.2.3.4"}`
	r := New(ServerNames(server, p), nil, SecretValues(p), nil, nil)
	assertEq(t, "[Debug] dialing to tcp:<server-1>:443", r.Redact("[Debug] dialing to tcp:"+server+":443"))
	assertEq(t, "[Warn] bad uuid <redacted> for <server-1>", r.Redact("[Warn] bad uuid "+uuid+" for "+server))
	url := r.Redact("GET pw-1.2.3.4://unlisted.example.net/account/opaque-access-value")
	assertEq(t, "GET <redacted>://<host-1>/<redacted>", url)
	out := r.RedactJSON(`{"note":"dial ` + server + `:443 via pw-1.2.3.4://unlisted.example.net/account/opaque-access-value"}`)
	assertEq(t, "dial <server-1>:443 via <redacted>://<host-1>/<redacted>", decode(t, out)["note"].(string))
	for _, o := range []string{url, out} {
		assertNotContains(t, o, uuid, "customer-42", "pw-1", "1.2.3.4", "unlisted", "opaque")
	}
}

// A known secret in the text a replacement keeps — a loopback host, a port, the top-level domain of a destination, a
// network prefix — is masked too; the labels stay whole, and loopback without a secret stays readable.
func TestSecretsInKeptText(t *testing.T) {
	r := plain(nil, "localhost", "com", "8443", "udp")
	assertEq(t, "[Info] GET http://<redacted>/<redacted>", r.Redact("[Info] GET http://localhost/x"))
	assertEq(t, "xray: [Info] [1] proxy/socks: TCP Connect request to tcp:<domain>.<redacted>:443",
		r.Redact("xray: [Info] [1] proxy/socks: TCP Connect request to tcp:www.example.com:443"))
	assertEq(t, "GET https://<host-1>:<redacted>/<redacted>", r.Redact("GET https://vpn.example.org:8443/x"))
	assertEq(t, "dialing to <redacted>:<ip>", r.Redact("dialing to udp:2a00:1450::1"))
	// A pathless URL rebuilds to the same text: its kept host and scheme are still checked.
	assertEq(t, "[Info] GET http://<redacted> ok", r.Redact("[Info] GET http://localhost ok"))
	assertEq(t, "[Info] GET <redacted>://<host-1> ok", plain(nil, "https").Redact("[Info] GET https://example.net ok"))
	p := plain(nil)
	assertEq(t, "[Info] GET http://localhost:9/<redacted>", p.Redact("[Info] GET http://localhost:9/x"))
	assertEq(t, "[Info] GET http://localhost ok", p.Redact("[Info] GET http://localhost ok"))
}

// Loopback is an address in 127/8, localhost or ::1 — not a host name that starts with "127.".
func TestLoopbackIsAnAddress(t *testing.T) {
	r := plain(nil)
	assertEq(t, "GET http://<host-1>/<redacted>", r.Redact("GET http://127.customer.example/support"))
	assertEq(t, "GET http://127.0.0.1:9090/<redacted>", r.Redact("GET http://127.0.0.1:9090/ui"))
	assertEq(t, "GET http://<host-2>/<redacted>", r.Redact("GET http://127.0.0.999/x"))
}

// A configured IPv6 server in a spelling none of its listed forms has: compared by value in free text.
func TestIPv6ServerByValueInFreeText(t *testing.T) {
	r := plain(ServerNames("fd00::1", "{}"))
	assertEq(t, "[Debug] dial tcp [<server-1>]:443: connection refused", r.Redact("[Debug] dial tcp [fd00:0::1]:443: connection refused"))
	assertEq(t, "[Debug] peer <server-1> up", r.Redact("[Debug] peer FD00:0:0::0:1 up"))
	// Unconfigured addresses, loopback and times stay.
	assertEq(t, "[Debug] fe80::1 and ::1 at 12:30:45", r.Redact("[Debug] fe80::1 and ::1 at 12:30:45"))
	// After a network prefix (Xray: "dialing to tcp:…"), with and without brackets.
	assertEq(t, "[Debug] dialing to tcp:<server-1>", r.Redact("[Debug] dialing to tcp:fd00:0::1"))
	assertEq(t, "[Debug] dialing to tcp:[<server-1>]:443", r.Redact("[Debug] dialing to tcp:[fd00:0::1]:443"))
	assertEq(t, "[Debug] sent to udp:<server-1>", r.Redact("[Debug] sent to udp:FD00::0:1"))
	// An address that starts with letters is not taken for a prefix.
	letters := plain(ServerNames("fdab:beef::1", "{}"))
	assertEq(t, "peer <server-1> and tcp:<server-1>", letters.Redact("peer fdab:beef:0::1 and tcp:fdab:beef::0:1"))
	// A public address after a prefix, which LogRedactor's IPv6 rule does not see there, is masked; a private one stays.
	assertEq(t, "dialing to tcp:<ip> and udp:fe80::5", r.Redact("dialing to tcp:2a00:1450::1 and udp:fe80::5"))
	// An unconfigured private address is not split into a "prefix" and a public-looking rest.
	assertEq(t, "peer fd00:1234::5 up", r.Redact("peer fd00:1234::5 up"))
	assertEq(t, "fd00::1", CanonicalIPv6("fd00:0000:0::1"))
	assertEq(t, "2001:db8::1:0:0:1", CanonicalIPv6("2001:db8:0:0:1:0:0:1"))
}

// Xray names the destinations of connections in its own words, which LogRedactor's destination lines miss: their
// domains are hidden as LogRedactor hides them; other lines keep their file names.
func TestXrayDestinationLines(t *testing.T) {
	r := plain(nil)
	assertEq(t, "xray: [Info] [123] proxy/socks: TCP Connect request to tcp:<domain>.com:443",
		r.Redact("xray: [Info] [123] proxy/socks: TCP Connect request to tcp:www.example.com:443"))
	assertEq(t, "xray: [Info] [123] app/dispatcher: taking detour [proxy] for [tcp:<domain>.net:443]",
		r.Redact("xray: [Info] [123] app/dispatcher: taking detour [proxy] for [tcp:testingcf.jsdelivr.net:443]"))
	assertEq(t, "xray: [Info] [123] transport/internet/grpc: creating connection to tcp:<domain>.org:443",
		r.Redact("xray: [Info] [123] transport/internet/grpc: creating connection to tcp:cdn.site.org:443"))
	assertEq(t, "xray: [Info] loaded geosite.dat", r.Redact("xray: [Info] loaded geosite.dat"))
}

// An IPv6 server in any spelling — compressed, full, zero-padded, with brackets and port.
func TestIPv6ServerInAnySpelling(t *testing.T) {
	r := plain(ServerNames("[fd00:0:0:0::1]:443", `{"type":"vless"}`))
	for _, spelling := range []string{"fd00::1", "fd00:0:0:0:0:0:0:1", "fd00:0000:0000:0000:0000:0000:0000:0001"} {
		assertEq(t, "[Debug] dial tcp [<server-1>]:443: connection refused", r.Redact("[Debug] dial tcp ["+spelling+"]:443: connection refused"))
	}
	assertEq(t, "http://<server-1>:8080/<redacted>", r.Redact("http://[fd00:0::1]:8080/x"))
	if got := Forms("fd00::1"); !reflect.DeepEqual([]string{"fd00::1", "fd00:0:0:0:0:0:0:1", "fd00:0000:0000:0000:0000:0000:0000:0001"}, got) {
		t.Error(got)
	}
}

// An IDN server: the cores print punycode, the profile may hold Unicode, or the other way round.
func TestIDNServer(t *testing.T) {
	r := plain(ServerNames("сервер.пример.рф", "{}"))
	punycode, err := idna.ToASCII("сервер.пример.рф")
	if err != nil || !strings.HasPrefix(punycode, "xn--") {
		t.Fatal(punycode, err)
	}
	assertEq(t, "[Debug] dialing to tcp:<server-1>:443", r.Redact("[Debug] dialing to tcp:"+punycode+":443"))
	assertEq(t, "[Info] connect to <server-1>:443", r.Redact("[Info] connect to СЕРВЕР.пример.рф:443"))
	assertEq(t, "https://<server-1>/<redacted>", r.Redact("https://"+punycode+"/x"))
	fromPunycode := plain(ServerNames(punycode, "{}"))
	assertEq(t, "[Info] connect to <server-1>:443", fromPunycode.Redact("[Info] connect to сервер.пример.рф:443"))
}

// Servers written with their port, and endpoint lists.
func TestServersWithPorts(t *testing.T) {
	p := `{"type":"wireguard","server":"vpn.example.org:8443","peers":[{"endpoint":"wg1.example.org:51820,wg2.example.org:51820"}]}`
	names := ServerNames("vpn.example.org:8443", p)
	if !reflect.DeepEqual([]string{"vpn.example.org", "wg1.example.org", "wg2.example.org"}, names) {
		t.Error(names)
	}
	assertEq(t, "[Info] peer <server-3>:51820 and <server-1>:8443", plain(names).Redact("[Info] peer wg2.example.org:51820 and vpn.example.org:8443"))
}

func TestEscapedJSONIsCleanedAndStillParses(t *testing.T) {
	remote := decode(t, newRedactor().Redact(report[16]))["remote"].(string)
	assertEq(t, "<server-1>", substringBefore(strings.TrimPrefix(remote, "https://"), "/"))
}

func TestWithoutServersTheLogRulesStillApply(t *testing.T) {
	out := plain(nil).Redact("[Info] url test: https://user:" + password + "@" + serverDomain + "/probe uuid " + uuid)
	assertNotContains(t, out, password, uuid, serverDomain)
}

func TestAServerSwitchKeepsItsIdsAndADNSChangeHidesTheAddresses(t *testing.T) {
	// The fixes in report.txt name the setting before and after; a server is named by its id only.
	r := plain([]string{serverIP})
	if out := r.Redact("   fixed: switched to a working server (server was 67, now 21)"); !strings.Contains(out, "server was 67, now 21") {
		t.Error(out)
	}
	line := "   fixed: direct DNS changed to a whitelisted one (direct DNS was " + serverIP + ", now 77.88.8.8)"
	for _, out := range []string{r.Redact(line), plain(nil).Redact(line)} {
		assertNotContains(t, out, serverIP, "77.88.8.8")
		if !strings.Contains(out, "direct DNS was ") {
			t.Error(out)
		}
	}
}

func TestServerNamesOfAProfile(t *testing.T) {
	if got := ServerNames(serverDomain, profile); !reflect.DeepEqual([]string{serverDomain, sni}, got) {
		t.Error(got)
	}
	got := ServerNames("[2001:db8::7]:51820", `{"type":"wireguard","peers":[{"endpoint":"wg.example.org:51820"}],"address":"none"}`)
	if !reflect.DeepEqual([]string{"2001:db8::7", "wg.example.org"}, got) {
		t.Error(got)
	}
}

// A DNS tunnel keeps its server under "domain" (no "server"): it is a server name all the same.
func TestDNSTunnelServer(t *testing.T) {
	p := `{"type":"dnstt","server":"","domain":"t.tunnel-b9.example","public_key":"abc"}`
	if got := ServerNames("", p); !reflect.DeepEqual([]string{"t.tunnel-b9.example"}, got) {
		t.Error(got)
	}
	config := plain(ServerNames("", p)).RedactJSON(`{"outbounds":[{"type":"dnstt","domain":"t.tunnel-b9.example"}],"dns":{"rules":[{"domain_suffix":["t.tunnel-b9.example"]}]}}`)
	assertNotContains(t, config, "tunnel-b9")
	if !strings.Contains(config, "<server-1>") {
		t.Error(config)
	}
}

// A destination word that is itself a known secret ("lookup", "connection") is masked first, so LogRedactor would
// not see the line as a destination line any more: its domains are hidden by the report's pass, decided on the
// original line, in any case.
func TestDestinationLinesWithSecretWords(t *testing.T) {
	assertEq(t, "[Debug] <redacted> <domain>.example", plain(nil, "lookup").Redact("[Debug] lookup www.customer.example"))
	assertEq(t, "[Info] <redacted> to <domain>.org:443", plain(nil, "connection").Redact("[Info] connection to shop.example.org:443"))
	p := plain(nil)
	assertEq(t, "xray: [Info] [1] proxy/socks: TCP Connect request to tcp:<domain>.COM:443",
		p.Redact("xray: [Info] [1] proxy/socks: TCP Connect request to tcp:WWW.EXAMPLE.COM:443"))
	assertEq(t, "[Debug] dns: lookup <domain>.NET failed", p.Redact("[Debug] dns: lookup Mixed.Example.NET failed"))
}

// A scoped IPv6 URL host ("[fe80::1%25wlan0]") is labelled whole; a configured address keeps its label.
func TestScopedIPv6Hosts(t *testing.T) {
	p := plain(nil)
	assertEq(t, "GET http://<host-1>/<redacted>", p.Redact("GET http://[fe80::1%25wlan0]/status"))
	// The same address without its zone has the same label.
	assertEq(t, "GET http://<host-1>/<redacted>", p.Redact("GET http://[fe80::1]/other"))
	// Only a bracketed host has a zone: "%" in a name is part of it, never a way to look like loopback.
	assertEq(t, "GET http://<host-2>/<redacted>", p.Redact("GET http://localhost%2Eevil.com/x"))
	assertEq(t, "GET http://<host-3>/<redacted>", p.Redact("GET http://127.0.0.1%40evil.com/x"))
	configured := plain(ServerNames("fe80::1", "{}"))
	assertEq(t, "GET http://<server-1>:8080/<redacted>", configured.Redact("GET http://[fe80::1%25wlan0]:8080/status"))
	// Without brackets after a network prefix the address is labelled; the zone (an interface name) stays.
	assertEq(t, "dialing to tcp:<server-1>%wlan0:443", configured.Redact("dialing to tcp:fe80::1%wlan0:443"))
}

// A Unicode subdomain of a configured server names the server too.
func TestUnicodeSubdomainOfServer(t *testing.T) {
	r := plain([]string{"vpn.example.net"})
	assertEq(t, "[Info] handshake with <server-1> failed", r.Redact("[Info] handshake with узел.vpn.example.net failed"))
	assertEq(t, "[Debug] dial tcp <server-1>:443", r.Redact("[Debug] dial tcp УЗЕЛ.cdn.vpn.example.net:443"))
}

// Every spelling of one IPv6 host — zoned, upper case, expanded — shares one label.
func TestIPv6HostLabelByAddress(t *testing.T) {
	r := plain(nil)
	for _, url := range []string{"http://[fe80:0::1%25eth0]/a", "http://[FE80::1]/b", "http://[fe80:0:0:0:0:0:0:1]:8080/c"} {
		if out := r.Redact("GET " + url); !strings.HasPrefix(out, "GET http://<host-1>") {
			t.Error(url, out)
		}
	}
}

func TestNormalize(t *testing.T) {
	assertEq(t, "vpn.example.com", Normalize("VPN.Example.com.:443"))
	assertEq(t, "2001:db8::1", Normalize("[2001:db8::1]:443"))
	assertEq(t, "10.0.0.1", Normalize("10.0.0.1/32"))
	assertEq(t, "sub.example.com", Normalize("https://u:p@sub.example.com:8443/x?y"))
	assertEq(t, "", Normalize("ws"))
	assertEq(t, "", Normalize("0.0.0.0"))
}
