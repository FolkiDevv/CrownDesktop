package connection

import "testing"

// The telemetry's one address rule: scheme and host only when unambiguous, else only "set" (Crown
// T/telemetry/TelemetryAddressTest).

func assertParts(t *testing.T, raw, wantScheme, wantHost string) {
	t.Helper()
	scheme, host, ok := AddressParts(raw)
	if !ok || scheme != wantScheme || host != wantHost {
		t.Fatalf("%q: (%q, %q, %v), want (%q, %q)", raw, scheme, host, ok, wantScheme, wantHost)
	}
}

func assertNotReportable(t *testing.T, raws ...string) {
	t.Helper()
	for _, raw := range raws {
		if scheme, host, ok := AddressParts(raw); ok {
			t.Fatalf("%q reported as (%q, %q)", raw, scheme, host)
		}
	}
}

func TestCredentialsAURLParserWouldReadAsTheHostAreNeverReported(t *testing.T) {
	// A password of digits and '/': a URL parser reads "user" as the host, "1234" as the port.
	assertNotReportable(t,
		"https://Zq7user:1234/a/b@dns-secret.example.test/q",
		"https://Zq7user:/a/b@dns-secret.example.test/q",
		"https://u:pw@dns.example.org/secret-token-1234",
		"https://u:p@[2001:db8::1]:8443/q",
	)
}

func TestAnyAtOrPercentEncodedAtIsOnlySet(t *testing.T) {
	assertNotReportable(t,
		"https://dns.example/gh/repo@release/x",
		"https://dns.example/q?u=a@b",
		"https://dns.example/q#a@b",
		"https://al%40ice:pw.dns.example/q",
		"https://dns.example/q%40x",
		// A user name alone.
		"alice@dns.example",
		"https://alice@dns.example",
	)
	// Other percent-encoding in the path is fine.
	assertParts(t, "https://dns.example/a%20b", "https", "dns.example")
}

func TestWhitespaceControlAndNonASCIIAreOnlySet(t *testing.T) {
	assertNotReportable(t,
		"https://al ice:pw/dns.example",
		"https://dns.example/q\tx",
		"https://dns.example/q\x00",
		// U+212A KELVIN SIGN lowercases to an ASCII 'k': a look-alike of "key.example".
		"https://Key.example/dns-query",
		"https://dns.exаmple/dns-query",
		// IDN: only its punycode form.
		"https://пример.рф/dns-query",
	)
	assertParts(t, "https://xn--e1afmkfd.xn--p1ai/dns-query", "https", "xn--e1afmkfd.xn--p1ai")
}

func TestHostsMustBePlain(t *testing.T) {
	assertParts(t, "tls://[2001:db8::1]:853", "tls", "2001:db8::1")
	assertParts(t, "2001:db8::1", "", "2001:db8::1")
	assertNotReportable(t,
		"https://[fe80::1%25wlan0]/q",
		"https://[fe80::1%wlan0]/q",
		"fe80::1%wlan0",
		"dns_under.example",
		"https://alice:pa",
		"https://[2001:db8::1]x",
	)
	assertParts(t, "https://DNS.Example./dns-query", "https", "dns.example")
	assertParts(t, "8.8.8.8", "", "8.8.8.8")
	// Port, path, query and fragment are never reported.
	assertParts(t, "https://dns.example:8443/dns-query?x=1#f", "https", "dns.example")
}

func TestAddressEventForm(t *testing.T) {
	assertJSON(t, `{"scheme":"https","host":"dns.example"}`, Address("https://dns.example/q"))
	assertJSON(t, `{"host":"1.1.1.1"}`, Address("1.1.1.1"))
	assertJSON(t, `{"set":true}`, Address("https://Zq7user:1234/a/b@dns-secret.example.test/q"))
	// A list of servers is not one address.
	assertJSON(t, `{"set":true}`, Address("https://a.example/dns-query\nhttps://b.example"))
	assertJSON(t, `{"set":false}`, Address(" "))
}
