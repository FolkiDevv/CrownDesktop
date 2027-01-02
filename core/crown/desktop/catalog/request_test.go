package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
)

const proxyChoice = `{"server_choice":"server:12","traffic_mode":"custom","managed_group":9,"connection_method":"proxy_only"}`

func proxyFixture(t testing.TB) (*sql.Tx, View) {
	t.Helper()
	tx := qtFixture(t)
	run(t, tx, `UPDATE groups SET route_id=-1 WHERE id=1;
 INSERT INTO settings VALUES ('inbound_socks_port','17321'),('remember_id','11'),
 ('inbound_address','127.0.0.1'),('enable_warp','true'),('exit_through','server'),
 ('custom_route','{"rules":[]}'),('custom_inbound','{"inbounds":[]}')`)
	v, err := FromQt(t.Context(), tx, []byte(proxyChoice), nil)
	if err != nil {
		t.Fatal(err)
	}
	return tx, v
}

func TestProxyRequest(t *testing.T) {
	tx, v := proxyFixture(t)
	run(t, tx, `INSERT INTO route_rules(route_profile_id,rule_order,disabled) VALUES(1,1,1); PRAGMA query_only=ON`)
	r, err := v.ProxyRequest(t.Context(), tx, []byte(proxyChoice))
	if err != nil {
		t.Fatal(err)
	}
	if r.ProfileID != 12 || r.Mode != connection.ModeProxyOnly || !r.Interactive || r.Listener != (connection.Listener{Host: "127.0.0.1", Port: 17321}) || r.KillSwitch {
		t.Fatal("request did not preserve the saved server and listener")
	}
	var config struct {
		In []struct {
			Listen string
			Port   int `json:"listen_port"`
		} `json:"inbounds"`
		Out   []struct{ Type, Server, Tag string } `json:"outbounds"`
		Route struct{ Final string }
	}
	if json.Unmarshal(r.Config, &config) != nil || len(config.In) != 1 || len(config.Out) != 1 || config.In[0].Listen != "127.0.0.1" || config.In[0].Port != 17321 || config.Out[0].Server != "10.2.0.12" || config.Out[0].Type != "shadowsocks" || config.Out[0].Tag != config.Route.Final {
		t.Fatal("wrong listener, destination or final")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := v.ProxyRequest(ctx, tx, []byte(proxyChoice)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestProxyRequestRefusesStaleChoice(t *testing.T) {
	for _, q := range []string{
		"UPDATE profiles SET outbound_json=json_set(outbound_json,'$.password','changed') WHERE id=12",
		"UPDATE profiles SET type='socks' WHERE id=12",
		"UPDATE groups SET archive=1 WHERE id=1",
		"DELETE FROM groups_order WHERE group_id=1",
		"UPDATE groups SET profiles_json='[11,14,13]' WHERE id=1",
		"UPDATE groups SET route_id=2 WHERE id=1",
		"DELETE FROM profiles WHERE id=12",
	} {
		tx, v := proxyFixture(t)
		run(t, tx, q)
		req, err := v.ProxyRequest(t.Context(), tx, []byte(proxyChoice))
		if !errors.Is(err, ErrChanged) || req.Config != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	tx, v := proxyFixture(t)
	for _, raw := range []string{
		strings.Replace(proxyChoice, "server:12", "server:11", 1),
		strings.Replace(proxyChoice, "proxy_only", "tun", 1),
		strings.Replace(proxyChoice, "proxy_only", "proxy", 1),
		strings.Replace(proxyChoice, "custom", "smart", 1),
		`{"server_choice":"server:12","traffic_mode":"custom"}`,
		`{"server_choice":"server:12","traffic_mode":"custom","connection_method":"proxy_only","connection_method":"tun"}`,
	} {
		if req, err := v.ProxyRequest(t.Context(), tx, []byte(raw)); err == nil || req.Config != nil {
			t.Error("accepted a different choice or mode")
		}
	}
	v.Selection.Lost = routing.LossServerUnavailable
	if _, err := v.ProxyRequest(t.Context(), tx, []byte(proxyChoice)); !errors.Is(err, routing.ErrNoTarget) {
		t.Fatal(err)
	}
}

func TestProxyRequestPreservesRequiredSettings(t *testing.T) {
	for _, q := range []string{
		"UPDATE groups SET front_proxy_id=11 WHERE id=1",
		"UPDATE groups SET landing_proxy_id=11 WHERE id=1",
		"UPDATE route_profiles SET default_outbound_id=-2 WHERE id=1",
		"UPDATE route_profiles SET custom_dns=1 WHERE id=1",
		"UPDATE route_profiles SET is_raw=1 WHERE id=1",
		"UPDATE route_profiles SET is_remote=1 WHERE id=1",
		"UPDATE route_profiles SET endpoint_profile_ids='[11]' WHERE id=1",
		"INSERT INTO route_rules(route_profile_id,rule_order) VALUES(1,1)",
		"UPDATE settings SET value='0.0.0.0' WHERE key='inbound_address'",
		"UPDATE settings SET value='warp' WHERE key='exit_through'",
		"DELETE FROM settings WHERE key='exit_through'",
		"DELETE FROM settings WHERE key='exit_through'; UPDATE settings SET value='unknown' WHERE key='enable_warp'",
		"INSERT INTO settings VALUES('kill_switch','1')",
		"INSERT INTO settings VALUES('random_inbound_port','true')",
		"INSERT INTO settings VALUES('inbound_auth','true')",
		"INSERT INTO settings VALUES('use_dns_object','true')",
		"INSERT INTO settings VALUES('direct_dns','192.0.2.53')",
		"INSERT INTO settings VALUES('core_dns_in_port','5533')",
		"INSERT INTO settings VALUES('tun_mode_enabled','true')",
		"INSERT INTO settings VALUES('system_proxy_enabled','true')",
		"UPDATE settings SET value='hidden-secret' WHERE key='custom_inbound'",
	} {
		tx, v := proxyFixture(t)
		run(t, tx, q)
		req, err := v.ProxyRequest(t.Context(), tx, []byte(proxyChoice))
		if !errors.Is(err, ErrUnsupported) || req.Config != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
}

func TestProxyRequestRejectsNonTextSettings(t *testing.T) {
	for _, q := range []string{
		"INSERT INTO settings VALUES (CAST('kill_switch' AS BLOB),'1')",
		"INSERT INTO settings VALUES (NULL,'1')",
		"UPDATE settings SET value=CAST(value AS BLOB) WHERE key='inbound_address'",
		"INSERT INTO settings VALUES ('inbound_auth',CAST('false' AS BLOB))",
		"UPDATE settings SET key=CAST(key AS BLOB) WHERE key='inbound_socks_port'",
	} {
		tx, v := proxyFixture(t)
		run(t, tx, q)
		req, err := v.ProxyRequest(t.Context(), tx, []byte(proxyChoice))
		if !errors.Is(err, ErrSnapshot) || req.Config != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
}

func BenchmarkProxyRequest(b *testing.B) {
	b.Run("small", func(b *testing.B) { benchmarkRequest(b, 0, false) })
	b.Run("large/refresh", func(b *testing.B) { benchmarkRequest(b, 1000, true) })
	b.Run("large/selected", func(b *testing.B) { benchmarkRequest(b, 1000, false) })
}

func benchmarkRequest(b *testing.B, n int, refresh bool) {
	tx, _ := proxyFixture(b)
	addQtProfiles(b, tx, n)
	run(b, tx, "PRAGMA query_only=ON")
	raw := []byte(proxyChoice)
	read := func() View {
		v, err := FromQt(b.Context(), tx, raw, nil)
		if err != nil || len(v.Servers.Subscriptions) != 4+n {
			b.Fatal("snapshot", err)
		}
		return v
	}
	v := read()
	b.ReportAllocs()
	for b.Loop() {
		if refresh {
			v = read()
		}
		if r, err := v.ProxyRequest(b.Context(), tx, raw); err != nil || r.ProfileID != 12 {
			b.Fatal(err)
		}
	}
}

// The handoff picker edits one Qt preference. Its validation never enables
// a Go listener that would silently omit the local Qt DNS service.
func TestQtChoicePort(t *testing.T) {
	tx, v := proxyFixture(t)
	run(t, tx, "INSERT INTO settings VALUES ('core_dns_in_port','5533'),('core_dns_in_lan','false')")
	port, err := v.QtChoicePort(t.Context(), tx, []byte(proxyChoice))
	if err != nil || port != 17321 {
		t.Fatalf("Qt selection: %d %v", port, err)
	}
	for _, system := range []bool{false, true} {
		req, err := v.ListenerRequest(t.Context(), tx, []byte(proxyChoice), system)
		if !errors.Is(err, ErrUnsupported) || req.Config != nil || req.Listener.Port != 0 {
			t.Fatal("Qt selection allowed a launch")
		}
	}
	for _, q := range []string{
		"UPDATE settings SET value='5534' WHERE key='core_dns_in_port'",
		"UPDATE settings SET value='05533' WHERE key='core_dns_in_port'",
		"UPDATE settings SET value=' 5533' WHERE key='core_dns_in_port'",
		"UPDATE settings SET value=CAST('5533' AS BLOB) WHERE key='core_dns_in_port'",
		"UPDATE settings SET value='true' WHERE key='core_dns_in_lan'",
		"DELETE FROM settings WHERE key='core_dns_in_lan'",
		"UPDATE settings SET value='5533' WHERE key='inbound_socks_port'",
		"INSERT INTO settings VALUES ('core_box_clash_api','5533')",
		"INSERT INTO settings VALUES ('kill_switch','true')",
		"UPDATE route_profiles SET custom_dns=1 WHERE id=1",
		"UPDATE profiles SET type='socks' WHERE id=12",
	} {
		run(t, tx, "SAVEPOINT bad")
		run(t, tx, q)
		if port, err := v.QtChoicePort(t.Context(), tx, []byte(proxyChoice)); err == nil || port != 0 {
			t.Fatalf("Qt selection accepted %s", q)
		}
		run(t, tx, "ROLLBACK TO bad; RELEASE bad")
	}
}
