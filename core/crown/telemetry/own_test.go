package telemetry

import (
	"regexp"
	"strings"
	"testing"
)

// Own subscriptions and their identity pairs (Crown OwnSubscriptionsTest; the HWID headers are the client's, #103).

// domains are the hashes as the core gets them: through the build's own check.
var domains = func() []string {
	values, err := ParseBuildValues("https://t.example.org", " Example.org ,sub.example.org., 10.0.2.2,[0:0::1]", "")
	if err != nil {
		panic(err)
	}
	return ParseConfig(values.URL, values.Domains, values.Keys).DomainHashes
}()

func TestTheBuildCarriesOnlyHashes(t *testing.T) {
	built := mustParse(t, "https://t.example.org", "example.org,sub.example.org", "").Domains
	if strings.Contains(built, "example") || built != DomainHash("example.org")+","+DomainHash("sub.example.org") {
		t.Fatal(built)
	}
	if len(domains) != 4 {
		t.Fatal(domains)
	}
}

func TestHostHashIsSha256OfThePrefixedHost(t *testing.T) {
	// printf 'crown-domain:example.org' | sha256sum
	if got := DomainHash("example.org"); got != "7136626caeb8dac9a9b8037fe1c1decefc784821b3217b0cb87c16e627c258b1" {
		t.Fatal(got)
	}
}

func TestOnlyTheExactHostIsOwn(t *testing.T) {
	for u, own := range map[string]bool{
		"https://example.org/AbCd1234":          true,
		"https://EXAMPLE.org:8443/AbCd1234":     true,
		"http://sub.example.org./AbCd1234":      true,
		"https://user:pw@example.org/AbCd1234":  true,
		"https://cdn.example.org/AbCd1234":      false, // subdomains of a listed host are not own
		"http://a.sub.example.org/AbCd1234":     false,
		"https://org/AbCd1234":                  false, // neither is the parent
		"https://notexample.org/AbCd1234":       false,
		"https://example.org.evil.net/AbCd1234": false,
		"https://example.org@evil.net/AbCd1234": false,
		"https://evil.net/example.org":          false,
		"content://example.org/AbCd1234":        false,
		"not a url":                             false,
		`https://evil.net\@example.org/x`:       false,
	} {
		if IsOwn(u, domains) != own {
			t.Fatalf("%s: own %v", u, !own)
		}
	}
	if IsOwn("https://example.org/AbCd1234", nil) {
		t.Fatal("own without hashes")
	}
}

func TestIPLiteralsMatchOnlyThemselves(t *testing.T) {
	for u, own := range map[string]bool{
		"http://10.0.2.2:24150/AbCd1234":   true,
		"http://110.0.2.2/AbCd1234":        false,
		"http://127.0.0.1:24150/AbCd1234":  false,
		"https://[0:0::1]:8443/AbCd1234":   true,
		"https://[::1]/AbCd1234":           true,
		"https://[::2]/AbCd1234":           false,
		"https://[::ffff:10.0.2.2]/AbCd12": true,
	} {
		if IsOwn(u, domains) != own {
			t.Fatalf("%s: own %v", u, !own)
		}
	}
	if IsOwn("http://10.0.2.2/AbCd1234", []string{DomainHash("0.2.2")}) {
		t.Fatal("a suffix of an IP literal matched")
	}
}

// The build hashes a host as a URL's host is normalized, or a host from the build would never match.
func TestBuildHostsAreNormalizedLikeURLHosts(t *testing.T) {
	for _, literal := range []string{"0:0:0::1", "2001:DB8:0:0:1:0:0:1", "2001:db8::0:1", "fe80:0:0:0:0:0:0:0", "::",
		"::ffff:10.0.2.2", "1:2:3:4:5:6:7:8"} {
		if HostOf("http://["+literal+"]/") != NormalizeHost("["+literal+"]") || NormalizeHost("["+literal+"]") == "" {
			t.Fatal(literal)
		}
	}
	if NormalizeHost("[2001:DB8:0:0:1:0:0:1]") != "2001:db8::1:0:0:1" || NormalizeHost("::ffff:10.0.2.2") != "10.0.2.2" {
		t.Fatal(NormalizeHost("[2001:DB8:0:0:1:0:0:1]"))
	}
	if NormalizeHost(" Example.ORG. ") != "example.org" {
		t.Fatal(NormalizeHost(" Example.ORG. "))
	}
	for _, bad := range []string{"*.example.org", ".example.org", "[::g]", "fe80::1%eth0"} {
		if NormalizeHost(bad) != "" {
			t.Fatal(bad)
		}
	}
}

func TestShortUUIDIsTheLastSegmentOrTheOneBeforeAClientType(t *testing.T) {
	for u, want := range map[string]string{
		"https://example.org/AbCd1234":               "AbCd1234",
		"https://example.org/sub/AbCd1234/":          "AbCd1234",
		"https://example.org/AbCd1234/v2ray-json":    "AbCd1234",
		"https://example.org/AbCd1234/Singbox?x=1#f": "AbCd1234",
		"https://example.org/":                       "",
		"https://example.org/a%20b":                  "",
	} {
		if got := ShortUUID(u); got != want {
			t.Fatalf("%s: %q", u, got)
		}
	}
}

func TestHashIsSha256OfThePrefixedShortUUID(t *testing.T) {
	// printf 'crown-telemetry:AbCdEf0123456789' | sha256sum
	if got := SubHash("AbCdEf0123456789"); got != "7b49049237ebf78448b0df3c825ff0c27ed43bc3be4a88ee34726225e1507620" {
		t.Fatal(got)
	}
}

func TestTwoOwnSubscriptionsAndAForeignOneGiveTwoPairs(t *testing.T) {
	pairs := Identities([]Subscription{
		{"https://example.org/AAAA1111", "HWID-000001"},
		{"https://foreign.net/BBBB2222", "HWID-00000F"},
		{"https://sub.example.org/CCCC3333/json", "HWID-000002"},
		{"https://example.org/AAAA1111", "HWID-000001"},
		{"https://example.org/", "HWID-000003"},
		{"https://example.org/DDDD4444", ""},
		{"https://example.org/EEEE5555", "bad\nvalue"},
	}, domains)
	want := []Identity{{SubHash("AAAA1111"), "HWID-000001"}, {SubHash("CCCC3333"), "HWID-000002"}}
	if len(pairs) != 2 || pairs[0] != want[0] || pairs[1] != want[1] {
		t.Fatal(pairs)
	}
	hex64 := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for _, pair := range pairs {
		if !hex64.MatchString(pair.Sub) {
			t.Fatal(pair)
		}
	}
}

func TestAtMost16Pairs(t *testing.T) {
	var subs []Subscription
	for i := range 20 {
		subs = append(subs, Subscription{URL: "https://example.org/Sub" + strings.Repeat("x", i+1), HWID: "HWID-000001"})
	}
	if pairs := Identities(subs, domains); len(pairs) != MaxIdentities || pairs[0].Sub != SubHash("Subx") {
		t.Fatal(len(pairs))
	}
}
