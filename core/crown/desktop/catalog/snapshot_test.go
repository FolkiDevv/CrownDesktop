package catalog

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/routing"
)

func qtFixture(t testing.TB) *sql.Tx {
	tx := fixture(t)
	populateQt(t, tx)
	return tx
}

func populateQt(t testing.TB, tx *sql.Tx) {
	run(t, tx, `INSERT INTO groups_order VALUES(0,0),(1,2),(2,1),(9,3);
 UPDATE groups SET profiles_json='[13,11,14,12]' WHERE id=1;
 UPDATE groups SET profiles_json='[21]' WHERE id=0;
 UPDATE groups SET profiles_json='[22]' WHERE id=2;
 UPDATE groups SET profiles_json='[90,91,92,93]' WHERE id=9;
 UPDATE profiles SET name='stale',type='shadowsocks',outbound_json=json_object(
 'type','shadowsocks','tag',CASE WHEN id=13 THEN '  UK  3' ELSE 'same' END,
 'server','10.2.0.'||id,'server_port',8388,'method','aes-128-gcm','password','hidden-key')
 WHERE id IN (11,12,13,14,21);`)
}

func TestQtRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "copy.db")
	tx, db := databaseFixture(t, path)
	populateQt(t, tx)
	run(t, tx, "INSERT INTO settings VALUES ('current_route_id','2')")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	contents := func() string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	before := contents()
	load := func() View {
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		run(t, tx, "PRAGMA query_only=ON")
		v, err := FromQt(t.Context(), tx, []byte(saved), nil)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := load()
	if v.Routes.GlobalRoute != 2 || v.Routes.Effective() != 3 || !v.Routes.GroupRoute.OwnDNS || v.Selection.Effective.Server != 12 || !reflect.DeepEqual(v, load()) || before != contents() {
		t.Fatal("restart changed routing, selection or database bytes")
	}
}

func TestFromQt(t *testing.T) {
	tx := qtFixture(t)
	run(t, tx, `PRAGMA query_only=ON`)
	raw := []byte(saved)
	v, err := FromQt(t.Context(), tx, raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v.State.Choice != "server:12" || v.Selection.Lost != "" || v.Selection.Effective.Server != 12 || v.Routes.GroupRoute.ID != 3 || !v.Routes.GroupRoute.OwnDNS {
		t.Fatal(v.Selection, v.Routes)
	}
	if len(v.Servers.Own) != 1 || v.Servers.Own[0].ID != 21 || len(v.Servers.Subscriptions) != 4 || len(v.Servers.Unavailable) != 0 {
		t.Fatal("unexpected catalog size")
	}
	for i, id := range []int64{13, 11, 14, 12} {
		s := v.Servers.Subscriptions[i]
		if s.ID != id || s.Country != []string{"GB", "DE", "NL", "NL"}[i] || s.Key == "" {
			t.Errorf("%d: wrong record, country or availability", i)
		}
	}
	if v.Servers.Subscriptions[0].Name != "UK 3" || strings.Contains(fmt.Sprint(v), "hidden-") {
		t.Error("wrong display name or leaked raw data")
	}
	again, err := FromQt(t.Context(), tx, raw, nil)
	if err != nil || !reflect.DeepEqual(v, again) {
		t.Fatal("snapshot changed")
	}
}

func TestFromQtInvalidRecords(t *testing.T) {
	for _, bad := range []string{
		`UPDATE profiles SET outbound_json=json_set(outbound_json,'$.domain_resolver','dns') WHERE id=12`,
		`UPDATE profiles SET outbound_json=json_set(outbound_json,'$.domain_resolver',null) WHERE id=12`,
		`UPDATE profiles SET outbound_json=replace(outbound_json,'{','{"tag":"other",') WHERE id=12`,
		`UPDATE profiles SET outbound_json='not JSON' WHERE id=12`,
	} {
		tx := qtFixture(t)
		run(t, tx, bad)
		v, err := FromQt(t.Context(), tx, []byte(saved), nil)
		if err != nil || v.Selection.Lost != routing.LossServerUnavailable || v.State.Choice != "server:12" || len(v.Servers.Unavailable) != 1 {
			t.Errorf("%s: %v %v", bad, v.Selection, err)
		}
	}
	for _, bad := range []string{
		`UPDATE groups SET profiles_json='[21,12,13,14]' WHERE id=1`,
		`UPDATE groups SET profiles_json='[11,12,13,14,99]' WHERE id=1`,
		`UPDATE groups SET profiles_json='[11,12,13,14,11]' WHERE id=1`,
		`UPDATE groups SET profiles_json='{"1":21}' WHERE id=0`,
		`UPDATE profiles SET type='trojan' WHERE id=12`,
	} {
		tx := qtFixture(t)
		run(t, tx, bad)
		if _, err := FromQt(t.Context(), tx, []byte(saved), nil); err != ErrSnapshot {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

func BenchmarkFromQt(b *testing.B) {
	for _, n := range []int{0, 1000} {
		b.Run(fmt.Sprintf("extra_%d", n), func(b *testing.B) { benchmarkQt(b, n) })
	}
}

func benchmarkQt(b *testing.B, n int) {
	tx := qtFixture(b)
	addQtProfiles(b, tx, n)
	run(b, tx, `PRAGMA query_only=ON`)
	raw := []byte(saved)
	b.ReportAllocs()
	for b.Loop() {
		if v, err := FromQt(b.Context(), tx, raw, nil); err != nil || v.Selection.Effective.Server != 12 || len(v.Servers.Subscriptions) != 4+n {
			b.Fatal("snapshot failure", err)
		}
	}
}

func addQtProfiles(b *testing.B, tx *sql.Tx, n int) {
	if n > 0 {
		run(b, tx, `WITH RECURSIVE seq(id) AS (
			SELECT 1000 UNION ALL SELECT id+1 FROM seq WHERE id<999+?)
			INSERT INTO profiles(id,gid,type,test_country,outbound_json)
			SELECT id,1,'shadowsocks','GB',json_object('type','shadowsocks','tag','DE '||id,
				'server','10.2.0.1','server_port',id,'method','aes-128-gcm','password','test')
			FROM seq`, n)
		run(b, tx, `UPDATE groups SET profiles_json=(SELECT json_group_array(id) FROM profiles WHERE gid=1) WHERE id=1`)
	}
}
