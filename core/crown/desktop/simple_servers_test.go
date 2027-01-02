package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"ThroneCore/crown/subscription"
)

func importList(t *testing.T, s *simple, list subscription.StandList) {
	t.Helper()
	s.services.Fetch = func(context.Context, string) (subscription.StandList, error) { return list, nil }
	s.preview(standURL)
	s.handle(command{Action: "confirm"})
	complete(t, s)
}

func frameOf(t *testing.T, s *simple, proto int) map[string]any {
	t.Helper()
	b, err := s.frame(proto)
	if err != nil || len(b) >= jsonLimit {
		t.Fatalf("frame: %v, %d bytes", err, len(b))
	}
	for _, secret := range []string{"synthetic-pass", "127.0.0.9", "203.0.113.1", "aes-128-gcm", "18400", "8388", standURL} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("sensitive value in frame: %s", secret)
		}
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func idOf(t *testing.T, s *simple, name string) string {
	t.Helper()
	for _, v := range s.views() {
		if v.Name == name {
			return v.ID
		}
	}
	t.Fatalf("no %s", name)
	return ""
}

func TestServerListSelectionSurvivesRefreshAndRestart(t *testing.T) {
	s := testSimple(t)
	importList(t, s, standList("🇩🇪 Germany 1", "Нидерланды 2", "🇫🇮 Helsinki"))
	views := s.views()
	if s.state.Phase != "ready" || len(views) != 5 || s.selected.Name != "🇩🇪 Germany 1" {
		t.Fatalf("import: %s %+v", s.state.Phase, views)
	}
	want := []struct {
		availability     string
		selected, choose bool
	}{{available, true, false}, {available, false, true}, {available, false, true}, {"unreachable", false, false}, {"unsupported", false, false}}
	for i, w := range want {
		v := views[i]
		if v.Availability != w.availability || v.Selected != w.selected || v.Selectable != w.choose || len(v.ID) != 16 {
			t.Fatalf("row %d: %+v", i, v)
		}
	}
	frame := frameOf(t, s, 2)
	if frame["listen"] != "127.0.0.1" || frame["scope"] != "proxy" || frame["port"] != float64(standPort) {
		t.Fatalf("proxy scope: %v", frame)
	}

	// Unknown, unavailable and current ids change nothing.
	for _, id := range []string{"0123456789abcdef", idOf(t, s, "Japan Tokyo"), idOf(t, s, "VLESS Reality")} {
		s.handle(command{Action: "select", Server: id})
		if s.selected.Name != "🇩🇪 Germany 1" || s.state.Phase != "ready" {
			t.Fatal("unavailable server chosen")
		}
	}
	nl := idOf(t, s, "Нидерланды 2")
	s.handle(command{Action: "select", Server: nl})
	if s.selected.Name != "Нидерланды 2" || s.state.Server != "Нидерланды 2" || s.selected.Port != 18401 {
		t.Fatalf("select: %+v", s.selected)
	}

	// A refresh that moves the server keeps it chosen with its new port.
	importList(t, s, standList("🇫🇮 Helsinki 2", "Нидерланды 2"))
	if s.record.Selected != nl || s.selected.Port != 18401 || s.selected.Name != "Нидерланды 2" {
		t.Fatalf("refresh lost choice: %+v", s.selected)
	}
	importList(t, s, standList("Extra", "🇩🇪 Germany 1", "Нидерланды 2"))
	if s.record.Selected != nl || s.selected.Port != 18402 {
		t.Fatalf("moved server: %+v", s.selected)
	}
	reopened, err := newSimple("", s.dir, s.services)
	if err != nil || reopened.record.Selected != nl || reopened.selected != s.selected || reopened.state.Phase != "ready" ||
		!slices.Equal(reopened.views(), s.views()) {
		t.Fatalf("restart: %v", err)
	}
	// A replacement must never implicitly switch to an unrelated server.
	importList(t, s, standList("Node A", "Node B"))
	if s.selected.Name != "Нидерланды 2" || s.state.Phase != "failed" {
		t.Fatalf("gone server: %+v", s.selected)
	}
	// A list without any stand server keeps the previous one.
	importList(t, s, subscription.StandList{Group: "x", Entries: standList().Entries})
	if s.state.Phase != "failed" || s.selected.Name != "Нидерланды 2" {
		t.Fatal("empty refresh replaced the list")
	}
}

func TestShortLabelsDoNotReplaceServerIdentity(t *testing.T) {
	s := testSimple(t)
	prefix := strings.Repeat("a", maxNameSize)
	importList(t, s, standList(prefix+"A"))
	id := s.record.Selected
	for _, port := range []uint16{18400, 18401} {
		replacement := standList(prefix + "B")
		replacement.Entries[0].Server.Port = port
		importList(t, s, replacement)
		if s.state.Phase != "failed" || s.selected.Port != 18400 || s.record.Selected != id {
			t.Fatal("a truncated label was used as the server identity")
		}
	}
	original := standList(prefix + "A")
	original.Entries[0].Server.Port = 18401
	importList(t, s, original)
	if s.state.Phase != "ready" || s.selected.Port != 18401 || s.record.Selected != id {
		t.Fatal("an unchanged full name could not refresh")
	}
}

func TestDuplicateServerNamesDoNotSwapTheSelection(t *testing.T) {
	s := testSimple(t)
	list := standList("Same", "Same")
	importList(t, s, list)
	s.choose(s.record.Servers[1].ID)
	list.Entries[0], list.Entries[1] = list.Entries[1], list.Entries[0]
	importList(t, s, list)
	if s.state.Phase != "ready" || s.selected.Port != 18401 || !s.views()[0].Selected {
		t.Fatal("the occurrence number changed the server")
	}
	list.Entries[0].Server.Port = 18402
	importList(t, s, list)
	if s.state.Phase != "failed" || s.selected.Port != 18401 {
		t.Fatal("ambiguous refresh lost the previous selection")
	}
}

func TestSelectionLockedWhileBusy(t *testing.T) {
	s := testSimple(t)
	importList(t, s, standList("A", "B"))
	b := idOf(t, s, "B")
	s.tunnel = func(ctx context.Context, _, _ string, _ []byte, _ chan<- sample) error {
		<-ctx.Done()
		return ctx.Err()
	}
	s.handle(command{Action: "connect"})
	for _, v := range s.views() {
		if v.Selectable {
			t.Fatal("selectable while connecting")
		}
	}
	s.handle(command{Action: "select", Server: b})
	if s.selected.Name != "A" || s.state.Phase != "connecting" {
		t.Fatal("choice changed under a connection")
	}
	s.handle(command{Action: "disconnect"})
	complete(t, s)
	s.preview(standURL)
	s.handle(command{Action: "select", Server: b})
	if s.selected.Name != "A" {
		t.Fatal("choice changed under a confirmation")
	}
}

func TestLegacySelectionAndCorruptList(t *testing.T) {
	dir := t.TempDir()
	b, _ := json.Marshal(fixture())
	if err := os.WriteFile(filepath.Join(dir, legacyFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := newSimple("", dir, StandServices{})
	if err != nil || s.selected != fixture() || len(s.views()) != 1 || !s.views()[0].Selected || s.state.Phase != "ready" {
		t.Fatalf("legacy selection: %v", err)
	}
	r := s.record
	r.Servers = slices.Clone(r.Servers)
	r.Servers[0].Server = nil
	b, _ = json.Marshal(r)
	if err := os.WriteFile(filepath.Join(dir, listFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newSimple("", dir, StandServices{}); err == nil {
		t.Fatal("list without a usable selection accepted")
	}
}

func TestStandConfigHasNoWayAround(t *testing.T) {
	p := fixture()
	good, err := planFor(p, standPort)
	if err != nil || checkStandConfig(good, p) != nil {
		t.Fatalf("stand plan refused: %v", err)
	}
	other := p
	other.Port = 18401
	if checkStandConfig(good, other) == nil {
		t.Fatal("plan for another server accepted")
	}
	wrongPort, _ := planFor(p, 2080)
	if checkStandConfig(wrongPort, p) == nil {
		t.Fatal("plan on another port accepted")
	}
	for _, change := range []func(map[string]any){
		func(c map[string]any) {
			c["outbounds"] = append(c["outbounds"].([]any), map[string]any{"type": "direct", "tag": "direct"})
		},
		func(c map[string]any) { c["route"].(map[string]any)["final"] = "direct" },
		func(c map[string]any) {
			c["route"].(map[string]any)["rules"] = []any{map[string]any{"ip_is_private": true, "outbound": "direct"}}
		},
		func(c map[string]any) { c["inbounds"].([]any)[0].(map[string]any)["listen"] = "0.0.0.0" },
		func(c map[string]any) { c["outbounds"].([]any)[0].(map[string]any)["detour"] = "direct" },
		func(c map[string]any) { c["endpoints"] = []any{} },
		func(c map[string]any) { c["outbounds"].([]any)[0].(map[string]any)["type"] = "direct" },
	} {
		var c map[string]any
		_ = json.Unmarshal(good, &c)
		change(c)
		b, _ := json.Marshal(c)
		if checkStandConfig(b, p) == nil {
			t.Fatalf("unsafe plan accepted: %s", b)
		}
	}
}

func TestOldUIReceivesVersionOneState(t *testing.T) {
	s := testSimple(t)
	importList(t, s, standList("A"))
	frame := frameOf(t, s, 1)
	keys := make([]string, 0, len(frame))
	for k := range frame {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	want := []string{"error", "group", "pending", "phase", "port", "revision", "rx", "seconds", "server", "tx", "version", "visible"}
	if !slices.Equal(keys, want) || frame["version"] != float64(1) || frame["server"] != "A" {
		t.Fatalf("v1 frame: %v", frame)
	}
}

func TestLargeListFitsOneLine(t *testing.T) {
	names := make([]string, 0, 60)
	for i := range 60 {
		names = append(names, strings.Repeat("Ж", 60)+string(rune('A'+i%26))+strings.Repeat("я", i))
	}
	if _, err := classify(standList(names...), standRecord{}); err == nil {
		t.Fatal("accepted a partial subscription")
	}
	list := standList(names...)
	list.Entries = list.Entries[:maxServers]
	r, err := classify(list, standRecord{})
	if err != nil || len(r.Servers) != maxServers {
		t.Fatalf("cap: %v %d", err, len(r.Servers))
	}
	for _, e := range r.Servers {
		if len(e.Name) > maxNameSize || !strings.HasPrefix(e.Name, "Ж") {
			t.Fatalf("name not cut on a rune: %q", e.Name)
		}
	}
	s := testSimple(t)
	if err := s.save(r); err != nil {
		t.Fatal(err)
	}
	s.idle()
	if len(frameOf(t, s, 2)["servers"].([]any)) != maxServers {
		t.Fatal("snapshot silently dropped rows")
	}
	for i := range s.record.Servers {
		s.record.Servers[i].Name = strings.Repeat("<&", maxNameSize/2)
	}
	if len(frameOf(t, s, 2)["servers"].([]any)) != maxServers {
		t.Fatal("HTML characters truncated the snapshot")
	}
}

// The Go types and the schema the Rust types are generated from must agree.
func TestSchemaParity(t *testing.T) {
	root := filepath.Join("..", "..", "..", "desktop", "ui", "schema")
	b, err := os.ReadFile(filepath.Join(root, "ui-protocol.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Crown struct {
			Version      int   `json:"version"`
			Compatible   []int `json:"compatible"`
			MaxLineBytes int   `json:"maxLineBytes"`
		} `json:"x-crown"`
		Defs map[string]struct {
			Enum       []string                   `json:"enum"`
			Required   []string                   `json:"required"`
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(b, &schema); err != nil {
		t.Fatal(err)
	}
	if schema.Crown.Version != protocolVersion || !slices.Equal(schema.Crown.Compatible, compatibleVersions) || schema.Crown.MaxLineBytes != jsonLimit {
		t.Fatalf("x-crown: %+v", schema.Crown)
	}
	// The schema describes both the stand and the negotiated catalog.
	// Keep catalog-only values out of the stand record validator.
	actions := append(slices.Clone(protocolActions),
		"manual", "system", "diagnose", "fixport", "stoprepair", "report", "sources",
		"closesources", "prevsource", "nextsource", "refreshsource", "cancelrefresh",
		"language", "theme", "onboarded", "game", "pages", "routing", "protection", "startup", "telemetryrefresh",
		"telemetrysend", "telemetryhistory", "telemetrynext", "telemetryprev", "leaderboard", "gamename")
	for name, values := range map[string][]string{"Action": actions, "Phase": protocolPhases,
		"Availability": append([]string{"auto", "country"}, availabilities...), "Scope": append(slices.Clone(scopes), "manual", "system", "tun")} {
		if !slices.Equal(schema.Defs[name].Enum, values) {
			t.Fatalf("%s: schema %v, Go %v", name, schema.Defs[name].Enum, values)
		}
	}
	fields := func(v any) []string {
		b, _ := json.Marshal(v)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		var out []string
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	sorted := func(s []string) []string { s = slices.Clone(s); sort.Strings(s); return s }
	keys := func(m map[string]json.RawMessage) []string {
		var out []string
		for k := range m {
			out = append(out, k)
		}
		return sorted(out)
	}
	state := snapshot{Servers: []serverView{}}
	if got := fields(state); !slices.Equal(got, sorted(schema.Defs["State"].Required)) || !slices.Equal(got, keys(schema.Defs["State"].Properties)) {
		t.Fatalf("State: Go %v", got)
	}
	if got := fields(serverView{}); !slices.Equal(got, sorted(schema.Defs["Server"].Required)) || !slices.Equal(got, keys(schema.Defs["Server"].Properties)) {
		t.Fatalf("Server: Go %v", got)
	}
	got := fields(command{ID: 1, Action: "x", Version: 1, URL: "u", Server: "s"})
	got = append(got, fields(profileWireCommand{Question: json.RawMessage("1"), Value: json.RawMessage("{}")})...)
	sort.Strings(got)
	if !slices.Equal(slices.Compact(got), keys(schema.Defs["Command"].Properties)) {
		t.Fatalf("Command: Go %v", got)
	}

	// Golden lines: what CrownUI sends is accepted in order; every state
	// example decodes into the Go type without unknown or missing fields.
	for _, dir := range []string{"", "v1"} {
		f, err := os.Open(filepath.Join(root, "examples", dir, "commands.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		var last uint64
		proto := 0
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			cmd, err := parseCommand(sc.Text(), last, proto)
			if err != nil {
				t.Fatalf("%s: %v", sc.Text(), err)
			}
			if last == 0 {
				proto = cmd.Version
			}
			last = cmd.ID
		}
		f.Close()
		want := protocolVersion
		if dir == "v1" {
			want = 1
		}
		if proto != want {
			t.Fatalf("%s hello: %d", dir, proto)
		}
		b, err := os.ReadFile(filepath.Join(root, "examples", dir, "states.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\r", "")), "\n") {
			var probe map[string]any
			_ = json.Unmarshal([]byte(line), &probe)
			var v any = &snapshot{}
			wantFields := fields(snapshot{Servers: []serverView{}})
			if dir == "v1" {
				v, wantFields = &snapshotV1{}, fields(snapshotV1{})
			}
			d := json.NewDecoder(strings.NewReader(line))
			d.DisallowUnknownFields()
			got := make([]string, 0, len(probe))
			for k := range probe {
				got = append(got, k)
			}
			if err := d.Decode(v); err != nil || !slices.Equal(sorted(got), wantFields) {
				t.Fatalf("%s: %v", line, err)
			}
			if !slices.Contains(protocolPhases, probe["phase"].(string)) {
				t.Fatalf("phase %v", probe["phase"])
			}
		}
	}
}
