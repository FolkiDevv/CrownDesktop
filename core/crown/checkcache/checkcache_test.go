package checkcache

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

// The scenarios of MemberVerdictCacheTest.kt in FolkiDevv/Crown. The Kotlin tests build the member with the client's
// builder; here the member is the text the desktop client sends (generate.cpp, IsValid): compact JSON with one
// outbound and the log level.

func member(server string, port int, logLevel string) string {
	return fmt.Sprintf(`{"log":{"level":%q},"outbounds":[{"server":%q,"server_port":%d,"type":"socks"}]}`,
		logLevel, server, port)
}

func socks() string { return member("203.0.113.10", 1080, "warn") }

// core counts the checks; answer is what the core says.
type core struct {
	answer string
	calls  atomic.Int32
}

func (c *core) check() string {
	c.calls.Add(1)
	return c.answer
}

func TestChangingAMemberFieldChangesTheKey(t *testing.T) {
	before := KeyOf(KindSingBox, socks())
	if before == KeyOf(KindSingBox, member("203.0.113.10", 1081, "warn")) {
		t.Error("a changed port kept the key")
	}
	// The key is the text alone: the same member built again keeps its verdict.
	if before != KeyOf(KindSingBox, socks()) {
		t.Error("the same text changed the key")
	}
}

func TestAGlobalSettingTheCheckCarriesChangesTheKey(t *testing.T) {
	if KeyOf(KindSingBox, member("203.0.113.10", 1080, "warn")) == KeyOf(KindSingBox, member("203.0.113.10", 1080, "debug")) {
		t.Error("a changed log level kept the key")
	}
}

func TestTheKindIsPartOfTheKey(t *testing.T) {
	if KeyOf(KindSingBox, "{}") == KeyOf(KindXray, "{}") {
		t.Error("the kind is not in the key")
	}
	// The zero byte separates the kind from the text.
	if KeyOf("ab", "c") == KeyOf("a", "bc") {
		t.Error("the kind and the text run together")
	}
}

func TestARejectedMemberStaysRejectedWithoutAskingTheCoreAgain(t *testing.T) {
	cache := New(Capacity)
	c := &core{answer: "bad member"}
	if got := cache.Verdict(KindSingBox, socks(), c.check); got != "bad member" {
		t.Fatalf("verdict = %q", got)
	}
	c.answer = ""
	if got := cache.Verdict(KindSingBox, socks(), c.check); got != "bad member" {
		t.Errorf("second verdict = %q", got)
	}
	if got, ok := cache.Cached(KindSingBox, socks()); !ok || got != "bad member" {
		t.Errorf("cached = %q, %v", got, ok)
	}
	if n := c.calls.Load(); n != 1 {
		t.Errorf("core called %d times", n)
	}
}

func TestAValidMemberIsNotCheckedAgainButAChangedOneIs(t *testing.T) {
	cache := New(Capacity)
	c := &core{}
	for range 2 {
		if got := cache.Verdict(KindSingBox, socks(), c.check); got != "" {
			t.Fatalf("verdict = %q", got)
		}
	}
	if n := c.calls.Load(); n != 1 {
		t.Errorf("core called %d times", n)
	}
	if got, ok := cache.Cached(KindSingBox, socks()); !ok || got != "" {
		t.Errorf("cached = %q, %v", got, ok)
	}

	c.answer = "changed and bad"
	if got := cache.Verdict(KindSingBox, member("203.0.113.11", 1080, "warn"), c.check); got != "changed and bad" {
		t.Errorf("changed verdict = %q", got)
	}
	if n := c.calls.Load(); n != 2 {
		t.Errorf("core called %d times", n)
	}
}

func TestAConfigThatNamesAFileIsAlwaysChecked(t *testing.T) {
	cache := New(Capacity)
	config := `{"outbounds":[{"type":"socks","tls":{"certificate_path":"/data/cert.pem"}}]}`
	c := &core{answer: "no such file"}
	if got := cache.Verdict(KindSingBox, config, c.check); got != "no such file" {
		t.Fatalf("verdict = %q", got)
	}
	c.answer = ""
	if got := cache.Verdict(KindSingBox, config, c.check); got != "" {
		t.Errorf("second verdict = %q", got)
	}
	if n := c.calls.Load(); n != 2 {
		t.Errorf("core called %d times", n)
	}
	if _, ok := cache.Cached(KindSingBox, config); ok {
		t.Error("kept a verdict on a config that names a file")
	}
	if cache.Len() != 0 {
		t.Errorf("len = %d", cache.Len())
	}

	for _, refused := range []string{
		`{"outbounds":[{"tls":{"certificateFile":"a.pem"}}]}`,
		// The core reads JSON keys in any case.
		`{"outbounds":[{"tls":{"certificatefile":"a.pem"}}]}`,
		`{"outbounds":[{"tls":{"certificate_PATH":"a.pem"}}]}`,
		`{"outbounds":[{"tls":{"KEYFILE":"a.pem"}}]}`,
		// The client sends compact JSON, but JSON allows whitespace around the colon.
		`{"outbounds":[{"tls":{"key_path" : "a.pem"}}]}`,
		"{\"outbounds\":[{\"tls\":{\"keyFile\"\n:\t\"a.pem\"}}]}",
		// v2ray-plugin reads the certificate file named in plugin_opts.
		`{"outbounds":[{"type":"shadowsocks","plugin":"v2ray-plugin","plugin_opts":"tls;host=x;cert=C:/ca.pem"}]}`,
	} {
		if Cacheable(KindXray, refused) {
			t.Errorf("cacheable: %s", refused)
		}
	}
	for _, accepted := range []string{
		`{"outbounds":[{"certificate_profile":"x"}]}`,
		`{"outbounds":[{"PROFILE":"x"}]}`,
		// A boolean under such a key names no file.
		`{"outbounds":[{"tcp_multi_path":true}]}`,
		// A value that merely ends in "file" is not a key.
		`{"outbounds":[{"tag":"file"}]}`,
	} {
		if !Cacheable(KindSingBox, accepted) {
			t.Errorf("not cacheable: %s", accepted)
		}
	}
}

func TestAFullConfigIsAlwaysChecked(t *testing.T) {
	for _, c := range []struct {
		kind, config string
		cacheable    bool
	}{
		{KindXray, `{"outbounds":[{"protocol":"vless"}]}`, true},
		{KindXray, `{"log":{"loglevel":"warning"},"Outbounds":[]}`, true},
		{KindXray, `{"outbounds":[],"routing":{"rules":[{"ip":["geoip:ru"]}]}}`, false},
		{KindXray, `{"outbounds":[],"dns":{}}`, false},
		{KindXray, `{"endpoints":[]}`, false},
		{KindSingBox, `{"endpoints":[{"type":"wireguard"}],"log":{"level":"warn"}}`, true},
		{KindSingBox, `{"outbounds":[],"route":{"rule_set":[{"type":"local","path":"a.srs"}]}}`, false},
		// Not a JSON object: nothing to tell what the check reads.
		{KindSingBox, `not json`, false},
		{KindSingBox, `[]`, false},
		{KindSingBox, `null`, false},
		{KindSingBox, `{"outbounds":[{"type":"shadowsocks","plugin":"v2ray-plugin","plugin_opts":"tls;host=x"}]}`, true},
	} {
		if got := Cacheable(c.kind, c.config); got != c.cacheable {
			t.Errorf("Cacheable(%s, %s) = %v", c.kind, c.config, got)
		}
	}
}

func TestTheLeastRecentlyUsedVerdictGoesFirst(t *testing.T) {
	cache := New(2)
	c := &core{}
	a, b, d := member("a", 1, "warn"), member("b", 1, "warn"), member("c", 1, "warn")
	cache.Verdict(KindSingBox, a, c.check)
	cache.Verdict(KindSingBox, b, c.check)
	cache.Verdict(KindSingBox, a, c.check) // a used again: b is now the oldest
	cache.Verdict(KindSingBox, d, c.check)
	if cache.Len() != 2 {
		t.Errorf("len = %d", cache.Len())
	}
	if _, ok := cache.Cached(KindSingBox, a); !ok {
		t.Error("a was dropped")
	}
	if _, ok := cache.Cached(KindSingBox, b); ok {
		t.Error("b was kept")
	}
	if n := c.calls.Load(); n != 3 {
		t.Errorf("core called %d times", n)
	}
}

func TestAPanicIsNotKept(t *testing.T) {
	cache := New(Capacity)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic did not propagate")
			}
		}()
		cache.Verdict(KindSingBox, socks(), func() string { panic("boom") })
	}()
	if _, ok := cache.Cached(KindSingBox, socks()); ok {
		t.Error("kept a verdict after a panic")
	}
	c := &core{answer: "real"}
	if got := cache.Verdict(KindSingBox, socks(), c.check); got != "real" || c.calls.Load() != 1 {
		t.Errorf("verdict = %q after %d calls", got, c.calls.Load())
	}
}

// Several goroutines over a cache smaller than the members: run with -race.
func TestConcurrentAccess(t *testing.T) {
	cache := New(64)
	var wait sync.WaitGroup
	for g := range 16 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for i := range 500 {
				server := fmt.Sprintf("203.0.113.%d", (g*7+i)%100)
				config := member(server, 1080, "warn")
				want := "bad " + server
				if got := cache.Verdict(KindSingBox, config, func() string { return want }); got != want {
					t.Errorf("verdict on %s = %q", server, got)
					return
				}
				cache.Cached(KindSingBox, config)
				cache.Len()
			}
		}()
	}
	wait.Wait()
	if cache.Len() > 64 {
		t.Errorf("len = %d over the capacity", cache.Len())
	}
}
