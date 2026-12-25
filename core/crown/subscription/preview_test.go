package subscription

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestPreviewGivesHostOnly(t *testing.T) {
	cases := map[string]string{
		"https://panel.test/" + standToken + "/sub?x=1#name":    "panel.test",
		"HTTP://User:" + standPassword + "@Panel.Test:8443/sub": "panel.test",
		"  http://127.0.0.1:18080/sub  ":                        "127.0.0.1",
		"http://[::1]:18080/sub":                                "[::1]",
	}
	for in, want := range cases {
		got, err := Preview(in)
		if err != nil || got != want {
			t.Errorf("Preview(%q) = %q, %v; want %q", in, got, err, want)
		}
		noSecret(t, got)
	}
}

func TestPreviewShowsLookAlikesInPunycode(t *testing.T) {
	// A Cyrillic «а» in a look-alike of panel.test, and a whole Cyrillic name: both shown as punycode.
	for _, in := range []string{"https://p\u0430nel.test/sub", "https://\u041f\u0410\u041d\u0415\u041b\u042c.\u0440\u0444/sub"} {
		got, err := Preview(in)
		if err != nil || !isASCII(got) || !strings.Contains(got, "xn--") || got == "panel.test" {
			t.Errorf("Preview(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := Preview("https://a\u200db.test/"); err == nil {
		t.Error("a zero-width joiner in a host passed")
	}
}

func TestPreviewRefuses(t *testing.T) {
	for _, in := range []string{
		"", "panel.test/sub", "ftp://panel.test/sub", "javascript:alert(1)", "http://", "http:///sub",
		"https://panel.test/a b", "https://panel.test/\x00", "https://panel.test:0/", "https://panel.test:99999/",
		"https://panel.test:abc/", "file:///etc/passwd", "https://panel.test/\nhttps://other.test/",
		"https://" + strings.Repeat("a", maxURLBytes),
	} {
		if host, err := Preview(in); err == nil {
			t.Errorf("Preview(%q) = %q, want an error", in, host)
		} else {
			noSecret(t, err.Error())
		}
	}
}

func TestClassifySources(t *testing.T) {
	sub := "https://panel.test/" + standToken + "/sub"
	addsub := "throne://addsub/" + base64.StdEncoding.EncodeToString([]byte(sub+"#Crown test"))
	cases := []struct {
		text   string
		kind   PlanKind
		name   string
		reason string
	}{
		{sub, PlanSubscription, "", ""},
		{addsub, PlanSubscription, "Crown test", ""},
		{"crown://addsub/" + sub + "#My%20VPN", PlanSubscription, "My VPN", ""},
		{"crown://addsub?url=" + sub + "?a=1&b=2&name=Mine", PlanSubscription, "Mine", ""},
		{"clash://install-config?url=" + strings.ReplaceAll(sub, "/", "%2F") + "&name=Clash", PlanSubscription, "Clash", ""},
		{"throne://route/abc", PlanRoute, "", ""},
		{"throne://exec/calc", PlanRejected, "", ReasonCommand},
		{"crown://settings?kill=1", PlanRejected, "", ReasonCommand},
		{"throne://addsub/!!!", PlanRejected, "", ReasonBadLink},
		{"throne://addsub/" + base64.StdEncoding.EncodeToString([]byte("file:///etc/passwd")), PlanRejected, "", ReasonBadLink},
		{"warp://auto", PlanRejected, "", ReasonWarp},
		{"   ", PlanEmpty, "", ""},
		{"hello world", PlanNotRecognized, "", ""},
		{strings.Repeat("x", MaxTextBytes+1), PlanRejected, "", ReasonTooLarge},
	}
	for _, c := range cases {
		plan := Classify(c.text, SourceLink)
		if plan.Kind != c.kind || plan.Name != c.name || plan.Reason != c.reason {
			t.Errorf("Classify(%.60q) = kind %d name %q reason %q; want %d %q %q", c.text, plan.Kind, plan.Name, plan.Reason, c.kind, c.name, c.reason)
		}
		if plan.Kind == PlanSubscription {
			if plan.Host != "panel.test" {
				t.Errorf("host %q", plan.Host)
			}
			if !strings.HasPrefix(plan.URL, "https://panel.test/"+standToken+"/sub") {
				t.Errorf("url %q", plan.URL)
			}
		}
	}
}

func TestClassifyUnicodeQueryOffsets(t *testing.T) {
	// Lowercasing U+023A grows its UTF-8 encoding by one byte.
	name := strings.Repeat("\u023a", 20)
	for _, c := range []struct{ query, url string }{
		{"name=" + name + "&url=http://x", "http://x"},
		{"URL=https://x/" + name + "?a=%2B&b=2&NAME=" + name, "https://x/" + name + "?a=%2B&b=2"},
	} {
		p := Classify("crown://addsub?"+c.query, SourceLink)
		if p.Kind != PlanSubscription || p.Name != name || p.URL != c.url {
			t.Errorf("kind %v, name %q, URL %q", p.Kind, p.Name, p.URL)
		}
	}
}

func TestClassifyServersFromTextQRFileDrop(t *testing.T) {
	text := standBody(1, "normal")
	for _, source := range []Source{SourceText, SourceQR, SourceFile, SourceDrop} {
		plan := Classify(text, source)
		if plan.Kind != PlanServers || len(plan.Entries) != 13 || plan.Usable() != 10 || plan.Source != source {
			t.Fatalf("source %d: kind %d, %d entries, %d usable", source, plan.Kind, len(plan.Entries), plan.Usable())
		}
	}
	// The same list as one base64 blob, as a file or QR may carry it.
	blob := base64.StdEncoding.EncodeToString([]byte(text))
	if plan := Classify(blob, SourceFile); plan.Kind != PlanServers || plan.Usable() != 10 {
		t.Fatalf("base64: kind %d usable %d", plan.Kind, plan.Usable())
	}
}

func TestNormalize(t *testing.T) {
	a := Normalize("HTTPS://Panel.Test:443/sub/?b=2&a=1#name")
	b := Normalize("https://panel.test/sub?a=1&b=2")
	if a != b {
		t.Fatalf("%q != %q", a, b)
	}
	if Normalize("https://u1@panel.test/sub") == Normalize("https://u2@panel.test/sub") {
		t.Fatal("user info must tell accounts apart")
	}
}

func TestProviderURL(t *testing.T) {
	if got := ProviderURL("https://panel.test/cabinet"); got != "https://panel.test/cabinet" {
		t.Fatal(got)
	}
	for _, bad := range []string{"javascript:alert(1)", "https://user:pw@panel.test/", "tg://resolve", ""} {
		if got := ProviderURL(bad); got != "" {
			t.Errorf("ProviderURL(%q) = %q", bad, got)
		}
	}
}

func TestParseShadowsocksForms(t *testing.T) {
	userinfo := base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:pw"))
	legacy := base64.StdEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:pw@10.0.0.2:8388"))
	cases := []struct {
		link   string
		reason string
		host   string
		port   uint16
		method string
		name   string
	}{
		{"ss://" + userinfo + "@10.0.0.1:8388#A%20B", "", "10.0.0.1", 8388, "aes-256-gcm", "A B"},
		{"ss://" + userinfo + "@10.0.0.1:8388/?outline=1#n", "", "10.0.0.1", 8388, "aes-256-gcm", "n"},
		{"ss://" + legacy + "#Old", "", "10.0.0.2", 8388, "chacha20-ietf-poly1305", "Old"},
		{"ss://2022-blake3-aes-128-gcm:a2V5%3D@[2001:470::1]:443#v6", "", "2001:470::1", 443, "2022-blake3-aes-128-gcm", "v6"},
		{"ss://" + userinfo + "@10.0.0.1:8388?plugin=obfs-local%3Bobfs%3Dhttp#p", ReasonPlugin, "10.0.0.1", 8388, "aes-256-gcm", "p"},
		{"ss://" + base64.RawURLEncoding.EncodeToString([]byte("rc4-md5:pw")) + "@10.0.0.1:1234#r", ReasonMethod, "10.0.0.1", 1234, "rc4-md5", "r"},
		{"ss://" + userinfo + "@0.0.0.0:1#⛔ Подписка истекла", ReasonPlaceholder, "0.0.0.0", 1, "aes-256-gcm", "⛔ Подписка истекла"},
		{"ss://" + userinfo + "@localhost:8388#l", ReasonPlaceholder, "localhost", 8388, "aes-256-gcm", "l"},
		{"ss://" + userinfo + "@203.0.113.7:8388#dead", ReasonUnroutable, "203.0.113.7", 8388, "aes-256-gcm", "dead"},
	}
	for _, c := range cases {
		e := parseLink(c.link)
		if e.Reason != c.reason || e.Server == nil {
			t.Errorf("%s: reason %q server %v; want %q", c.link, e.Reason, e.Server, c.reason)
			continue
		}
		s := e.Server
		if s.Host != c.host || s.Port != c.port || s.Method != c.method || s.Name != c.name {
			t.Errorf("%s: got %+v", c.link, *s)
		}
	}
}

func TestShadowsocksStreamOptions(t *testing.T) {
	const prefix = "ss://YWVzLTEyOC1nY206cHc@10.0.0.1:8388/?"
	for _, query := range []string{"security=tls&type=ws", "security=tls", "type=ws", "headerType=http",
		"security=none&security=tls", "shadow-tls=1", "uot=1", "type=tcp&type=tcp"} {
		e := parseLink(prefix + query)
		if e.Reason != ReasonOption || e.Usable() || e.Launchable() || e.Check().Available() || e.Raw != prefix+query {
			t.Errorf("%s: reason %q", query, e.Reason)
		}
	}
	for _, query := range []string{"type=raw&security=none&headerType=none", "type=tcp&uot=false&outline=1"} {
		if e := parseLink(prefix + query); !e.Usable() || !e.Check().Available() {
			t.Errorf("%s: reason %q", query, e.Reason)
		}
	}
}

func TestParseBrokenAndOtherFormats(t *testing.T) {
	if entries := ParseBody([]byte("ss://aes-128-gcm:pw@10.0.0.1:8388#outbounds")); len(entries) != 1 || !entries[0].Usable() {
		t.Fatal("document keyword in a link hid the server")
	}
	for _, link := range []string{
		"ss://", "ss://@:", "ss://bm9jb2xvbg@10.0.0.1:8388", "ss://" + base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:pw")) + "@10.0.0.1:99999",
		"ss://" + base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:pw")) + "@10.0.0.1", "ss://%%%@x:1", "ss://!!!!",
		"ss://" + base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:")) + "@10.0.0.1:8388",
	} {
		if e := parseLink(link); e.Usable() || e.Reason == "" {
			t.Errorf("%q: usable %v reason %q", link, e.Usable(), e.Reason)
		}
	}
	entries := ParseBody([]byte("vless://uuid@10.0.0.1:443#V\nfoo://bar\nwarp://x\n# comment\nnot a link"))
	// The UUID is no UUID: the VLESS line is kept, with the reason and the field that failed.
	want := []string{ReasonMalformed, ReasonUnknownScheme, ReasonWarp}
	if len(entries) != len(want) {
		t.Fatalf("%d entries", len(entries))
	}
	for i, e := range entries {
		if e.Reason != want[i] || e.Raw == "" {
			t.Errorf("entry %d: %+v", i, e)
		}
	}
	if e := ParseBody([]byte("proxies:\n  - name: a\n")); len(e) != 1 || e[0].Reason != ReasonProtocol || e[0].Raw == "" {
		t.Fatalf("clash yaml: %+v", e)
	}
	if e := ParseBody([]byte(`{"outbounds":[]}`)); len(e) != 1 || e[0].Reason != ReasonFormat {
		t.Fatalf("sing-box json: %+v", e)
	}
	if e := ParseBody([]byte{0xff, 0xfe, 0x00}); len(e) != 0 {
		t.Fatalf("binary: %+v", e)
	}
}

func TestServerJSONRoundTripAndString(t *testing.T) {
	in := Server{Host: "2001:470::1", Port: 18400, Method: standMethod, Password: standPassword, Name: "🇩🇪 Germany 1", Group: "Crown normal"}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out Server
	if err := json.Unmarshal(data, &out); err != nil || out != in {
		t.Fatalf("round trip: %+v, %v", out, err)
	}
	for _, key := range []string{`"host"`, `"port":18400`, `"method"`, `"password"`, `"name"`, `"group"`} {
		if !strings.Contains(string(data), key) {
			t.Errorf("json %s has no %s", data, key)
		}
	}
	noSecret(t, in.String())
	if in.Address() != "[2001:470::1]:18400" {
		t.Fatal(in.Address())
	}
}

func TestQueue(t *testing.T) {
	var q Queue
	sub := Classify("https://panel.test/"+standToken+"/sub", SourceLink)
	id, err := q.Push(sub)
	if err != nil || id == 0 {
		t.Fatal(id, err)
	}
	// The same subscription again (another form of its link) is the same question.
	again, _ := q.Push(Classify("HTTPS://panel.test:443/"+standToken+"/sub/", SourceText))
	if again != id || q.Len() != 1 {
		t.Fatalf("dedupe: %d %d", again, q.Len())
	}
	if n, _ := q.Push(Classify("throne://exec/x", SourceLink)); n != 0 {
		t.Fatal("a rejected plan was queued")
	}
	for i := 0; i < MaxPending-1; i++ {
		if _, err := q.Push(Classify("https://panel.test/"+strings.Repeat("a", i+1), SourceLink)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := q.Push(Classify("https://panel.test/full", SourceLink)); !errors.Is(err, ErrQueueFull) {
		t.Fatal("queue not bounded")
	}
	if cur, ok := q.Current(); !ok || cur.ID != id {
		t.Fatal("order")
	}
	if _, ok := q.Resolve(id); !ok {
		t.Fatal("resolve")
	}
	if _, ok := q.Resolve(id); ok {
		t.Fatal("a double click answered twice")
	}
}

func TestParseIntervalAndUserInfo(t *testing.T) {
	for in, want := range map[string]int{"12": 12, "\"6h\"": 6, "2d": 48, "90s": 1, "0": 0, "-3": 0, "x": 0, "999999": 24 * 366} {
		if got := ParseInterval(in); got != want {
			t.Errorf("ParseInterval(%q) = %d, want %d", in, got, want)
		}
	}
	var info Info
	if !ParseUserInfo("upload=1; download=2; total=3; expire=1700000000000", &info) || info.Expire != 1700000000 || !info.HasQuota || info.Total != 3 {
		t.Fatalf("%+v", info)
	}
}
