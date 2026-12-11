package redact

import (
	"strings"
	"testing"

	"golang.org/x/net/idna"
)

// No server address, subscription host or secret of the input is left in the output, whatever the text around it:
// inside a URL, in JSON with an escaped "\/", in upper case, as IDN in Unicode or punycode, IPv6 in any spelling.

const (
	leakDomain  = "edge7.leak-provider.net"
	leakIPv4    = "198.51.100.23"
	leakIPv6    = "2001:db8:0:0:17::5"
	leakIDN     = "узел.утечка-тест.рф"
	leakLabel   = "mybox42"
	leakSubHost = "panel.leak-subs.io"
	leakSub     = "https://" + leakSubHost + "/api/v1/client/subscribe?token=Qx7LeakToken42"
	leakLong    = "Sup3r-Leak-Passw0rd"
	leakUUID    = "4c3a1f2e-9b8d-4e7f-a6b5-c4d3e2f1a0b9"
	leakDigits  = "98765432"
	leakShort   = "qz7x"
)

func leakRedactor() *Redactor {
	servers := concat(
		ServerNames(leakDomain, `{"type":"vless","server":"`+leakDomain+`","uuid":"`+leakUUID+`"}`),
		ServerNames(leakIPv4, `{"type":"shadowsocks","server":"`+leakIPv4+`","password":"`+leakLong+`"}`),
		ServerNames("["+leakIPv6+"]:443", "{}"),
		ServerNames(leakIDN, "{}"),
		ServerNames(leakLabel, "{}"),
	)
	return New(servers, []string{leakSub}, []string{leakLong, leakUUID, leakDigits, leakShort}, nil, nil)
}

// leakSpellings are the ways an item may be written in a log, each with every form that must not be left.
func leakSpellings(t testing.TB) (spellings []string, forbidden []string) {
	punycode, err := idna.ToASCII(leakIDN)
	if err != nil {
		t.Fatal(err)
	}
	groups := ipv6Groups(CanonicalIPv6(leakIPv6))
	ipv6 := ipv6Spellings(groups)
	spellings = []string{
		leakDomain, strings.ToUpper(leakDomain), "cdn." + leakDomain, "Cdn." + strings.ToUpper(leakDomain),
		leakIPv4,
		ipv6[0], ipv6[1], ipv6[2], strings.ToUpper(ipv6[2]),
		leakIDN, strings.ToUpper(leakIDN), punycode, strings.ToUpper(punycode),
		leakLabel, strings.ToUpper(leakLabel),
		leakSubHost, strings.ToUpper(leakSubHost),
		leakLong, strings.ToUpper(leakLong), leakUUID, strings.ToUpper(leakUUID), leakDigits, leakShort,
		strings.ToUpper(leakShort),
	}
	forbidden = append([]string{leakDomain, leakIPv4, leakIDN, punycode, leakLabel, leakSubHost, "leak-subs",
		"leak-provider", "Qx7LeakToken42", leakLong, leakUUID, leakDigits, leakShort}, ipv6...)
	return spellings, forbidden
}

// leakContexts put an item somewhere in a line; %s is the item.
var leakContexts = []string{
	"[Info] connect to %s failed",
	"[Info] dial tcp %s:443: i/o timeout",
	"[Debug] dialing to tcp:%s:443",
	"[Debug] dial tcp [%s]:443: connection refused",
	"[Info] handshake with %s, retry",
	"[Info] GET https://%s/path?x=1 -> 502",
	"[Info] GET https://user:pw@%s:8443/x failed",
	"[Info] url test http://%s failed",
	"[Info] GET https://example.org/sub/%s/x",
	"[Info] fetch https://u:%s@example.org/",
	`{"remote":"https:\/\/%s\/dns-query"}`,
	`{"note":"bad value %s here","n":1}`,
	`{"server":"%s","server_port":443}`,
	"[Warn] password=%s rejected",
	"[Warn] auth failed: %s.",
	"[Info] (%s)",
	"[Info] '%s'",
	"[Info] user@%s connected",
	"[Info] subscription: fetching " + leakSub + " for %s",
}

func TestNothingOfTheInputIsLeft(t *testing.T) {
	spellings, forbidden := leakSpellings(t)
	r := leakRedactor()
	for _, context := range leakContexts {
		for _, item := range spellings {
			line := strings.ReplaceAll(context, "%s", item)
			out := r.Redact(line)
			lower := strings.ToLower(out)
			for _, f := range forbidden {
				if strings.Contains(lower, strings.ToLower(f)) {
					t.Errorf("left %q of %q:\n  in  %s\n  out %s", f, item, line, out)
				}
			}
			if strings.ContainsAny(out, "\uE000\uE001") {
				t.Errorf("placeholder left: %s", out)
			}
		}
	}
	// The same in a JSON document and in a whole text.
	for _, item := range spellings {
		out := strings.ToLower(r.RedactJSON(`{"a":"` + item + `","b":["x ` + item + `"],"` + item + `":1}`))
		for _, f := range forbidden {
			if strings.Contains(out, strings.ToLower(f)) {
				t.Errorf("left %q of %q in JSON: %s", f, item, out)
			}
		}
	}
}

// FuzzNothingIsLeft puts an item between any texts, separated by spaces: none of it may be left.
func FuzzNothingIsLeft(f *testing.F) {
	spellings, forbidden := leakSpellings(f)
	f.Add("[Info] connect to", "failed", 0)
	f.Add(`{"url":"https:\/\/`, `\/x"}`, 5)
	f.Add("tcp:", ":443", 3)
	f.Add("https://u:p@", "/x", 10)
	f.Add("password=", ";", 17)
	r := leakRedactor()
	f.Fuzz(func(t *testing.T, before, after string, which int) {
		if strings.ContainsAny(before+after, "\r\n") {
			return
		}
		if which < 0 {
			which = -which
		}
		item := spellings[which%len(spellings)]
		out := strings.ToLower(r.Redact(before + " " + item + " " + after))
		// What the input held already is no leak of this item.
		in := strings.ToLower(before + after)
		for _, form := range forbidden {
			form = strings.ToLower(form)
			if strings.Contains(out, form) && !strings.Contains(in, form) {
				t.Fatalf("left %q of %q in %q", form, item, out)
			}
		}
	})
}

func TestLogRedactor(t *testing.T) {
	l := LogRedactor{}
	assertEq(t, "GET https://<redacted>@example.com/<redacted> ok", l.Redact("GET https://user:pw@example.com/path?q=1 ok"))
	assertEq(t, `{"password": "<redacted>", "uuid":"<redacted>"}`, l.Redact(`{"password": "x y", "uuid":"`+uuid+`"}`))
	assertEq(t, `"secrets":["<redacted>"] auth={<redacted>}`, l.Redact(`"secrets":["a","b"] auth={"u":"v"}`))
	assertEq(t, `server=<redacted> "sni":"<redacted>"`, l.Redact(`server=vpn.example.com "sni":"front.example.com"`))
	assertEq(t, `"wifi_ssid": ["<redacted>"] SSID=<redacted>, BSSID=<redacted>`, l.Redact(`"wifi_ssid": ["Home", "Work"] SSID=Home, BSSID=aa:bb`))
	assertEq(t, "id <uuid> key <key> word abcdefghijklmnopqrstuvwxyzabcdefgh", l.Redact("id "+uuid+" key "+publicKey+" word abcdefghijklmnopqrstuvwxyzabcdefgh"))
	assertEq(t, "to <ip>, 10.0.0.1, 192.168.1.1, 999.1.1.1, 1.2.3.4.5", l.Redact("to 8.8.8.8, 10.0.0.1, 192.168.1.1, 999.1.1.1, 1.2.3.4.5"))
	assertEq(t, "v6 <ip> fe80::1 ::1 12:30:45", l.Redact("v6 2a00:1450::1 fe80::1 ::1 12:30:45"))
	// The destinations only with HideDestinations, and only in connection and DNS lines.
	assertEq(t, "dns: lookup www.example.com", l.Redact("dns: lookup www.example.com"))
	hide := LogRedactor{HideDestinations: true}
	assertEq(t, "dns: lookup <domain>.com", hide.Redact("dns: lookup www.example.com."))
	assertEq(t, "loaded geosite.dat", hide.Redact("loaded geosite.dat"))
	assertEq(t, "a\nb\nc\n", hide.RedactText("a\r\nb\rc\n"))
}
