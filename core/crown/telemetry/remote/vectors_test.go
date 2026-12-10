package remote

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The backend's contract vectors (crown-telemetry contract/vectors/ at 4d5c928, copied as they are into
// testdata/vectors/) through the real check: every vector of signatures.json, and every case of values.json signed
// with the vectors' own test key t1 (test-only; never in a build). Ports T/telemetry/RemoteChangeVectorsTest.kt.

type vectorClient struct {
	History    []string `json:"history"`
	Keys       string   `json:"keys"`
	LastN      int64    `json:"last_n"`
	NowMs      int64    `json:"now_ms"`
	OwnServers []string `json:"own_servers"`
	Pairs      []struct {
		Sub  string `json:"sub"`
		HWID string `json:"hwid"`
	} `json:"pairs"`
}

type signatureVector struct {
	Name     string       `json:"name"`
	Change   SignedChange `json:"change"`
	Client   vectorClient `json:"client"`
	Expected struct {
		Accept bool   `json:"accept"`
		Reason string `json:"reason"`
	} `json:"expected"`
	PayloadText string `json:"payload_text"`
}

type signatureFile struct {
	TestKeys map[string]json.RawMessage `json:"test_keys"`
	Vectors  []signatureVector          `json:"vectors"`
}

func readVectors(t *testing.T, name string, into any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "vectors", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatal(err)
	}
}

func signatures(t *testing.T) signatureFile {
	var f signatureFile
	readVectors(t, "signatures.json", &f)
	return f
}

// parseKeys reads keys in the CROWN_TELEMETRY_KEYS form (the build values are #96's).
func parseKeys(t *testing.T, text string) []Key {
	t.Helper()
	var keys []Key
	for _, entry := range strings.Split(text, ",") {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		kid, pub, ok := strings.Cut(entry, ":")
		if !ok {
			t.Fatalf("bad key %q", entry)
		}
		raw, err := base64.RawURLEncoding.DecodeString(pub)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, Key{Kid: kid, Public: raw})
	}
	return keys
}

func checkState(t *testing.T, c vectorClient) CheckState {
	t.Helper()
	pairs := make([]Pair, 0, len(c.Pairs))
	for _, p := range c.Pairs {
		pairs = append(pairs, Pair{Sub: p.Sub, HWID: p.HWID})
	}
	own := map[string]bool{}
	for _, s := range c.OwnServers {
		own[s] = true
	}
	return CheckState{
		Keys:  parseKeys(t, c.Keys),
		Pairs: pairs,
		LastN: func(hwid string) int64 {
			if slices.ContainsFunc(pairs, func(p Pair) bool { return p.HWID == hwid }) {
				return c.LastN
			}
			return 0
		},
		Known:      func(id string) bool { return slices.Contains(c.History, id) },
		NowMs:      c.NowMs,
		OwnServers: own,
	}
}

func outcome(v Verdict) string {
	if v.Accepted() {
		return ""
	}
	return v.Reason
}

func TestEverySignatureVector(t *testing.T) {
	f := signatures(t)
	if len(f.Vectors) < 30 {
		t.Fatalf("only %d vectors", len(f.Vectors))
	}
	for _, v := range f.Vectors {
		want := ""
		if !v.Expected.Accept {
			want = v.Expected.Reason
		}
		if got := outcome(Check(v.Change, checkState(t, v.Client))); got != want {
			t.Errorf("%s: expected %q, got %q", v.Name, want, got)
		}
	}
}

func vector(t *testing.T, name string) signatureVector {
	for _, v := range signatures(t).Vectors {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("no vector %s", name)
	return signatureVector{}
}

func TestAnAcceptedVectorKeepsItsValues(t *testing.T) {
	v := vector(t, "valid")
	verdict := Check(v.Change, checkState(t, v.Client))
	if !verdict.Accepted() {
		t.Fatalf("rejected: %s", verdict.Reason)
	}
	var text struct {
		ID       string `json:"id"`
		N        int64  `json:"n"`
		Settings struct {
			MTU int `json:"mtu"`
		} `json:"settings"`
	}
	if err := json.Unmarshal([]byte(v.PayloadText), &text); err != nil {
		t.Fatal(err)
	}
	c := verdict.Change
	if c.ID != text.ID || c.N != text.N || *c.Settings.MTU != text.Settings.MTU || *c.Settings.TrafficMode != "smart" {
		t.Fatalf("change %+v, text %+v", c, text)
	}
	var names []string
	for _, a := range c.Actions {
		names = append(names, a.Action)
	}
	if !reflect.DeepEqual(names, []string{ActionUpdateSubscription, ActionSelectServer}) {
		t.Fatalf("actions %v", names)
	}
	if c.Actions[1].Server == nil || c.Actions[1].Server.Name != "Test Server A" {
		t.Fatalf("server %+v", c.Actions[1].Server)
	}
}

// Review A-S2 of Crown: a change whose signature fails still names its id and n (from the unverified payload).
func TestABadSignatureKeepsTheUnverifiedIdAndN(t *testing.T) {
	v := vector(t, "wrong_key")
	verdict := Check(v.Change, checkState(t, v.Client))
	var text struct {
		ID string `json:"id"`
		N  int64  `json:"n"`
	}
	if err := json.Unmarshal([]byte(v.PayloadText), &text); err != nil {
		t.Fatal(err)
	}
	if verdict.Reason != ReasonBadSignature || verdict.ID != text.ID || verdict.N != text.N {
		t.Fatalf("verdict %+v, text %+v", verdict, text)
	}
}

// values.json: each case signed with t1 into a change that is otherwise valid.

type signer struct {
	t       *testing.T
	client  vectorClient
	private ed25519.PrivateKey
	counter int
}

func newSigner(t *testing.T) *signer {
	f := signatures(t)
	var t1 struct {
		Seed string `json:"seed"`
	}
	if err := json.Unmarshal(f.TestKeys["t1"], &t1); err != nil {
		t.Fatal(err)
	}
	seed, err := base64.RawURLEncoding.DecodeString(t1.Seed)
	if err != nil {
		t.Fatal(err)
	}
	return &signer{t: t, client: f.Vectors[0].Client, private: ed25519.NewKeyFromSeed(seed)}
}

// payload builds the payload text by hand: the case's values go in as their own JSON text.
func (s *signer) payload(settings, actions json.RawMessage) []byte {
	s.counter++
	pair := s.client.Pairs[0]
	var b strings.Builder
	fmt.Fprintf(&b, `{"id":"9b2e4c6a-1d3f-4a5b-8c7d-%012d","n":%d,"sub":%q,"hwid":%q,"iat":%d,"exp":%d,"author_tag":"operator"`,
		s.counter, s.client.LastN+int64(s.counter), pair.Sub, pair.HWID, s.client.NowMs-60_000, s.client.NowMs+86_400_000)
	if settings != nil {
		b.WriteString(`,"settings":`)
		b.Write(settings)
	}
	if actions != nil {
		b.WriteString(`,"actions":`)
		b.Write(actions)
	}
	b.WriteString("}")
	return []byte(b.String())
}

func (s *signer) sign(payload []byte) SignedChange {
	sig := ed25519.Sign(s.private, append([]byte(signedPrefix), payload...))
	return SignedChange{
		Kid:     "t1",
		Payload: base64.StdEncoding.EncodeToString(payload),
		Sig:     base64.RawURLEncoding.EncodeToString(sig),
	}
}

func (s *signer) check(settings, actions json.RawMessage) Verdict {
	return Check(s.sign(s.payload(settings, actions)), checkState(s.t, s.client))
}

type valuesFile struct {
	OwnServers []string                     `json:"own_servers"`
	Cases      map[string][]json.RawMessage `json:"-"`
	Change     []struct {
		Name     string          `json:"name"`
		Settings json.RawMessage `json:"settings"`
		Actions  json.RawMessage `json:"actions"`
		Reason   *string         `json:"reason"`
	} `json:"change"`
}

type fieldCase struct {
	Value json.RawMessage `json:"value"`
	Valid bool            `json:"valid"`
}

func fieldCases(t *testing.T, field string) []fieldCase {
	var all map[string]json.RawMessage
	readVectors(t, "values.json", &all)
	var cases []fieldCase
	if err := json.Unmarshal(all[field], &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatalf("no %s cases", field)
	}
	return cases
}

func runFieldCases(t *testing.T, field string, change func(value string) (settings, actions string)) {
	s := newSigner(t)
	for _, c := range fieldCases(t, field) {
		settings, actions := change(string(c.Value))
		var rawSettings, rawActions json.RawMessage
		if settings != "" {
			rawSettings = json.RawMessage(settings)
		}
		if actions != "" {
			rawActions = json.RawMessage(actions)
		}
		got := outcome(s.check(rawSettings, rawActions))
		ok := got == ReasonInvalidValue
		if c.Valid {
			ok = got == ""
		}
		if !ok {
			t.Errorf("%s %s: valid=%v, got %q", field, c.Value, c.Valid, got)
		}
	}
}

func TestValuesDNS(t *testing.T) {
	runFieldCases(t, "dns", func(v string) (string, string) { return `{"remote_dns":` + v + `}`, "" })
	runFieldCases(t, "dns", func(v string) (string, string) { return `{"direct_dns":` + v + `}`, "" })
}

func TestValuesMTU(t *testing.T) {
	runFieldCases(t, "mtu", func(v string) (string, string) { return `{"mtu":` + v + `}`, "" })
}

func TestValuesSubAutoUpdate(t *testing.T) {
	runFieldCases(t, "sub_auto_update", func(v string) (string, string) { return `{"sub_auto_update":` + v + `}`, "" })
}

func TestValuesPackage(t *testing.T) {
	runFieldCases(t, "package", func(v string) (string, string) {
		return `{"split_tunnel":{"enabled":true,"bypass":true,"packages":[` + v + `]}}`, ""
	})
}

func TestValuesServerName(t *testing.T) {
	runFieldCases(t, "server_name", func(v string) (string, string) {
		return "", `[{"action":"select_server","server":{"name":` + v + `}}]`
	})
}

func TestValuesOwnServersAreTheVectorsOwn(t *testing.T) {
	var values valuesFile
	readVectors(t, "values.json", &values)
	got, want := slices.Sorted(slices.Values(values.OwnServers)), slices.Sorted(slices.Values(signatures(t).Vectors[0].Client.OwnServers))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v != %v", got, want)
	}
}

func TestValuesChangeCases(t *testing.T) {
	var values valuesFile
	readVectors(t, "values.json", &values)
	if len(values.Change) == 0 {
		t.Fatal("no change cases")
	}
	s := newSigner(t)
	for _, c := range values.Change {
		want := ""
		if c.Reason != nil {
			want = *c.Reason
		}
		if got := outcome(s.check(c.Settings, c.Actions)); got != want {
			t.Errorf("%s: expected %q, got %q", c.Name, want, got)
		}
	}
}

// The value rules of the code are the data of value-rules.json.
func TestValueRulesAreTheContracts(t *testing.T) {
	var rules struct {
		RulesVersion int      `json:"rules_version"`
		SettingsKeys []string `json:"settings_keys"`
		SplitKeys    []string `json:"split_tunnel_keys"`
		ActionKeys   []string `json:"action_keys"`
		ServerKeys   []string `json:"server_keys"`
		TrafficMode  []string `json:"traffic_mode"`
		DNS          struct {
			Builtin     []string `json:"builtin"`
			Schemes     []string `json:"schemes"`
			PathSchemes []string `json:"path_schemes"`
			MaxLength   int      `json:"max_length"`
		} `json:"dns"`
		MTU struct {
			Min, Max int
		} `json:"mtu"`
		SubAutoUpdate struct {
			Min int `json:"min_minutes"`
			Max int `json:"max_minutes"`
		} `json:"sub_auto_update"`
		Packages struct {
			MaxItems  int `json:"max_items"`
			MaxLength int `json:"max_length"`
		} `json:"split_tunnel_packages"`
		ServerName struct {
			MaxLength int `json:"max_length"`
		} `json:"server_name"`
		Actions []string `json:"actions"`
	}
	readVectors(t, "value-rules.json", &rules)
	type pair struct {
		name      string
		got, want any
	}
	for _, p := range []pair{
		{"rules_version", 1, rules.RulesVersion},
		{"settings_keys", SettingsKeys, rules.SettingsKeys},
		{"split_tunnel_keys", SplitKeys, rules.SplitKeys},
		{"action_keys", ActionKeys, rules.ActionKeys},
		{"server_keys", ServerKeys, rules.ServerKeys},
		{"traffic_mode", TrafficModes, rules.TrafficMode},
		{"dns.builtin", DNSBuiltin, rules.DNS.Builtin},
		{"dns.schemes", DNSSchemes, rules.DNS.Schemes},
		{"dns.path_schemes", DNSPathSchemes, rules.DNS.PathSchemes},
		{"dns.max_length", DNSMaxLength, rules.DNS.MaxLength},
		{"mtu", [2]int{MTUMin, MTUMax}, [2]int{rules.MTU.Min, rules.MTU.Max}},
		{"sub_auto_update", [2]int{SubAutoUpdateMin, SubAutoUpdateMax}, [2]int{rules.SubAutoUpdate.Min, rules.SubAutoUpdate.Max}},
		{"packages", [2]int{PackagesMax, PackageMaxLength}, [2]int{rules.Packages.MaxItems, rules.Packages.MaxLength}},
		{"server_name", ServerNameMax, rules.ServerName.MaxLength},
		{"actions", Actions, rules.Actions},
	} {
		if !reflect.DeepEqual(p.got, p.want) {
			t.Errorf("%s: code %v, contract %v", p.name, p.got, p.want)
		}
	}
}

// Review A-S1/A-S3 of Crown: IPv4 tails of IPv6 literals are digits only and never before a trailing ::.
func TestIPv6WithIPv4Tails(t *testing.T) {
	if !DNSValid("udp://[::ffff:1.2.3.4]:53") {
		t.Error("udp://[::ffff:1.2.3.4]:53 refused")
	}
	for _, bad := range []string{"udp://[::1.2.3.a]:53", "udp://[::1.2.3.-1]:53", "udp://[::+1.+2.+3.+4]:53", "udp://[1.2.3.4::]:53", "udp://[2001:db8:1.2.3.4::]:53"} {
		if DNSValid(bad) {
			t.Errorf("%s accepted", bad)
		}
	}
}
