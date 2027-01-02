package importplan

import (
	"bytes"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/launchplan"
	"ThroneCore/crown/subscription"
)

const nativeHTTP = `{"type":"http","tag":"Sample","server":"node.example.test","server_port":444,`

func TestNativeHTTPRoundTrip(t *testing.T) {
	const body = nativeHTTP + `"tls":{"enabled":true,"server_name":"node.example.test"},"path":"/path","headers":{"x-Example":"a, b: c & <test>","User-Agent":"test/1"}}`
	settings := launchplan.Settings{LocalPort: 17321, Stats: true}
	want, err := launchplan.Plan(launchplan.HTTPServer{
		Host: "node.example.test", Port: 444, Path: "/path",
		TLS:     &launchplan.TLS{ServerName: "node.example.test"},
		Headers: map[string]string{"x-Example": "a, b: c & <test>", "User-Agent": "test/1"},
	}, settings)
	if err != nil || !bytes.Contains(want, []byte(`"headers":{"User-Agent":"test/1","x-Example":"a, b: c & <test>"}`)) {
		t.Fatal("reference plan incomplete")
	}
	for _, src := range []subscription.Source{subscription.SourceText, subscription.SourceFile, subscription.SourceDrop, subscription.SourceQR} {
		p := Classify(body, src)
		if p.Kind != subscription.PlanServers || p.URL != "" || len(p.Entries) != 1 || Unavailable(p) != 0 {
			t.Fatal("unexpected confirmation")
		}
		e := p.Entries[0]
		kind, raw, ok := catalog.ImportedOutbound(e)
		saved := subscription.Entry{Scheme: "sing-box", Raw: raw}
		got, err := saved.Plan(settings)
		if !ok || kind != "http" || raw != e.Raw || e.Check() != saved.Check() || err != nil || !bytes.Equal(got, want) {
			t.Fatal("projection changed plan")
		}
	}
}

func TestNativeHTTPRefusals(t *testing.T) {
	const valid = `{"X-Private":"private-value"}`
	cases := []string{
		"null", "false", "[]", "{}", `"text"`, `{"X-Private":null}`, `{"X-Private":1}`, `{"X-Private":false}`, `{"X-Private":{}}`, `{"X-Private":["one"]}`,
		`{"X-Private":""}`, `{"X-Private":" a"}`, `{"X-Private":"a\rb"}`, `{"X-Private":"a\nb"}`, `{"X-Private":"a\tb"}`,
		`{"X-Private":"\u0000"}`, `{"X-Private":"\u007f"}`, `{"X-Private":"\u0085"}`, `{"X-Private":"\ud800"}`,
		`{"X-Private":"` + strings.Repeat("a", 4097) + `"}`, `{"X-Private":"` + "\xff" + `"}`,
		`{"":"a"}`, `{"Bad Name":"a"}`, `{":method":"a"}`, `{"X-Private":"a","x-private":"b"}`,
		`{"X-Private":"a","X-Private":"b"}`, `{"X-Private":"a","X-Priv\u0061te":"b"}`,
		valid + `,"headers":` + valid, valid + `,"Headers":` + valid, valid + `,"type":"http"`,
		valid + `,"domain_resolver":"custom"`, valid + `,"domain_resolver":null`, valid + `,"version":2`, valid + `,"version":3`,
		valid + `,"disable_version_fallback":true`, valid + `,"path":"relative"`, valid + `,"network":"udp"`,
		valid + `,"path":[]`, valid + `,"tls":{"Enabled":true}`, valid + `,"tls":{"enabled":true,"alpn":["h2",5]}`,
		valid + `,"tls":{"enabled":false,"domain_resolver":"custom"}`, valid + `,"username":5`, valid + `,"password":[]`,
		valid + `,"version":1`, valid + `,"version":"2"`, valid + `,"version":null`, valid + `,"domain_resolver":{}`,
		`{"X-Private":"a","x-priv\u0061te":"b"}`, `{"X-Private":"a","Bad Name":"b"}`, `{"X-Private":"a","Y":1}`,
		`{"` + strings.Repeat("X", 257) + `":"private-value"}`, `{"X-Private":"a "}`, `{"X-Private":"a\u001fb"}`,
	}
	for _, name := range []string{
		"hOsT", "Authorization", "Proxy-Authorization", "Proxy-Authenticate", "Connection", "Proxy-Connection",
		"Keep-Alive", "Upgrade", "HTTP2-Settings", "Content-Length", "Transfer-Encoding", "TE", "Trailer", "Expect",
	} {
		cases = append(cases, `{"`+name+`":"private-value"}`)
	}
	for i, fields := range cases {
		body := nativeHTTP + `"headers":` + fields + "}"
		p := Classify(body, subscription.SourceFile)
		if p.URL != "" || (p.Kind != subscription.PlanRejected && (p.Kind != subscription.PlanServers || len(p.Entries) != 1 || Unavailable(p) != 1)) {
			t.Fatalf("case %d changed action", i)
		}
		rows := subscription.ParseBody([]byte(body))
		if len(rows) != 1 {
			t.Fatalf("case %d lost row", i)
		}
		for _, e := range append(rows, subscription.Entry{Scheme: "sing-box", Raw: body}) {
			a := e.Check()
			got, err := e.Plan(launchplan.Settings{LocalPort: 17321})
			_, raw, ok := catalog.ImportedOutbound(e)
			if ok || a.Available() || err == nil || len(got) != 0 {
				t.Fatalf("case %d ran", i)
			}
			diag := strings.ToLower(p.Reason + e.Detail + a.Detail + err.Error() + raw)
			if strings.Contains(diag, "x-private") || strings.Contains(diag, "private-value") {
				t.Fatalf("case %d disclosed a field", i)
			}
		}
	}
}

// A fragment marker inside JSON is data. Losing its suffix merges unrelated
// profiles in both local addition and subscription reconciliation.
func TestNativeHTTPIdentity(t *testing.T) {
	const base = nativeHTTP + `"headers":{"X-Example":"same#`
	p := Classify("["+base+`one"}},`+base+`two"}},`+base+`one"}}]`, subscription.SourceDrop)
	if p.Kind != subscription.PlanServers || len(p.Entries) != 3 || Unavailable(p) != 0 {
		t.Fatal("local list refused")
	}
	store := new(subscription.MemoryStore)
	u := subscription.Updater{Store: store}
	gid, ids, err := u.AddServers(t.Context(), p)
	if err != nil || len(ids) != 3 || ids[0] == ids[1] || ids[0] != ids[2] {
		t.Fatal("local identity collision")
	}
	state, err := store.Load(t.Context())
	if err != nil || state.Group(gid) == nil || len(state.Group(gid).Records) != 2 {
		t.Fatal("unexpected saved list")
	}
	previous := state.Group(gid).Records
	// Older stores retained the native raw record with an option refusal.
	previous[0].Type, previous[0].Reason = "", subscription.ReasonOption
	rows := subscription.Reconcile(previous, []subscription.Entry{p.Entries[1], p.Entries[0]}, func() int64 { return -1 })
	if len(rows.Records) != 2 || rows.Records[0].ID != ids[1] || rows.Records[1].ID != ids[0] {
		t.Fatal("reorder exchanged identities")
	}
}
