package telemetry

import (
	"encoding/base64"
	"strings"
	"testing"
)

// The build-time check of the telemetry values (Crown TelemetryBuildValuesTest).

var key32 = base64.RawURLEncoding.EncodeToString(func() []byte {
	b := make([]byte, 32)
	for i := range b {
		b[i] = byte(i * 7)
	}
	return b
}())

func failure(t *testing.T, rawURL, domains, keys string) string {
	t.Helper()
	_, err := ParseBuildValues(rawURL, domains, keys)
	if err == nil {
		t.Fatalf("expected the build to fail for url=%q domains=%q keys=%q", rawURL, domains, keys)
	}
	return err.Error()
}

func mustParse(t *testing.T, rawURL, domains, keys string) BuildValues {
	t.Helper()
	values, err := ParseBuildValues(rawURL, domains, keys)
	if err != nil {
		t.Fatal(err)
	}
	return values
}

func contains(t *testing.T, message, part string) {
	t.Helper()
	if !strings.Contains(message, part) {
		t.Fatalf("%q does not say %q", message, part)
	}
}

func TestNoAddressIsNoTelemetry(t *testing.T) {
	if values := mustParse(t, "", "", ""); values != (BuildValues{}) {
		t.Fatal(values)
	}
	// Desktop: without an address the domains still answer CrownTelemetryIsOwn; the keys go.
	values := mustParse(t, "  ", "example.org", "k1:"+key32)
	if values.URL != "" || values.Keys != "" || values.Domains != DomainHash("example.org") {
		t.Fatal(values)
	}
	if ParseConfig(values.URL, values.Domains, values.Keys).Configured() {
		t.Fatal("configured without an address")
	}
	contains(t, failure(t, "", "*.example.org", ""), "entry 1")
}

func TestHTTPAddressFailsTheBuild(t *testing.T) {
	for _, u := range []string{"http://t.example.org", "t.example.org", "ftp://t.example.org"} {
		contains(t, failure(t, u, "example.org", ""), "https://")
	}
}

func TestAddressNeedsAHostAndNoPath(t *testing.T) {
	contains(t, failure(t, "https://", "example.org", ""), "CROWN_TELEMETRY_URL")
	contains(t, failure(t, "https://t.example.org/v1", "example.org", ""), "path")
	contains(t, failure(t, "https://t.example.org/?a=1", "example.org", ""), "query")
	contains(t, failure(t, "https://user:pw@t.example.org", "example.org", ""), "user")
	contains(t, failure(t, "https://bad_host.example.org", "example.org", ""), "host")
}

func TestMessagesNeverRepeatTheValue(t *testing.T) {
	message := failure(t, "http://secret-host.example.org", "example.org", "")
	if strings.Contains(message, "secret-host") {
		t.Fatal(message)
	}
	contains(t, message, "CROWN_TELEMETRY_URL")
}

func TestAddressIsNormalized(t *testing.T) {
	for raw, want := range map[string]string{
		"HTTPS://T.Example.org/":      "https://t.example.org",
		"https://t.example.org.:8443": "https://t.example.org:8443",
		"https://10.0.2.2:24100":      "https://10.0.2.2:24100",
		"https://[::1]:8443":          "https://[::1]:8443",
	} {
		if got := mustParse(t, raw, "example.org", "").URL; got != want {
			t.Fatalf("%s: %s", raw, got)
		}
	}
}

func TestDomainsAreRequiredAndChecked(t *testing.T) {
	const u = "https://t.example.org"
	contains(t, failure(t, u, "", ""), "CROWN_TELEMETRY_DOMAINS")
	contains(t, failure(t, u, " , ", ""), "CROWN_TELEMETRY_DOMAINS")
	contains(t, failure(t, u, "exa mple.org", ""), "entry 1")
	contains(t, failure(t, u, "example.org,пример.рф", ""), "entry 2")
	// No wildcards: only the exact host counts, and a leading dot does not mean "with subdomains".
	contains(t, failure(t, u, "*.example.org", ""), "entry 1")
	contains(t, failure(t, u, "example.org,.x.io", ""), "entry 2")
	// Not 64 hex digits, and no host name either (a label is at most 63 characters).
	contains(t, failure(t, u, strings.Repeat("a", 64)+"0", ""), "entry 1")
	contains(t, failure(t, u, strings.Repeat("g", 64), ""), "entry 1")
	if message := failure(t, u, "secret-host.example.org,bad host", ""); strings.Contains(message, "secret-host") {
		t.Fatal(message)
	}
}

func TestDomainsBecomeHashesOfTheExactHosts(t *testing.T) {
	values := mustParse(t, "https://t.example.org", " Example.org ,sub.example.net.,example.org,[0:0::1],10.0.2.2", "")
	want := strings.Join([]string{DomainHash("example.org"), DomainHash("sub.example.net"), DomainHash("::1"),
		DomainHash("10.0.2.2")}, ",")
	if values.Domains != want {
		t.Fatal(values.Domains)
	}
	// A hash passes as it is (lowercased), and a host and its hash are one entry.
	given := DomainHash("sub.example.org")
	if got := mustParse(t, "https://t.example.org", " "+strings.ToUpper(given)+" ", "").Domains; got != given {
		t.Fatal(got)
	}
	if got := mustParse(t, "https://t.example.org", given+",sub.example.org", "").Domains; got != given {
		t.Fatal(got)
	}
}

func TestKeysAreAtMostTwoOf32Bytes(t *testing.T) {
	const u = "https://t.example.org"
	if got := mustParse(t, u, "example.org", " k1:"+key32+" , k2:"+key32+"= ").Keys; got != "k1:"+key32+",k2:"+key32 {
		t.Fatal(got)
	}
	if got := mustParse(t, u, "example.org", "").Keys; got != "" {
		t.Fatal(got)
	}
	contains(t, failure(t, u, "example.org", "k1:"+key32+",k2:"+key32+",k3:"+key32), "at most 2")
	short := base64.URLEncoding.EncodeToString(make([]byte, 31))
	contains(t, failure(t, u, "example.org", "k1:"+short), "32 bytes")
	contains(t, failure(t, u, "example.org", key32), "kid:base64url")
	contains(t, failure(t, u, "example.org", "k1:a+b/"), "base64url")
	contains(t, failure(t, u, "example.org", "k1:"+key32+",k1:"+key32), "repeats")
	contains(t, failure(t, u, "example.org", "k 1:"+key32), "kid")
}

func TestConfigParsesTheBuildValues(t *testing.T) {
	key := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("\x01", 32)))
	ip, name := DomainHash("10.0.2.2"), DomainHash("example.org")
	// A plain host or a broken hash is skipped: the build only ever links hashes.
	config := ParseConfig("https://10.0.2.2:24100", ip+", "+strings.ToUpper(name)+",example.org,"+ip[1:]+","+ip,
		"k1:"+key+",bad,k2:AAAA")
	if !config.Configured() || config.URL != "https://10.0.2.2:24100" {
		t.Fatal(config.URL)
	}
	if strings.Join(config.DomainHashes, ",") != ip+","+name {
		t.Fatal(config.DomainHashes)
	}
	if len(config.Keys) != 1 || config.Keys[0].Kid != "k1" || len(config.Keys[0].Key) != 32 {
		t.Fatal(config.Keys)
	}
	if got := ParseConfig("https://T.example.org", "", "").URL; got != "https://t.example.org" {
		t.Fatal(got)
	}
	if ParseConfig("", name, "").Configured() || ParseConfig("http://t.example.org", name, "").Configured() {
		t.Fatal("configured without an https address")
	}
}
