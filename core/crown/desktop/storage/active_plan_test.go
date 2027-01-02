package storage

import (
	"errors"
	"testing"
)

func TestUpgradeRequiresActualPlan(t *testing.T) {
	const base = `{"type":"shadowsocks","tag":"One","server":"vpn.example.com","server_port":8338,"method":"aes-128-gcm","password":"synthetic"`
	for _, tc := range []struct{ name, extra, sql, want string }{
		{"supported", "", "", ""},
		{"legacy WARP true", "", "INSERT INTO settings VALUES('enable_warp','true')", "exit_through"},
		{"legacy WARP one", "", "INSERT INTO settings VALUES('enable_warp','1')", "exit_through"},
		{"legacy WARP off", "", "INSERT INTO settings VALUES('enable_warp','0')", ""},
		{"legacy WARP exact", "", "INSERT INTO settings VALUES('enable_warp','TRUE')", ""},
		{"server overrides WARP", "", "INSERT INTO settings VALUES('enable_warp','true'),('exit_through','server')", ""},
		{"empty exit overrides WARP", "", "INSERT INTO settings VALUES('exit_through',''),('enable_warp','1')", ""},
		{"WARP overrides off", "", "INSERT INTO settings VALUES('exit_through','warp'),('enable_warp','false')", "exit_through"},
		{"WARP exit", "", "INSERT INTO settings VALUES('exit_through','warp')", "exit_through"},
		{"LAN DNS", "", "INSERT INTO settings VALUES('core_dns_in_lan','true')", "lan_dns"},
		{"custom inbound", "", `INSERT INTO settings VALUES('custom_inbound','{"inbounds":[{"type":"direct"}]}')`, "custom_inbound"},
		{"default inbound", "", `INSERT INTO settings VALUES('custom_inbound','{"inbounds":[]}')`, ""},
		{"implicit route one", "", "DELETE FROM settings WHERE key='current_route_id';UPDATE route_profiles SET id=1,default_outbound_id=-2 WHERE id=5", "active_route_unsupported"},
		{"unknown option", `,"new_option":true`, "", "active_plan"},
		{"resolver", `,"domain_resolver":"provider"`, "", "active_plan"},
		{"plugin", `,"plugin":"other"`, "", "active_plan"},
		{"type changed", "", "UPDATE profiles SET type='socks' WHERE id=11", "active_plan"},
		{"malformed", "", "UPDATE profiles SET outbound_json='broken' WHERE id=11", "active_plan"},
		{"missing group", "", "UPDATE profiles SET gid=91 WHERE id=11", "active_group"},
		{"missing group route", "", "UPDATE groups SET route_id=91 WHERE id=1", "active_route"},
		{"missing route", "", "DELETE FROM route_profiles", "active_route"},
		{"hidden endpoint", "", "UPDATE route_profiles SET endpoint_profile_ids='[42]'", "active_route_unsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := makeProfile(t, tempDir(t), "upgrade")
			setLive(t, dir, "DELETE FROM route_rules")
			setLive(t, dir, "UPDATE profiles SET outbound_json='"+base+tc.extra+"}' WHERE id=11")
			if tc.sql != "" {
				setLive(t, dir, tc.sql)
			}
			before := treeHash(t, dir)
			rep, err := Preflight(dir, tempDir(t), DefaultSupport())
			if err != nil || rep.DB == nil {
				t.Fatalf("validation failed: %v", err)
			}
			if (tc.want != "") != rep.Blocked() || tc.want != "" && !hasCode(rep.DB.Findings, tc.want) {
				t.Fatalf("want %q got %+v", tc.want, rep.DB.Findings)
			}
			if after := treeHash(t, dir); after != before {
				t.Fatalf("preflight modified the source:\n%s\n%s", before, after)
			}
		})
	}
}

func TestNonRunnableOptionsAreConserved(t *testing.T) {
	dir := makeProfile(t, tempDir(t), "upgrade")
	setLive(t, dir, "UPDATE settings SET value='-1' WHERE key='remember_id'")
	setLive(t, dir, "DELETE FROM route_rules")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	snap, rep, err := s.Snapshot(tempDir(t), DefaultSupport())
	if err != nil || rep.Blocked() {
		t.Fatalf("inactive profile blocked transfer: %v %+v", err, rep)
	}
	db, err := openSQLite(snap.Path)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "UPDATE profiles SET name='changed' WHERE id=11")
	db.Close()
	before := treeHash(t, dir)
	if err := s.ReplaceDatabase(snap, snap.Path, nil, DefaultSupport()); !errors.Is(err, ErrNotConserved) {
		t.Fatalf("record with future options was not protected: %v", err)
	}
	if treeHash(t, dir) != before {
		t.Fatal("rejected update modified the source")
	}
}

func TestLegacyWarpBlocksWrites(t *testing.T) {
	const legacy = "INSERT INTO settings VALUES('enable_warp','1')"
	dir := makeProfile(t, tempDir(t), "upgrade")
	setLive(t, dir, legacy)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	before := treeHash(t, dir)
	if rp, rep, err := s.Begin(testSupport()); !errors.Is(err, ErrBlocked) || rp != nil || rep == nil || rep.DB == nil || !hasCode(rep.DB.Findings, "exit_through") {
		t.Fatalf("began handover with active WARP: %v", err)
	}
	if treeHash(t, dir) != before {
		t.Fatal("blocked handover changed the profile")
	}
}

func TestLegacyWarpBlocksReplacement(t *testing.T) {
	dir := makeProfile(t, tempDir(t), "upgrade")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	snap, rep, err := s.Snapshot(tempDir(t), testSupport())
	if err != nil || rep.Blocked() {
		t.Fatalf("invalid fixture: %v", err)
	}
	db, err := openSQLite(snap.Path)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, "INSERT INTO settings VALUES('enable_warp','true')")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	before := treeHash(t, dir)
	if err := s.ReplaceDatabase(snap, snap.Path, nil, testSupport()); !errors.Is(err, ErrBlocked) {
		t.Fatalf("replacement with active WARP: %v", err)
	}
	if treeHash(t, dir) != before {
		t.Fatal("blocked replacement changed the profile")
	}
}
