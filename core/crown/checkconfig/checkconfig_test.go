package checkconfig

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The scenarios of SimpleConfigTest.kt in FolkiDevv/Crown, one test per Kotlin test.

type fields struct {
	version, allowed, blocked, dns, keywords, timeHosts string
}

func config(change func(*fields)) string {
	f := fields{
		version:   "2",
		allowed:   `["https://ya.ru/", "https://vk.com"]`,
		blocked:   `["https://www.google.com/generate_204"]`,
		dns:       `["77.88.8.8", "https://common.dot.dns.yandex.net/dns-query"]`,
		keywords:  `["БС", "LTE"]`,
		timeHosts: `["ya.ru"]`,
	}
	if change != nil {
		change(&f)
	}
	return fmt.Sprintf(`{
  "version": %s,
  "probes": { "allowed": %s, "blocked": %s },
  "whitelistDns": %s,
  "wlKeywords": %s,
  "timeHosts": %s,
  "comment": "unknown keys are ignored"
}`, f.version, f.allowed, f.blocked, f.dns, f.keywords, f.timeHosts)
}

func mustParse(t *testing.T, text string) Config {
	t.Helper()
	parsed, err := Parse([]byte(text))
	if err != nil {
		t.Fatalf("refused: %v\n%s", err, text)
	}
	return parsed
}

func assertRefused(t *testing.T, text string) {
	t.Helper()
	if parsed, err := Parse([]byte(text)); err == nil {
		t.Errorf("accepted %+v:\n%s", parsed, text)
	}
}

func assertList(t *testing.T, name string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", name, got, want)
	}
}

func TestParsesAValidConfig(t *testing.T) {
	parsed := mustParse(t, config(nil))
	if parsed.Version != 2 {
		t.Errorf("Version = %d, want 2", parsed.Version)
	}
	assertList(t, "ProbesAllowed", parsed.ProbesAllowed, "https://ya.ru/", "https://vk.com")
	assertList(t, "ProbesBlocked", parsed.ProbesBlocked, "https://www.google.com/generate_204")
	assertList(t, "WhitelistDNS", parsed.WhitelistDNS, "77.88.8.8", "https://common.dot.dns.yandex.net/dns-query")
	assertList(t, "WLKeywords", parsed.WLKeywords, "БС", "LTE")
	assertList(t, "TimeHosts", parsed.TimeHosts, "ya.ru")
}

func TestEntriesAreTrimmedAndKeptOnce(t *testing.T) {
	parsed := mustParse(t, config(func(f *fields) { f.keywords = `[" БС ", "БС", "LTE"]` }))
	assertList(t, "WLKeywords", parsed.WLKeywords, "БС", "LTE")
}

func TestBundledConfigIsValid(t *testing.T) {
	file, err := os.ReadFile("config.json")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(file, bundledJSON) {
		t.Fatal("the embedded copy differs from config.json")
	}
	if strings.Contains(string(file), "\r") {
		t.Error("config.json has CRLF line ends: the Crown copy has LF (.gitattributes keeps it -text)")
	}
	bundled := mustParse(t, string(file))
	if !reflect.DeepEqual(Bundled(), bundled) {
		t.Errorf("Bundled() = %+v, want %+v", Bundled(), bundled)
	}
	if bundled.Version < 1 || len(bundled.ProbesAllowed) == 0 || len(bundled.ProbesBlocked) == 0 ||
		len(bundled.WhitelistDNS) == 0 || len(bundled.WLKeywords) == 0 || len(bundled.TimeHosts) == 0 {
		t.Errorf("incomplete bundled config: %+v", bundled)
	}
}

func TestBundledListsAreTheCallersOwn(t *testing.T) {
	Bundled().WLKeywords[0] = "changed"
	if Bundled().WLKeywords[0] == "changed" {
		t.Error("a change to the lists of Bundled() reached the embedded copy")
	}
}

// bundledKeywordsMarkObkhodServers matches server names with WhitelistKeywords, which is ported separately (#19);
// here only the keyword it relies on is checked.
func TestBundledKeywordsHoldObkhod(t *testing.T) {
	if !slices.Contains(Bundled().WLKeywords, "Обход") {
		t.Errorf("WLKeywords = %q, want Обход among them", Bundled().WLKeywords)
	}
}

func TestDamagedJSONIsRefused(t *testing.T) {
	valid := config(nil)
	for _, text := range []string{"", "not json", valid[:len(valid)-10], "[]", `"text"`, "<html>404</html>"} {
		assertRefused(t, text)
	}
}

func TestIncompleteConfigIsRefused(t *testing.T) {
	assertRefused(t, `{"version": 1}`)
	assertRefused(t, strings.Replace(config(nil), `"wlKeywords"`, `"keywords"`, 1))
	assertRefused(t, strings.Replace(config(nil), `"timeHosts"`, `"hosts"`, 1))
	assertRefused(t, strings.Replace(config(nil), `"probes"`, `"checks"`, 1))
	assertRefused(t, config(func(f *fields) { f.allowed = "[]" }))
	assertRefused(t, config(func(f *fields) { f.blocked = "[]" }))
	assertRefused(t, config(func(f *fields) { f.dns = "[]" }))
	assertRefused(t, config(func(f *fields) { f.keywords = "[]" }))
	assertRefused(t, config(func(f *fields) { f.timeHosts = "[]" }))
}

func TestWrongTypesAndValuesAreRefused(t *testing.T) {
	for _, change := range []func(*fields){
		func(f *fields) { f.version = "0" },
		func(f *fields) { f.version = "-3" },
		func(f *fields) { f.version = `"2"` },
		func(f *fields) { f.version = "1.5" },
		func(f *fields) { f.allowed = `"https://ya.ru"` },
		func(f *fields) { f.allowed = `["http://ya.ru"]` },
		func(f *fields) { f.allowed = `["https://ya.ru/?id=123"]` },
		func(f *fields) { f.allowed = `["https://user@ya.ru"]` },
		func(f *fields) { f.allowed = `["https://"]` },
		func(f *fields) { f.blocked = `[1, 2]` },
		func(f *fields) { f.dns = `["77.88.8.8, 77.88.8.1"]` },
		func(f *fields) { f.dns = `["  "]` },
		func(f *fields) { f.keywords = `["БС", ""]` },
		func(f *fields) { f.keywords = `["БС", null]` },
		func(f *fields) { f.timeHosts = `["https://ya.ru"]` },
		func(f *fields) { f.timeHosts = `["ya.ru/path"]` },
	} {
		assertRefused(t, config(change))
	}
	tooMany := make([]string, MaxItems+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf(`"k%d"`, i+1)
	}
	assertRefused(t, config(func(f *fields) { f.keywords = "[" + strings.Join(tooMany, ",") + "]" }))
	assertRefused(t, config(func(f *fields) { f.keywords = `["` + strings.Repeat("x", MaxItemLength+1) + `"]` }))
}

func TestDNSServersMustBeUsableByTheRouteDNSSettings(t *testing.T) {
	for _, ok := range []string{
		"77.88.8.8", "udp://77.88.8.1:53", "tcp://77.88.8.8", "tls://common.dot.dns.yandex.net",
		"quic://dns.example.org:853", "https://common.dot.dns.yandex.net/dns-query", "h3://dns.example.org/q",
		"https://77.88.8.8/dns-query", "[2a02:6b8::feed:0ff]:53", "2a02:6b8::feed:0ff", "dns.example.org",
	} {
		if !IsDNSServer(ok) {
			t.Errorf("IsDNSServer(%q) = false", ok)
		}
	}
	for _, bad := range []string{
		"https://", "udp://", "https:///dns-query", "tls://host/path", "local", "localhost", "dhcp://auto",
		"ftp://77.88.8.8", "77.88.8.256", "1.2.3", "77.88.8.8:0", "77.88.8.8:70000", "77.88.8.8:", "[2a02:6b8::1",
		"[2a02:6b8::1]x", "[77.88.8.8]", "-bad-.example.org", "a, b",
	} {
		if IsDNSServer(bad) {
			t.Errorf("IsDNSServer(%q) = true", bad)
		}
	}
	assertRefused(t, config(func(f *fields) { f.dns = `["https://"]` }))
	assertRefused(t, config(func(f *fields) { f.dns = `["77.88.8.8", "local"]` }))
}

func TestTheClientDNSParserCanRefuseAnEntry(t *testing.T) {
	text := []byte(config(func(f *fields) { f.dns = `["77.88.8.8", "dns.example.org"]` }))
	if _, err := ParseWith(text, nil); err != nil {
		t.Errorf("refused without a client parser: %v", err)
	}
	if _, err := ParseWith(text, func(s string) bool { return s != "dns.example.org" }); err == nil {
		t.Error("accepted an entry the client parser refuses")
	}
}

func TestANewerStoredCopyWinsOverTheBundledOne(t *testing.T) {
	bundled := mustParse(t, config(func(f *fields) { f.version = "3" }))
	stored := func(version string) *Config {
		parsed := mustParse(t, config(func(f *fields) { f.version, f.keywords = version, `["WL"]` }))
		return &parsed
	}
	newer := stored("4")
	for _, c := range []struct {
		name   string
		stored *Config
		want   Config
	}{
		{"newer", newer, *newer},
		{"older", stored("2"), bundled},
		{"same", stored("3"), bundled},
		{"none", nil, bundled},
	} {
		if got := Choose(bundled, c.stored); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: Choose = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestRefusedDownloadKeepsThePreviousConfig(t *testing.T) {
	// What the update does with a download: a refused text never replaces the copy in effect.
	previous := mustParse(t, config(func(f *fields) { f.version = "5" }))
	text := strings.Replace(config(func(f *fields) { f.version = "6" }), `"wlKeywords"`, `"x"`, 1)
	var downloaded *Config
	if parsed, err := Parse([]byte(text)); err == nil {
		t.Fatalf("accepted %+v", parsed)
	}
	if got := Choose(previous, downloaded); !reflect.DeepEqual(got, previous) {
		t.Errorf("Choose = %+v, want %+v", got, previous)
	}
	mustParse(t, config(func(f *fields) { f.version = "6" }))
}
