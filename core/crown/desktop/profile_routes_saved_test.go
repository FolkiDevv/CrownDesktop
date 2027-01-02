package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/service"
)

// Use the pinned Qt table definitions inside the synthetic private library.
// No attachment, migration, network, OS resolver or core is involved.
func structuredFixture(t *testing.T, extra string) *profileWindow {
	t.Helper()
	w := routeFixture(t, false)
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "experiments", "qt-296", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	query := "DROP TABLE route_rules; DROP TABLE route_profiles;"
	for _, table := range []string{"route_profiles", "route_rules"} {
		_, tail, ok := strings.Cut(string(raw), "CREATE TABLE "+table+" (")
		body, _, end := strings.Cut(tail, "\n);")
		if !ok || !end {
			t.Fatal("missing Qt table")
		}
		query += "CREATE TABLE " + table + " (" + body + "\n);"
	}
	routeSQL(t, w, query+`
 INSERT INTO settings VALUES ('direct_dns','9.9.9.9'),('remote_dns','https://9.9.9.9/dns-query'),('enable_dns_routing','0');
 INSERT INTO route_profiles(id,name,display_order) VALUES(1,'local-private',2);
 INSERT INTO route_profiles(id,name,display_order,default_outbound_id,custom_dns,dns_json) VALUES
 (2,'sensitive-route',1,-3,1,'{"remote_dns":"https://1.1.1.1/dns-query","remote_dns_disable_ipv6":true,"direct_dns":"8.8.8.8","direct_dns_disable_ipv6":true,"dns_final_out":"direct","enable_dns_routing":true,"fake_dns":false,"fakeip_disable_ipv6":false}');
 INSERT INTO route_rules(route_profile_id,rule_order,type,domain_json,outbound_id,disabled) VALUES
 (2,3,1,'["private.example"]',-1,0),(2,1,1,'["disabled.example"]',-1,1),(1,0,2,'["global.example"]',-2,0);
 INSERT INTO route_rules(route_profile_id,rule_order,type,domain_suffix_json,outbound_id) VALUES(2,0,2,'["private.example"]',-2);
 INSERT INTO route_rules(route_profile_id,rule_order,type,process_name_json,action,no_drop) VALUES(2,2,6,'["private-app"]','reject',1);
 INSERT INTO route_rules(route_profile_id,rule_order,type,domain_json,outbound_id,invert,port_json) VALUES(2,4,0,'["inverse.example"]',-2,1,'["8443"]');
 `+extra)
	return reopenRouteWindow(t, w)
}

type testDNSRegistry struct{}

func (testDNSRegistry) OptionTypes() []string { return []string{"local", "udp", "https"} }
func (testDNSRegistry) CreateOptions(kind string) (any, bool) {
	switch kind {
	case "local":
		return new(option.LocalDNSServerOptions), true
	case "udp":
		return new(option.RemoteDNSServerOptions), true
	case "https":
		return new(option.RemoteHTTPSDNSServerOptions), true
	}
	return nil, false
}

func structuredPlan(t *testing.T, w *profileWindow) []byte {
	t.Helper()
	req, err := clientRequest(t, w, &ProfileConnector{})
	if err != nil || w.list.port == 0 {
		t.Fatal("refused complete source", err, routeSnapshot(t, w).Saved.Reason)
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(req.Config, &top) != nil {
		t.Fatal("not a plan")
	}
	if _, err := sjson.UnmarshalExtendedContext[option.RouteOptions](t.Context(), top["route"]); err != nil {
		t.Fatal(err)
	}
	ctx := service.ContextWith[option.DNSTransportOptionsRegistry](t.Context(), testDNSRegistry{})
	if _, err := sjson.UnmarshalExtendedContext[option.DNSOptions](ctx, top["dns"]); err != nil {
		t.Fatal(err)
	}
	return req.Config
}

func TestStructuredSwitchRestart(t *testing.T) {
	w := structuredFixture(t, "")
	v := routeSnapshot(t, w)
	if v.Editable || v.Overrides || v.Mode != routing.ModeCustom || v.Saved == nil || len(v.Saved.Items) != 2 || !v.Saved.Items[0].Available ||
		!v.Saved.Items[1].Active || !v.Saved.Items[0].DNS || len(v.Saved.Items[0].Rules) != 5 || !v.Saved.Items[0].Rules[1].Disabled ||
		!v.Saved.Items[0].Rules[4].Invert || v.Saved.Items[0].Final != "block" {
		t.Fatal("missing ordered summaries", v.Saved)
	}
	raw, _ := json.Marshal(v)
	for _, secret := range []string{"private", "sensitive", "example", "8.8.8.8", "1.1.1.1", "8443", "route_profile"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("leaked route data")
		}
	}
	before := structuredPlan(t, w)
	if bytes.Count(before, []byte("9.9.9.9")) != 2 || bytes.Count(before, []byte("global.example")) != 1 {
		t.Fatal("inherited DNS changed")
	}
	command := fmt.Sprintf(`"saved":%q`, v.Saved.Items[0].Key)
	replay := routeAction(t, w, command)
	generation := w.list.generation
	routeWrite(t, w, command)
	w.routeCommand(t.Context(), replay)
	if w.choiceDone != nil || w.routeError != "changed" || w.list.generation != generation+1 {
		t.Fatal("replay")
	}
	config := structuredPlan(t, w)
	if bytes.Contains(config, []byte("disabled")) || bytes.Contains(config, []byte("9.9.9.9")) {
		t.Fatal("disabled or global data escaped")
	}
	var top struct {
		Route struct {
			Rules    []map[string]any
			Final    string
			Resolver map[string]string `json:"default_domain_resolver"`
		}
		DNS       struct{ Rules, Servers []map[string]any }
		Outbounds []map[string]any
	}
	if json.Unmarshal(config, &top) != nil {
		t.Fatal("invalid config")
	}
	r := top.Route.Rules
	if len(r) != 8 || r[0]["outbound"] != "proxy" || r[0]["port"] != float64(443) || r[1]["action"] != "sniff" || r[2]["action"] != "hijack-dns" ||
		r[3]["outbound"] != "direct" || r[3]["domain_suffix"] == nil || r[4]["action"] != "reject" || r[4]["no_drop"] != true ||
		r[5]["outbound"] != "proxy" || r[6]["invert"] != true || r[6]["port"] == nil || r[7]["action"] != "reject" || top.Route.Final != "direct" ||
		len(top.Outbounds) != 2 || top.Outbounds[1]["tag"] != "direct" {
		t.Fatal("wrong rule order, action or default")
	}
	d := top.DNS.Rules
	s := top.DNS.Servers
	if len(d) != 8 || len(s) != 3 || s[0]["server"] != "1.1.1.1" || s[0]["detour"] != "proxy" || s[1]["server"] != "8.8.8.8" ||
		s[2]["type"] != "local" || top.Route.Resolver["strategy"] != "ipv4_only" || top.Route.Resolver["server"] != "dns-direct" ||
		d[2]["action"] != "predefined" || d[2]["domain_suffix"] == nil || d[3]["server"] != "dns-direct" || d[4]["domain"] == nil ||
		d[5]["server"] != "dns-remote" || d[6]["query_type"] == nil || d[7]["server"] != "dns-direct" || len(d[7]) != 2 ||
		bytes.Count(config, []byte("inverse.example")) != 1 {
		t.Fatal("wrong resolver routing")
	}
	w = reopenRouteWindow(t, w)
	if !bytes.Equal(config, structuredPlan(t, w)) {
		t.Fatal("restart changed plan")
	}
	routeWrite(t, w, fmt.Sprintf(`"saved":%q`, routeSnapshot(t, w).Saved.Items[1].Key))
	if !bytes.Equal(before, structuredPlan(t, w)) {
		t.Fatal("global DNS or rules not restored")
	}
}

func TestStructuredGroupAndLiveLocks(t *testing.T) {
	w := structuredFixture(t, "UPDATE groups SET route_id=2")
	v := routeSnapshot(t, w)
	if !v.Group || !v.DNS || !v.Saved.Items[0].Group || !v.Saved.Items[0].Active || v.Saved.Items[1].Available ||
		!bytes.Contains(structuredPlan(t, w), []byte("private-app")) {
		t.Fatal("group precedence")
	}
	w.routeCommand(t.Context(), routeAction(t, w, fmt.Sprintf(`"saved":%q`, v.Saved.Items[1].Key)))
	if w.choiceDone != nil || w.routeError != "unsupported" {
		t.Fatal("group changed")
	}
	routeSQL(t, w, "UPDATE groups SET route_id=-1")
	if req, err := clientRequest(t, w, &ProfileConnector{}); err == nil || len(req.Config) > 0 {
		t.Fatal("stale group accepted")
	}
	w = reopenRouteWindow(t, w)
	command := fmt.Sprintf(`"saved":%q`, routeSnapshot(t, w).Saved.Items[0].Key)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.cancel, w.state.Phase = cancel, "connected"
	w.routeCommand(ctx, routeAction(t, w, command))
	if ctx.Err() != nil || w.choiceDone != nil || w.routeJob != nil || w.routeError != "unsupported" {
		t.Fatal("disrupted live session")
	}
}

func TestStructuredMissingAndUnsafe(t *testing.T) {
	w := routeFixture(t, false)
	routeSQL(t, w, "INSERT INTO route_rules VALUES(1,0)")
	w = reopenRouteWindow(t, w)
	if w.list.port != 0 || routeSnapshot(t, w).Saved.Reason != "incomplete" {
		t.Fatal("flags became a route")
	}
	for _, q := range []string{
		"UPDATE route_profiles SET dns_json='{}' WHERE id=2",
		"UPDATE route_profiles SET dns_json=replace(dns_json,'1.1.1.1','user:pass@127.0.0.1')",
		"UPDATE route_profiles SET dns_json=replace(dns_json,'false','null')",
		"UPDATE route_profiles SET dns_json=replace(dns_json,'{','{\"extra\":true,')",
		"UPDATE route_profiles SET source_gid=1",
		"UPDATE route_profiles SET remote_rules='[1]'",
		"UPDATE route_profiles SET endpoint_profile_ids='[1]'",
		"UPDATE route_profiles SET is_raw=1",
		"UPDATE route_profiles SET default_outbound_id=8",
		"UPDATE route_rules SET domain_suffix_json=NULL WHERE rule_order=0",
		"UPDATE route_rules SET outbound_id=-1 WHERE rule_order=0",
		"UPDATE route_rules SET rule_set_json='[\"https://private.example/r\"]'",
		"UPDATE route_rules SET domain_json=x'00' WHERE disabled=1",
		"UPDATE route_rules SET action='unknown'",
		"UPDATE route_rules SET type=13",
		"DELETE FROM route_rules WHERE rule_order=1",
		"ALTER TABLE route_rules ADD COLUMN unknown TEXT",
		"INSERT INTO settings VALUES('use_dns_object','1')",
		"INSERT INTO settings VALUES('kill_switch','1')",
	} {
		t.Run(q, func(t *testing.T) {
			w := structuredFixture(t, q)
			v := routeSnapshot(t, w)
			req, err := clientRequest(t, w, &ProfileConnector{})
			if err == nil || len(req.Config) != 0 || v.Saved == nil || v.Saved.Reason == "" || v.Editable || w.list.port != 0 {
				t.Fatal("unsupported source accepted", v.Saved)
			}
		})
	}
}

func TestStructuredStaleAndRollback(t *testing.T) {
	for _, q := range []string{
		"UPDATE route_rules SET domain_json='[\"changed.example\"]' WHERE disabled=1",
		"UPDATE settings SET value='1.1.1.1' WHERE key='direct_dns'",
		"UPDATE route_profiles SET name='changed'",
		"UPDATE groups SET route_id=1",
		"UPDATE profiles SET outbound_json='{}'",
	} {
		w := structuredFixture(t, "")
		key := routeSnapshot(t, w).Saved.Items[0].Key
		routeSQL(t, w, q)
		if _, err := w.source.selectSaved(t.Context(), w.list, key); !errors.Is(err, catalog.ErrChanged) {
			t.Fatal("stale save", err)
		}
		if req, err := clientRequest(t, w, &ProfileConnector{}); err == nil || len(req.Config) != 0 {
			t.Fatal("stale plan")
		}
	}
	w := structuredFixture(t, `CREATE TABLE reject_saved(id INTEGER REFERENCES route_profiles(id) DEFERRABLE INITIALLY DEFERRED);
 CREATE TRIGGER reject_update AFTER UPDATE OF prefs ON crown_library BEGIN INSERT INTO reject_saved VALUES(-1); END`)
	key := routeSnapshot(t, w).Saved.Items[0].Key
	if _, err := w.source.selectSaved(t.Context(), w.list, key); err == nil {
		t.Fatal("commit should fail")
	}
	if req, err := clientRequest(t, w, &ProfileConnector{}); err != nil || !bytes.Contains(req.Config, []byte("global.example")) {
		t.Fatal("commit leaked", err)
	}
	routeSQL(t, w, "DROP TRIGGER reject_update")
	routeWrite(t, w, fmt.Sprintf(`"saved":%q`, key))
	if w.list.view.Routes.GlobalRoute != 2 {
		t.Fatal("retry failed")
	}
}

func TestStructuredDefaultDNSAndLimits(t *testing.T) {
	w := structuredFixture(t, `DELETE FROM settings WHERE key IN ('direct_dns','remote_dns','enable_dns_routing');
 UPDATE route_profiles SET default_outbound_id=-2 WHERE id=1;
 UPDATE route_rules SET domain_json=NULL,type=0,ip_cidr_json='["192.0.2.0/24"]',process_name_json='["test-app"]' WHERE route_profile_id=1;`)
	raw := structuredPlan(t, w)
	for _, want := range []string{`"server":"8.8.8.8"`, `"tag":"dns-direct","type":"local"`, `"server":"dns-remote"`, `"ip_cidr":["192.0.2.0/24"]`, `"final":"direct"`} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Fatal("missing default", want)
		}
	}
	c := &ProfileConnector{allowPlan: localRelayPlan}
	if req, err := clientRequest(t, w, c); err == nil || len(req.Config) > 0 {
		t.Fatal("relay accepted saved DNS")
	}
	if req, err := clientRequest(t, w, &ProfileConnector{protected: true}); err == nil || len(req.Config) > 0 {
		t.Fatal("TUN accepted saved DNS")
	}
	w.source.library.options = freshOptions(true)
	next, err := w.source.load(t.Context(), nil)
	if err != nil || next.port != 0 || next.routes.saved.Reason != "unsupported" {
		t.Fatal("VM library enabled saved plans", err)
	}
	w.source.library.options = freshOptions(false)
	routeSQL(t, w, `UPDATE crown_library SET prefs=json_set(CAST(prefs AS TEXT),'$.simple_routing',json('{"mode":"smart","choices":{},"own":[]}'))`)
	next, err = w.source.load(t.Context(), nil)
	if err != nil || next.port != 0 || next.routes.saved.Reason != "unsupported" {
		t.Fatal("managed conflict accepted", err)
	}
}

func TestStructuredWriteRecheck(t *testing.T) {
	w := structuredFixture(t, `CREATE TRIGGER tamper AFTER UPDATE OF prefs ON crown_library BEGIN UPDATE route_rules SET domain_json='["tamper.example"]' WHERE disabled=1; END`)
	before := structuredPlan(t, w)
	field := fmt.Sprintf(`"saved":%q`, routeSnapshot(t, w).Saved.Items[0].Key)
	w.routeCommand(t.Context(), routeAction(t, w, field+`,"mode":"smart"`))
	if w.choiceDone != nil || w.routeError != "invalid" {
		t.Fatal("accepted additional fields")
	}
	w.routeCommand(t.Context(), routeAction(t, w, field))
	if w.choiceDone == nil {
		t.Fatal("save not started")
	}
	result := <-w.choiceDone
	w.finishChoice(result)
	w.routeSaved(t.Context(), result.err)
	if !errors.Is(result.err, catalog.ErrChanged) || !bytes.Equal(before, structuredPlan(t, w)) {
		t.Fatal("write changed a rule")
	}
	routeSQL(t, w, "DROP TRIGGER tamper")
	routeWrite(t, w, field)
	if w.list.view.Routes.GlobalRoute != 2 {
		t.Fatal("retry after failed command")
	}
}
