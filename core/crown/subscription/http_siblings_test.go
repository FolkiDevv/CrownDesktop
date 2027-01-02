package subscription

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"ThroneCore/crown/launchplan"
)

const providerSS = `{"type":"shadowsocks","tag":"same","server":"ss.example.test","server_port":8388,"method":"aes-128-gcm","password":"synthetic"}`
const providerHTTP = `{"type":"http","tag":"same","server":"node.example.test","server_port":444,"headers":`
const providerGood = providerHTTP + `{"X-Private":"value#one"}}`
const providerBad = providerHTTP + `{"X-Private":"value#one","X-Priv\u0061te":"value#two"}}`

func TestProviderHTTPSiblings(t *testing.T) {
	for _, tc := range []struct {
		name, meta, row string
		available       bool
	}{
		{"duplicate", "", providerBad, false},
		{"secondMap", "", providerHTTP + `{"X":"a"},"head\u0065rs":{"X":"b"}}`, false},
		{"type", "", providerHTTP + `{"X":"a"},"type":"http"}`, false},
		{"folded", "", providerHTTP + `{"X-Private":"a","x-private":"b"}}`, false},
		{"invalidBytes", "", providerHTTP + "{\"X-Private\":\"value#\xff\"}}", false},
		{"surrogate", "", providerHTTP + `{"X-Private":"value#\ud800"}}`, false},
		{"control", "", providerHTTP + `{"X-Private":"value#\r"}}`, false},
		{"array", "", providerHTTP + `{"X-Private":["value#one"]}}`, false},
		{"metadata", `"meta":0,"meta":1,`, providerGood, true},
		{"nested", `"meta":{"k":0,"k":1},`, providerGood, true},
		{"metadataBytes", "\"meta\":\"\xff\",", providerGood, true},
		{"metadataEscape", `"meta":"\udfff",`, providerGood, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, pair := range []string{providerSS + "," + tc.row, tc.row + "," + providerSS} {
				body := `{"info":"https://info.example.test",` + tc.meta + `"outbounds":[` + pair + `]}`
				inputs := []string{body}
				if utf8.ValidString(body) {
					inputs = append(inputs, base64.StdEncoding.EncodeToString([]byte(body)), base64.RawURLEncoding.EncodeToString([]byte(body)))
				}
				for _, input := range inputs {
					entries := ParseBody([]byte(input))
					if len(entries) != 2 {
						t.Fatal("sibling lost")
					}
					saved, err := json.Marshal(entries)
					var reopened []Entry
					if err != nil || json.Unmarshal(saved, &reopened) != nil {
						t.Fatal("round trip")
					}
					for _, list := range [][]Entry{entries, reopened} {
						if !list[i].Usable() || !list[i].Check().Available() {
							t.Fatal("Shadowsocks unavailable")
						}
						other := list[1-i]
						a := other.Check()
						plan, err := other.Plan(launchplan.Settings{LocalPort: 17321})
						if a.Available() != tc.available || other.Launchable() != tc.available || (err == nil) != tc.available || (len(plan) > 0) != tc.available {
							t.Fatal("unexpected availability")
						}
						if err != nil && strings.Contains(err.Error()+other.Detail+a.Detail, "value#") {
							t.Fatal("header value in error")
						}
						if err != nil && strings.Contains(strings.ToLower(err.Error()+other.Detail+a.Detail), "x-private") {
							t.Fatal("header name in error")
						}
					}
				}
			}
		})
	}
}

func TestProviderHTTPEnvelope(t *testing.T) {
	const set = `"info":"https://info.example.test","outbounds":[` + providerSS + "," + providerGood + `]`
	for _, text := range []string{
		`{` + set + `,"outb\u006funds":[]}`, `{"outbounds":[],` + set + `}`, `{"Outbounds":[],` + set + `}`,
		`{"type":"http",` + set + `}`, `{` + set + `}{}`, `{"bad":"\q",` + set + `}`,
		"{\nss://aes-128-gcm:synthetic@ss.example.test:8388\n}",
	} {
		for _, input := range []string{text, base64.StdEncoding.EncodeToString([]byte(text))} {
			for _, e := range ParseBody([]byte(input)) {
				if e.Check().Available() || e.Usable() {
					t.Fatal("ambiguous envelope ran")
				}
			}
		}
	}
	for _, text := range []string{`{` + set + `,"meta":1,"meta":2}`, `[` + providerSS + "," + providerBad + `]`} {
		if Classify(text, SourceText).Usable() != 0 {
			t.Fatal("damaged local input salvaged")
		}
	}
}

// A mixed list still needs the original base64 marker and valid UTF-8.
// The presence of HTTP headers cannot enable an otherwise unrecognized blob.
func unrecognizedProviderBodies() []string {
	var blobs []string
	for _, pair := range []string{providerSS + "," + providerGood, providerGood + "," + providerSS} {
		for _, text := range []string{
			`{"outbounds":[` + pair + `]}`,
			`{"info":"https://info.example.test","meta":"` + "\xff" + `","outbounds":[` + pair + `]}`,
			`{"info":"https://info.example.test","outbounds":[` + strings.Replace(pair, "value#one", "\xff", 1) + `]}`,
		} {
			for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawURLEncoding} {
				blobs = append(blobs, enc.EncodeToString([]byte(text)))
			}
		}
	}
	return blobs
}

func TestProviderHTTPBase64Gate(t *testing.T) {
	for i, blob := range unrecognizedProviderBodies() {
		if len(ParseBody([]byte(blob))) != 0 {
			t.Fatalf("unrecognized provider body %d accepted", i)
		}
		if plan := Classify(blob, SourceText); plan.Kind != PlanNotRecognized || len(plan.Entries) != 0 || plan.URL != "" {
			t.Fatalf("unrecognized local body %d accepted", i)
		}
	}
}

// Use an in-memory pipe to exercise the real first fetch, update and selection.
func TestProviderHTTPRefresh(t *testing.T) {
	ctx := t.Context()
	store := new(MemoryStore)
	u := Updater{Store: store}
	gid, err := u.Add(ctx, Classify("http://panel.example.test/list", SourceText))
	if err != nil {
		t.Fatal("add")
	}
	update := func(body, notice string) *Group {
		t.Helper()
		u.Fetcher = &Fetcher{DialContext: func(context.Context, string, string) (net.Conn, error) {
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				if _, err := http.ReadRequest(bufio.NewReader(server)); err == nil {
					fmt.Fprintf(server, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
				}
			}()
			return client, nil
		}}
		report, err := u.Update(ctx, gid)
		if err != nil || report.Applied != (notice == "") || report.SelectionLost || report.Notice != notice {
			t.Fatal("unexpected update")
		}
		state, err := store.Load(ctx)
		if err != nil || state.Group(gid) == nil {
			t.Fatal("load")
		}
		return state.Group(gid)
	}
	const other = providerHTTP + `{"X-Private":"value#two"}}`
	const first = `{"meta":"https://info.example.test","outbounds":[` + providerBad + "," + providerSS + "," + providerGood + "," + other + `]}`
	g := update(base64.StdEncoding.EncodeToString([]byte(first)), "")
	if len(g.Records) != 4 || g.Records[0].Check().Available() || !g.Records[1].Usable() {
		t.Fatal("first import")
	}
	ss, a, b := g.Records[1].ID, g.Records[2].ID, g.Records[3].ID
	if a == b || u.Select(ctx, gid, ss) != nil {
		t.Fatal("initial selection")
	}
	g = update(`{"meta":0,"meta":1,"outbounds":[`+other+","+providerGood+","+providerSS+","+providerBad+`]}`, "")
	if len(g.Records) != 4 || g.Selected != ss || g.Records[2].ID != ss || g.Records[0].ID != b || g.Records[1].ID != a || u.Select(ctx, gid, b) != nil {
		t.Fatal("selection moved")
	}
	g = update(`[`+providerGood+","+providerBad+","+other+","+providerSS+`]`, "")
	if len(g.Records) != 4 || g.Selected != b || g.Records[2].ID != b {
		t.Fatal("hash identity changed")
	}
	for i, blob := range unrecognizedProviderBodies() {
		g = update(blob, NoticeEmpty)
		if g.Selected != b || len(g.Records) != 4 || g.Records[2].ID != b || !g.Records[2].Check().Available() || g.Records[3].ID != ss {
			t.Fatalf("unrecognized refresh %d replaced working group", i)
		}
	}
	g = update(`{"outbounds":[],"outbounds":[`+providerSS+`]}`, NoticeUnsupported)
	if g.Selected != b || len(g.Records) != 4 {
		t.Fatal("ambiguous update replaced working group")
	}
}
