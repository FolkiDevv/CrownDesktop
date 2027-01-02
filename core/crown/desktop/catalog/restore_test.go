package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/routing"
	services "ThroneCore/crown/routing"
	"ThroneCore/crown/subscription"
	_ "modernc.org/sqlite"
)

const saved = `{
 "server_choice":"server:12","servers_choice":"server:11",
 "traffic_mode":"auto","managed_route_smart":1,"managed_route_whitelist":2,
 "managed_group":9,
 "managed_profiles":{
  "servers.auto":{"id":90,"type":"autoselector"},
  "servers.country":{"id":91,"type":"autoselector"},
  "servers.auto_whitelist":{"id":92,"type":"autoselector"},
  "user.other":{"id":93,"type":"autoselector"}
 },
 "routing_service_choices":["mail:vpn","chat:direct","mail:direct"],
 "routing_own_rules":[
  {"kind":"program","direction":"direct","value":"C:\\Programs\\game.exe"},
  {"kind":"domain","direction":"vpn","value":"example.test"}
 ],
 "future":{"account":"hidden-token"}
}`

func run(t testing.TB, tx *sql.Tx, q string, args ...any) {
	t.Helper()
	if _, err := tx.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

func fixture(t testing.TB) *sql.Tx {
	t.Helper()
	tx, _ := databaseFixture(t, ":memory:")
	return tx
}

func databaseFixture(t testing.TB, path string) (*sql.Tx, *sql.DB) {
	t.Helper()
	schema, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "experiments", "qt-296", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback() })
	run(t, tx, string(schema))
	run(t, tx, `INSERT INTO groups(id,url,archive,route_id) VALUES
 (0,' ',0,-1),(1,'https://example.test/hidden-token',0,3),(2,'https://example.test',1,-1),(9,'',0,-1);
 INSERT INTO route_profiles(id,custom_dns) VALUES(1,0),(2,0),(3,1);
 INSERT INTO profiles(id,gid,type,test_country,outbound_json) VALUES
 (11,1,'trojan','DE','{}'),(12,1,'trojan','nl','{}'),(13,1,'trojan','DE','{}'),
 (14,1,'trojan','NL','{}'),(21,0,'trojan','FR','{}'),(22,2,'trojan','DE','{}'),
 (90,9,'autoselector',NULL,'{}'),(91,9,'autoselector',NULL,'{}'),
 (92,9,'trojan',NULL,'{}'),(93,9,'autoselector',NULL,'{}');`)
	return tx, db
}

func link(id int64, name string) string {
	return fmt.Sprintf("trojan://hidden-password@10.0.0.%d:443?sni=example.test#%s", id, name)
}

func records(start int64, names ...string) []subscription.Record {
	var entries []subscription.Entry
	for i, name := range names {
		entries = append(entries, subscription.ParseBody([]byte(link(start+int64(i), name)))...)
	}
	return subscription.Reconcile(nil, entries, func() int64 { start++; return start - 1 }).Records
}

func source() subscription.State {
	return subscription.State{Groups: []subscription.Group{
		{ID: 1, Records: records(11, "same", "same", "  🇫🇮   VIP ", "DE WL")},
		{ID: 0, Records: records(21, "own")},
		{ID: 2, Records: records(22, "archived")},
		{ID: 9, Records: records(92, "service")},
	}}
}

func read(t testing.TB, tx *sql.Tx, raw string, state subscription.State) View {
	t.Helper()
	v, err := Restore(t.Context(), tx, []byte(raw), state, []string{"WL"})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestRestoreQtSnapshot(t *testing.T) {
	tx := fixture(t)
	raw := []byte(saved)
	state := source()
	run(t, tx, "PRAGMA query_only=ON")
	v, err := Restore(t.Context(), tx, raw, state, []string{"WL"})
	if err != nil {
		t.Fatal(err)
	}
	if v.State.Choice != "server:12" || v.Selection.Effective != routing.ServerChoice(12) || v.Selection.Lost != "" {
		t.Fatal(v.Selection)
	}
	if v.Mode != routing.ModeCustom || v.State.Mode != routing.ModeAuto || v.Routes.Effective() != 3 || !v.Routes.GroupRoute.OwnDNS || v.Routes.WhitelistRoute != 2 {
		t.Fatal(v.Mode, v.Routes)
	}
	if _, err := routing.PlanMode(v.Routes, v.State.Mode, routing.ModeSmart, true, false); !errors.Is(err, routing.ErrNeedsConfirmation) {
		t.Fatal(err)
	}
	if v.State.Choices["mail"] != services.Direct || v.State.Choices["chat"] != services.Direct || len(v.State.Own) != 2 || v.State.Own[0].Value != `C:\Programs\game.exe` {
		t.Fatal("preferences lost")
	}
	reg := v.State.Registry
	if reg.Group != 9 || len(reg.Profiles) != 2 || reg.Profiles[routing.KeyAuto].ID != 90 || reg.Profiles[routing.KeyCountry].Type != routing.SelectorType {
		t.Fatal(reg)
	}
	if len(v.Servers.Subscriptions) != 4 || len(v.Servers.Own) != 1 || v.Servers.Own[0].ID != 21 {
		t.Fatal("group classification")
	}
	for id, want := range map[int64]string{11: "DE", 12: "NL", 13: "FI", 21: "FR"} {
		if s, ok := v.Servers.Find(id); !ok || s.Country != want {
			t.Errorf("%d: %+v", id, s)
		}
	}
	if s, _ := v.Servers.Find(13); s.Name != "🇫🇮 VIP" {
		t.Errorf("%q", s.Name)
	}
	if s, _ := v.Servers.Find(14); !s.Whitelist {
		t.Error("missing whitelist marker")
	}
	if spec, ok := routing.CountrySpec(v.Servers, 1, "DE"); !ok || !slices.Equal(spec.Members(), []int64{11}) {
		t.Error("whitelist server entered country selector")
	}
	if strings.Contains(fmt.Sprint(v), "hidden-") {
		t.Error("raw link or settings leaked into view")
	}
	if string(raw) != saved || !reflect.DeepEqual(state, source()) {
		t.Error("modified inputs")
	}
	if next := read(t, tx, saved, state); !reflect.DeepEqual(v, next) {
		t.Error("non-repeatable restore")
	}
}

func TestReconcileAndRestart(t *testing.T) {
	tx := fixture(t)
	state := source()
	g := &state.Groups[0]
	var incoming []subscription.Entry
	for i, name := range []string{"same", "renamed", "FI", "DE WL"} {
		incoming = append(incoming, subscription.ParseBody([]byte(strings.Replace(link(int64(11+i), name), "hidden-password", "rotated", 1)))...)
	}
	g.Records = subscription.Reconcile(g.Records, incoming, func() int64 { t.Fatal("ID changed"); return 0 }).Records
	v := read(t, tx, saved, state)
	s, ok := v.Servers.Find(12)
	if !ok || s.Name != "renamed" || v.Selection.Effective.Server != 12 {
		t.Fatal("selection lost on refresh")
	}
	g.Records[1].Raw = link(44, "unexpected")
	v = read(t, tx, saved, state)
	if v.Selection.Lost != routing.LossServerUnavailable || v.Selection.Effective != routing.AutoChoice() || v.State.Choice != "server:12" {
		t.Fatal(v.Selection)
	}
	g.Records = slices.Delete(g.Records, 1, 2)
	run(t, tx, "DELETE FROM profiles WHERE id=12")
	v = read(t, tx, saved, state)
	if v.Selection.Lost != routing.LossServerGone || v.State.Choice != "server:12" {
		t.Fatal(v.Selection)
	}
}

func TestManagedAndCountry(t *testing.T) {
	tx := fixture(t)
	state := source()
	raw := strings.Replace(saved, "server:12", "country:1:nl", 1)
	v := read(t, tx, raw, state)
	spec, ok := routing.CountrySpec(v.Servers, 1, "NL")
	if !ok || !slices.Equal(spec.Members(), []int64{12}) || v.Selection.Lost != "" || v.Mode != routing.ModeAuto || v.Routes.Effective() != 1 {
		t.Fatal(v.Selection, v.Routes)
	}
	run(t, tx, "UPDATE profiles SET gid=0 WHERE id=91; UPDATE groups SET route_id=2 WHERE id=9")
	v = read(t, tx, strings.Replace(raw, "country:1:nl", "country:1:IT", 1), state)
	if v.State.Registry.IsManaged(91) || v.Selection.Lost != routing.LossCountryEmpty || v.Selection.Effective.Code != "IT" {
		t.Fatal(v.Selection, v.State.Registry)
	}
	v = read(t, tx, strings.Replace(raw, "country:1:nl", "auto", 1), state)
	if v.Mode != routing.ModeWhitelist {
		t.Fatal(v.Routes)
	}
}

func TestRefuseInconsistentSnapshot(t *testing.T) {
	for _, q := range []string{
		"UPDATE groups SET route_id=80 WHERE id=1",
		"UPDATE profiles SET gid=0 WHERE id=12",
		"UPDATE profiles SET type='socks' WHERE id=12",
		"UPDATE profiles SET type=CAST(type AS BLOB) WHERE id=90",
		"DELETE FROM profiles WHERE id=12",
		"INSERT INTO profiles(id,gid,type,outbound_json) VALUES(77,1,'trojan','{}')",
		"INSERT INTO settings VALUES('current_route_id','hidden-token')",
	} {
		tx := fixture(t)
		run(t, tx, q)
		if v, err := Restore(t.Context(), tx, []byte(saved), source(), nil); err != ErrSnapshot || !reflect.DeepEqual(v, View{}) {
			t.Errorf("%s: %v", q, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Restore(ctx, fixture(t), nil, source(), nil); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestPreferences(t *testing.T) {
	if _, st, err := readPreferences(nil); err != nil || st.Choice != "auto" || st.Mode != "" {
		t.Fatal(err, st)
	}
	for _, bad := range []string{
		"", `null`, `[]`, `{"server_choice":"server:12","\u0073erver_choice":"server:11"}`,
		`{"managed_profiles":{"servers.auto":{"id":90,"id":91}}}`,
		`{"traffic_mode":"unknown"}`, `{"server_choice":"country:5:QQ"}`,
		`{"routing_service_choices":["direct:maybe"]}`, `{"routing_service_choices":["Bad Id:vpn"]}`,
		`{"routing_own_rules":[{"kind":"domain","direction":"direct","value":"1.2.3.4"}]}`,
		`{"routing_own_rules":[{"kind":"program","direction":"vpn","value":"relative/hidden-token"}]}`,
	} {
		if _, _, err := readPreferences([]byte(bad)); err != ErrSettings {
			t.Errorf("accepted %q: %v", bad, err)
		}
	}
	// Keep the Qt keys exact, without matching alternate casing.
	if _, st, err := readPreferences([]byte(`{"SERVER_CHOICE":"server:1"}`)); err != nil || st.Choice != "auto" {
		t.Fatal(st, err)
	}
	raw, _ := json.Marshal(map[string]any{"routing_own_rules": make([]routing.OwnRule, routing.MaxOwnRules+1)})
	if _, _, err := readPreferences(raw); err != ErrSettings {
		t.Fatal("unbounded rules")
	}
}

func BenchmarkRestore(b *testing.B) {
	for _, n := range []int{0, 1000} {
		b.Run(fmt.Sprintf("extra_%d", n), func(b *testing.B) { benchmarkRestore(b, n) })
	}
}

func benchmarkRestore(b *testing.B, n int) {
	tx := fixture(b)
	state := source()
	labels := []string{"🇩🇪 Berlin", "Дубай", "Japan", "United Kingdom", "same", "WL Нидерланды", "[FI] Nord", "США"}
	for i := 0; i < n; i++ {
		id := int64(1000 + i)
		raw := fmt.Sprintf("trojan://synthetic@10.77.0.%d:%d?sni=example.test#%s-%d", 1+i%240, 1000+i, labels[i%len(labels)], i)
		entry := subscription.ParseBody([]byte(raw))[0]
		if a := entry.Check(); !a.Available() {
			b.Fatalf("fixture %d: %s (%s)", i, a.Reason, a.Detail)
		}
		state.Groups[0].Records = append(state.Groups[0].Records, subscription.Record{ID: id, Entry: entry})
		run(b, tx, "INSERT INTO profiles(id,gid,type,test_country,outbound_json) VALUES(?,1,'trojan','NL','{}')", id)
	}
	run(b, tx, "PRAGMA query_only=ON")
	raw := []byte(saved)
	words := []string{"WL"}
	b.ReportAllocs()
	for b.Loop() {
		if v, err := Restore(b.Context(), tx, raw, state, words); err != nil || len(v.Servers.Subscriptions) != 4+n {
			b.Fatalf("restore returned %d subscription servers, err=%v", len(v.Servers.Subscriptions), err)
		}
	}
}
