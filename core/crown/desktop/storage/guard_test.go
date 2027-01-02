package storage

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"ThroneCore/crown/launchplan"
)

// testSupport is DefaultSupport with the capabilities the Go core is still to gain (chains, routes): the fixtures
// use them, so the transfer itself can be checked before Go applies routes.
func testSupport() Support {
	s := DefaultSupport()
	s.Chains, s.Routes = true, true
	// The round-trip fixtures intentionally contain placeholders and
	// future fields. No network connection uses them in these tests.
	s.CheckOutbound = func(_, _ string) bool { return true }
	return s
}

// DefaultSupport claims exactly the types the launchplan registry builds, nothing it refuses or has not ported.
func TestDefaultSupportFollowsTheRegistry(t *testing.T) {
	s := DefaultSupport()
	for _, row := range launchplan.Types() {
		want := launchplan.CanLaunch(row.ID) == nil
		if s.runs(row.ID) != want {
			t.Errorf("%s: claimed %v, registry builds %v", row.ID, s.runs(row.ID), want)
		}
	}
	for _, typ := range []string{"wireguard", "anytls", "shadowtls", "ssh", "naive", "chain", "direct", "custom",
		"extracore", "autoselector", "xrayvless", "no-such-type"} {
		if s.runs(typ) {
			t.Errorf("%s is claimed, Go does not build it", typ)
		}
	}
	if !s.runs("hysteria2") || !s.runs("shadowsocks") {
		t.Error("an alias or a ported type is not claimed")
	}
	if s.Chains || s.Routes || s.TUN || s.KillSwitch {
		t.Errorf("capabilities Go lacks are claimed: %+v", s)
	}
}

func preflightCodes(t *testing.T, config string, support Support) []Finding {
	t.Helper()
	rep, err := Preflight(config, tempDir(t), support)
	if err != nil {
		t.Fatal(err)
	}
	if rep.DB == nil {
		t.Fatal("no database report")
	}
	return rep.DB.Findings
}

// Everything active that Go would run differently stops the transfer before any write.
func TestPreflightFailsClosedOnActiveBehaviour(t *testing.T) {
	cases := []struct {
		name, kase, code string
		sql              []string
		support          Support
	}{
		{"default support has no routes", "upgrade", "active_route_unsupported", nil, DefaultSupport()},
		{"unsupported type", "dependencies", "active_unsupported", []string{
			"UPDATE profiles SET type='wireguard' WHERE id=11"}, testSupport()},
		{"chain without chain support", "dependencies", "active_unsupported", []string{
			"UPDATE settings SET value='13' WHERE key='remember_id'"}, Support{ProfileTypes: DefaultSupport().ProfileTypes, Routes: true}},
		{"chain member unsupported", "dependencies", "active_unsupported", []string{
			"UPDATE settings SET value='13' WHERE key='remember_id'", "UPDATE profiles SET type='custom' WHERE id=12"}, testSupport()},
		{"direct selected", "dependencies", "active_direct", []string{
			"UPDATE profiles SET type='direct' WHERE id=11"}, testSupport()},
		{"group front proxy", "upgrade", "active_group_chain", []string{
			"UPDATE groups SET front_proxy_id=11 WHERE id=1"}, Support{ProfileTypes: DefaultSupport().ProfileTypes, Routes: true}},
		{"raw route", "upgrade", "active_route_raw", []string{"UPDATE route_profiles SET is_raw=1"}, testSupport()},
		{"self-updating route", "upgrade", "active_route_update", []string{
			"UPDATE route_profiles SET is_remote=1, auto_update=1"}, testSupport()},
		{"route to unsupported profile", "dependencies", "active_unsupported", []string{
			"UPDATE profiles SET type='extracore' WHERE id=12", "UPDATE route_rules SET outbound_id=12 WHERE rule_order=0"}, testSupport()},
		{"route endpoint missing", "upgrade", "active_missing", []string{
			"UPDATE route_profiles SET endpoint_profile_ids='[77]'"}, testSupport()},
		{"unknown route outbound", "upgrade", "active_route_outbound", []string{
			"UPDATE route_rules SET outbound_id=-9 WHERE rule_order=0"}, testSupport()},
		{"group route override", "subscriptions", "active_route_raw", []string{
			"UPDATE route_profiles SET is_raw=1 WHERE id=6"}, testSupport()},
		{"DNS JSON", "upgrade", "dns_object", []string{"INSERT INTO settings VALUES ('use_dns_object','true')"}, testSupport()},
		{"remote API", "upgrade", "remote_api", []string{"INSERT INTO settings VALUES ('remote_api_enable','true')"}, testSupport()},
		{"kill switch", "upgrade", "kill_switch", []string{"INSERT INTO settings VALUES ('kill_switch','true')"}, testSupport()},
		{"TUN", "upgrade", "tun", []string{"INSERT INTO settings VALUES ('tun_mode_enabled','true')"}, testSupport()},
		{"unreadable bool", "upgrade", "tun", []string{"INSERT INTO settings VALUES ('tun_mode_enabled','yes?')"}, testSupport()},
		{"Clash API", "upgrade", "clash_api", []string{"INSERT INTO settings VALUES ('core_box_clash_api','9090')"}, testSupport()},
		{"global JSON rules", "upgrade", "custom_route", []string{
			`INSERT INTO settings VALUES ('custom_route','{"rules":[{"outbound":"direct"}]}')`}, testSupport()},
		{"route auto update", "upgrade", "route_auto_update", []string{
			"INSERT INTO settings VALUES ('route_auto_update','60')", "UPDATE route_profiles SET is_remote=1"}, testSupport()},
		{"active route missing", "upgrade", "active_route", []string{
			"UPDATE settings SET value='42' WHERE key='current_route_id'"}, testSupport()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			config := makeProfile(t, tempDir(t), c.kase)
			for _, q := range c.sql {
				setLive(t, config, q)
			}
			if fs := preflightCodes(t, config, c.support); !hasCode(fs, c.code) {
				t.Fatalf("want %s: %+v", c.code, fs)
			}
		})
	}
	// The inactive defaults pass: disabled values and an empty global rule list block nothing.
	config := makeProfile(t, tempDir(t), "upgrade")
	for _, q := range []string{"INSERT INTO settings VALUES ('use_dns_object','false')",
		"INSERT INTO settings VALUES ('core_box_clash_api','-9090')", "INSERT INTO settings VALUES ('route_auto_update','-1440')",
		`INSERT INTO settings VALUES ('custom_route','{"rules": []}')`, "INSERT INTO settings VALUES ('kill_switch','false')"} {
		setLive(t, config, q)
	}
	rep, err := Preflight(config, tempDir(t), testSupport())
	if err != nil || rep.Blocked() {
		t.Fatalf("inactive settings blocked: %v %+v", err, rep.DB.Findings)
	}
}

// A change through Go keeps unsupported records, unknown tables and device settings as they were.
func TestReplaceConservesWhatGoDoesNotRun(t *testing.T) {
	cases := map[string]string{
		"unsupported profile": "UPDATE profiles SET name='renamed' WHERE id=14",
		"unsupported deleted": "DELETE FROM profiles WHERE id=14",
		"unknown table":       "DELETE FROM future_table",
		"device setting":      "UPDATE settings SET value='other' WHERE key='device_id'",
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			config := makeProfile(t, tempDir(t), "dependencies")
			setLive(t, config, "UPDATE profiles SET type='extracore' WHERE id=14")
			setLive(t, config, "CREATE TABLE future_table (x)")
			setLive(t, config, "INSERT INTO future_table VALUES (1)")
			s, err := Open(config)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			snap, _, err := s.Snapshot(tempDir(t), testSupport())
			if err != nil {
				t.Fatal(err)
			}
			db, _ := openSQLite(snap.Path)
			mustExec(t, db, q)
			db.Close()
			before := treeHash(t, config)
			if err := s.ReplaceDatabase(snap, snap.Path, nil, testSupport()); !errors.Is(err, ErrNotConserved) {
				t.Fatalf("want ErrNotConserved: %v", err)
			}
			if treeHash(t, config) != before {
				t.Fatal("a refused change wrote data")
			}
		})
	}
	// A change may not write the device's identity, its telemetry queue or a return point either.
	config := makeProfile(t, tempDir(t), "upgrade")
	s, _ := Open(config)
	defer s.Close()
	for _, rel := range []string{"hwid", "crown/telemetry/queue.json", "crown/return/x/manifest.json", "crown.db"} {
		snap, _, _ := s.Snapshot(tempDir(t), testSupport())
		if err := s.ReplaceDatabase(snap, snap.Path, map[string][]byte{rel: []byte("x")}, testSupport()); err == nil {
			t.Errorf("%s was written", rel)
		}
	}
	if err := s.ReplaceDatabase(&Snapshot{}, filepath.Join(config, "crown.db"), nil, testSupport()); err == nil {
		t.Error("a base not taken by Snapshot was accepted")
	}
}

func TestMergeCrownJSONKeepsUnknownFields(t *testing.T) {
	got, err := MergeCrownJSON([]byte(`{"a":1,"future":{"x":[1]}}`), []byte(`{"a":2,"b":true}`))
	if err != nil || !strings.Contains(string(got), `"future"`) || !strings.Contains(string(got), `"a": 2`) {
		t.Fatalf("%s %v", got, err)
	}
	if _, err := MergeCrownJSON([]byte(`{broken`), []byte(`{"a":1}`)); err == nil {
		t.Fatal("an unreadable crown.json would be overwritten")
	}
	if _, err := MergeCrownJSON(nil, []byte(`[1]`)); err == nil {
		t.Fatal("a non-object update was accepted")
	}
}

// The return plan looks at values as well as tables: new columns, newer schema, unknown types, device identity.
func TestPlanReturnSeesChangedValues(t *testing.T) {
	cases := map[string][]string{
		"column":       {"ALTER TABLE profiles ADD COLUMN go_only TEXT"},
		"schema":       {"PRAGMA user_version = 99"},
		"downgrade":    {"PRAGMA user_version = -1"},
		"lost column":  {"ALTER TABLE profiles DROP COLUMN name"},
		"lost table":   {"DROP TABLE groups_order"},
		"counter rows": {"INSERT INTO entity_ids SELECT * FROM entity_ids"},
		"unknown type": {"INSERT INTO profiles (id,type,name,gid,outbound_json) VALUES (50,'go-future','x',1,'{}')", "UPDATE entity_ids SET profile_last_id=50"},
		"ids behind":   {"INSERT INTO profiles (id,type,name,gid,outbound_json) VALUES (60,'socks','x',1,'{}')"},
	}
	for name, qs := range cases {
		t.Run(name, func(t *testing.T) {
			config := makeProfile(t, tempDir(t), "upgrade")
			s, err := Open(config)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			rp, _, err := s.Begin(testSupport())
			if err != nil {
				t.Fatal(err)
			}
			// Go's own change goes through the journal; the plan must see what Qt would not read.
			for _, q := range qs {
				setLive(t, config, q)
			}
			plan, err := s.PlanReturn(rp, tempDir(t))
			if err != nil {
				t.Fatal(err)
			}
			if plan.Compatible || len(plan.Choices) == 0 {
				t.Fatalf("plan %+v", plan)
			}
		})
	}
	// A damaged return point cannot vouch for the data.
	config := makeProfile(t, tempDir(t), "upgrade")
	s, _ := Open(config)
	defer s.Close()
	rp, _, err := s.Begin(testSupport())
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(rp.Dir, "files", "crown.db"), []byte("garbage"), 0o600)
	if plan, err := s.PlanReturn(rp, tempDir(t)); err != nil || plan.Compatible {
		t.Fatalf("damaged return point: %+v %v", plan, err)
	}
}

// Only Qt's icon names come out of an archive; anything else, a path included, is skipped.
func TestRestoreIconsFollowsQtAllowList(t *testing.T) {
	config := makeProfile(t, tempDir(t), "upgrade")
	s, _ := Open(config)
	defer s.Close()
	archive := qtArchive(2, map[string]any{"parts": map[string]bool{"icons": true}}, map[string][]byte{
		"icons/Tun.png": []byte("tun"), "icons/evil.exe": []byte("x"), "icons/../crown.json": []byte("x"),
		"icons/Off.png/../../hwid": []byte("x"),
	})
	if err := s.RestoreArchive(archive, Parts{Icons: true}, tempDir(t), testSupport()); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(config, "icons"))
	if len(entries) != 1 || entries[0].Name() != "Tun.png" {
		t.Fatalf("icons: %v", entries)
	}
	only := qtArchive(2, map[string]any{"parts": map[string]bool{"icons": true}}, map[string][]byte{"icons/evil.exe": []byte("x")})
	if err := s.RestoreArchive(only, Parts{Icons: true}, tempDir(t), testSupport()); err == nil {
		t.Fatal("an archive with no allowed icon was reported restored")
	}
}

// A restore that would make an unsupported record active is refused, the archive stays the user's to keep.
func TestRestoreRefusesUnsupportedActive(t *testing.T) {
	src := makeProfile(t, tempDir(t), "dependencies")
	setLive(t, src, "UPDATE settings SET value='13' WHERE key='remember_id'")
	setLive(t, src, "UPDATE profiles SET type='custom' WHERE id=12")
	s, _ := Open(src)
	export := filepath.Join(tempDir(t), "x.thrn")
	if err := s.Export(export, Parts{Profiles: true}, tempDir(t)); err != nil {
		t.Fatal(err)
	}
	s.Close()
	dst := makeProfile(t, tempDir(t), "upgrade")
	setLive(t, dst, "UPDATE settings SET value='13' WHERE key='remember_id'")
	d, _ := Open(dst)
	defer d.Close()
	archive, _ := os.ReadFile(export)
	before := treeHash(t, dst)
	if err := d.RestoreArchive(archive, Parts{Profiles: true}, tempDir(t), testSupport()); !errors.Is(err, ErrBlocked) {
		t.Fatalf("restore: %v", err)
	}
	if treeHash(t, dst) != before {
		t.Fatal("a refused restore wrote data")
	}
}

// A write never goes through a link out of the config directory, at commit or at recovery.
func TestCommitRefusesLinkEscape(t *testing.T) {
	config := tempDir(t)
	outside := tempDir(t)
	if err := os.Symlink(outside, filepath.Join(config, "icons")); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		// Without symlink rights a junction, which any user may create, is the reparse point to refuse.
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(config, "icons"), outside).CombinedOutput(); err != nil {
			t.Fatalf("junction: %v %s", err, out)
		}
	}
	l, err := Acquire(config, LockMode)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if err := CommitFiles(l, config, map[string][]byte{"icons/Tun.png": []byte("x")}); !errors.Is(err, ErrLinkEscape) {
		t.Fatalf("through a linked directory: %v", err)
	}
	os.WriteFile(filepath.Join(outside, "target"), []byte("keep"), 0o600)
	if err := os.Symlink(filepath.Join(outside, "target"), filepath.Join(config, "crown.json")); err != nil {
		t.Skipf("no file symlink rights: %v", err)
	}
	if err := CommitFiles(l, config, map[string][]byte{"crown.json": []byte("x")}); !errors.Is(err, ErrLinkEscape) {
		t.Fatalf("over a linked file: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(outside, "target")); string(got) != "keep" {
		t.Fatal("a file outside the config directory changed")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Fatalf("written outside: %v", entries)
	}
	// A committed journal whose target became a link is not rolled on through it.
	os.Remove(filepath.Join(config, "crown.json"))
	if err := writeSynced(filepath.Join(config, "a.json"+stagedSuffix), []byte("new")); err != nil {
		t.Fatal(err)
	}
	sum, _ := fileSHA256(filepath.Join(config, "a.json"+stagedSuffix))
	writeJournal(config, journalRecord{Version: 1, State: stateCommitted, Changes: []journalChange{{Target: "a.json", SHA256: sum}}})
	os.Symlink(filepath.Join(outside, "target"), filepath.Join(config, "a.json"))
	if _, err := Recover(l, config); !errors.Is(err, ErrLinkEscape) {
		t.Fatalf("recover through a link: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(outside, "target")); string(got) != "keep" {
		t.Fatal("recovery wrote outside the config directory")
	}
}

// Rolling back to the return point keeps the device itself and does not replay its telemetry queue.
func TestReturnPointKeepsDeviceAndSendsNothingTwice(t *testing.T) {
	config := makeProfile(t, tempDir(t), "upgrade")
	s, _ := Open(config)
	defer s.Close()
	rp, _, err := s.Begin(testSupport())
	if err != nil {
		t.Fatal(err)
	}
	queue := filepath.Join(config, "crown", "telemetry", "queue.json")
	os.WriteFile(queue, []byte(`[]`), 0o600) // the event was sent
	fake := filepath.Join(tempDir(t), "fake.thrn")
	os.WriteFile(fake, []byte("not an archive"), 0o600)
	if err := s.RestoreReturnPoint(rp, ReturnChoice{ExportPath: fake, Confirmed: true}); err == nil {
		t.Fatal("an unreadable export was accepted")
	}
	export := filepath.Join(tempDir(t), "e.thrn")
	if err := s.Export(export, AllParts, tempDir(t)); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreReturnPoint(rp, ReturnChoice{ExportPath: export, Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(queue); string(got) != `[]` {
		t.Fatalf("the sent telemetry came back: %s", got)
	}
	bad := &ReturnPoint{Dir: rp.Dir, Files: map[string]string{"../outside": "x"}}
	if err := s.RestoreReturnPoint(bad, ReturnChoice{ExportPath: export, Confirmed: true}); err == nil {
		t.Fatal("a return point path out of the directory was accepted")
	}
}

// prepareReturnDatabase only sees isolated copies, including in these tests.
func returnCopy(t *testing.T, edits string) string {
	t.Helper()
	dir := makeProfile(t, tempDir(t), "subscriptions")
	if edits != "" {
		setLive(t, dir, edits)
	}
	dst := filepath.Join(tempDir(t), "private #1.db")
	if _, err := SnapshotDatabase(filepath.Join(dir, "crown.db"), dst); err != nil {
		t.Fatal(err)
	}
	return dst
}

const returnOTPFixture = `
 CREATE TABLE otp_profiles(id INTEGER PRIMARY KEY,secret TEXT,algorithm INTEGER,type INTEGER,digits INTEGER,period INTEGER,counter INTEGER,updated_at INTEGER);
 INSERT INTO otp_profiles VALUES(0,'fixture',0,1,6,30,4,0),(9,'gone',0,0,6,30,0,0);
 UPDATE profiles SET type=CAST('openvpn-client' AS BLOB),outbound_json=CAST('{"type":"openvpn","otp_profile_id":0}' AS BLOB) WHERE id=12;
`

func TestPrepareReturnDatabase(t *testing.T) {
	saved := returnCopy(t, returnOTPFixture+`UPDATE entity_ids SET group_last_id=80;`)
	current := returnCopy(t, returnOTPFixture+`
 UPDATE settings SET value='current' WHERE key='device_id';
 DELETE FROM settings WHERE key='remember_enable';
 INSERT INTO settings VALUES('device_name',x'00FF10');
 UPDATE settings SET value='portable' WHERE key='future_setting';
 UPDATE otp_profiles SET counter=11,updated_at=100 WHERE id=0;
 DELETE FROM otp_profiles WHERE id=9;
 INSERT INTO otp_profiles VALUES(10,'new',1,0,6,30,0,0);
 UPDATE entity_ids SET profile_last_id=40,route_profile_last_id=0;
 UPDATE profiles SET name='portable' WHERE id=11;
 `)
	before, err := fileSHA256(current)
	if err != nil {
		t.Fatal(err)
	}
	if err := prepareReturnDatabase(saved, current); err != nil {
		t.Fatal(err)
	}
	if after, err := fileSHA256(current); err != nil || before != after {
		t.Fatal("current changed")
	}
	db, err := openSQLite(saved)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ok bool
	if err := db.QueryRow(`SELECT
  (SELECT value FROM settings WHERE key='device_id')='current'
  AND NOT EXISTS(SELECT 1 FROM settings WHERE key='remember_enable')
  AND (SELECT typeof(value)='blob' AND hex(value)='00FF10' FROM settings WHERE key='device_name')
  AND (SELECT value FROM settings WHERE key='future_setting')='keep me'
  AND (SELECT name FROM profiles WHERE id=11)='North'
  AND (SELECT counter=11 AND updated_at=100 FROM otp_profiles WHERE id=0)
  AND NOT EXISTS(SELECT 1 FROM otp_profiles WHERE id=9)
  AND (SELECT secret FROM otp_profiles WHERE id=10)='new'
  AND (SELECT profile_last_id=40 AND group_last_id=80 AND route_profile_last_id=6 AND otp_profile_last_id=10 FROM entity_ids)
 `).Scan(&ok); err != nil || !ok {
		t.Fatal("inconsistent return", err)
	}
}

func TestPrepareReturnRemember(t *testing.T) {
	for _, tc := range []struct{ name, edit, expected string }{
		{"same", "", "11"},
		{"other", "UPDATE settings SET value='12' WHERE key='remember_id'", "-1"},
		{"gone", "DELETE FROM settings WHERE key='remember_id'", "-1"},
		{"endpoint", "UPDATE profiles SET outbound_json='{}' WHERE id=11", "-1"},
		{"replaced", "UPDATE profiles SET created_at=9 WHERE id=11", "-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := returnCopy(t, "")
			current := returnCopy(t, "UPDATE settings SET value='true' WHERE key='remember_enable';"+tc.edit)
			if err := prepareReturnDatabase(saved, current); err != nil {
				t.Fatal(err)
			}
			db, err := openSQLite(saved)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var ok bool
			if err := db.QueryRow(`SELECT (SELECT value FROM settings WHERE key='remember_enable')='true' AND
  (SELECT value FROM settings WHERE key='remember_id')=?`, tc.expected).Scan(&ok); err != nil || !ok {
				t.Fatal("unsafe automatic selection", err)
			}
		})
	}
}

func TestPrepareReturnConflicts(t *testing.T) {
	for _, tc := range []struct{ name, saved, current string }{
		{"removed entry", "", "DELETE FROM otp_profiles WHERE id=0"},
		{"replaced entry", "", "UPDATE otp_profiles SET secret='private' WHERE id=0"},
		{"changed algorithm", "", "UPDATE otp_profiles SET algorithm=1 WHERE id=0"},
		{"counter rollback", "", "UPDATE otp_profiles SET counter=3 WHERE id=0"},
		{"missing row", "", "DELETE FROM profiles WHERE id=12"},
		{"rebound", "", "UPDATE profiles SET outbound_json='{}' WHERE id=12"},
		{"duplicate ID field", `UPDATE profiles SET outbound_json='{"otp_profile_id":0,"otp_profile_id":-1}' WHERE id=12`, ""},
		{"null ID", `UPDATE profiles SET outbound_json='{"otp_profile_id":null}' WHERE id=12`, ""},
		{"missing table", "", "DROP TABLE otp_profiles"},
		{"unknown OTP field", "", "ALTER TABLE otp_profiles ADD COLUMN external TEXT"},
		{"unknown setting field", "", "ALTER TABLE settings ADD COLUMN scope INTEGER"},
		{"device key bytes", "", "UPDATE settings SET key=CAST(key AS BLOB) WHERE key='device_id'"},
		{"ambiguous counters", "", "INSERT INTO entity_ids DEFAULT VALUES"},
		{"out of range", "", "UPDATE entity_ids SET group_last_id=2147483648"},
		{"fractional", "", "UPDATE entity_ids SET profile_last_id=5.5"},
		{"trigger", "CREATE TRIGGER hostile AFTER UPDATE ON entity_ids BEGIN DELETE FROM profiles; END", ""},
		{"view", "ALTER TABLE settings RENAME TO originals; CREATE VIEW settings AS SELECT * FROM originals", ""},
		{"late conflict", "", "UPDATE settings SET value='invalid' WHERE key='remember_enable'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saved := returnCopy(t, returnOTPFixture+tc.saved)
			current := returnCopy(t, returnOTPFixture+"UPDATE entity_ids SET group_last_id=72;"+tc.current)
			a, err := fileSHA256(saved)
			if err != nil {
				t.Fatal(err)
			}
			b, err := fileSHA256(current)
			if err != nil {
				t.Fatal(err)
			}
			if err := prepareReturnDatabase(saved, current); !errors.Is(err, ErrConflict) {
				t.Fatal("ambiguous return accepted")
			}
			if h, err := fileSHA256(saved); err != nil || a != h {
				t.Fatal("saved changed on refusal")
			}
			if h, err := fileSHA256(current); err != nil || b != h {
				t.Fatal("current changed on refusal")
			}
		})
	}
}

func TestPrepareReturnQtOTP(t *testing.T) {
	const schema = `
 CREATE TABLE otp_profiles(id INTEGER PRIMARY KEY,name TEXT,issuer TEXT,secret TEXT,algorithm INTEGER,type INTEGER,digits INTEGER,period INTEGER,
 counter INTEGER,sort_order INTEGER,created_at INTEGER,updated_at INTEGER);
 INSERT INTO otp_profiles VALUES(2,'name','issuer','fixture',0,1,6,30,3,1,8,8);
 UPDATE profiles SET type='openconnect',outbound_json='{"type":"openconnect","otp_profile_id":2}' WHERE id=11;
 CREATE TABLE ip_lists(id INTEGER PRIMARY KEY);
 CREATE TABLE ip_scans(id INTEGER PRIMARY KEY);`
	saved := returnCopy(t, schema+"INSERT INTO ip_lists VALUES(17);")
	current := returnCopy(t, schema+"UPDATE otp_profiles SET counter=21,name='new',updated_at=12;INSERT INTO ip_scans VALUES(34);")
	if err := prepareReturnDatabase(saved, saved); !errors.Is(err, ErrConflict) {
		t.Fatal("same file accepted")
	}
	if err := prepareReturnDatabase(saved, current); err != nil {
		t.Fatal(err)
	}
	db, err := openSQLite(saved)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ok bool
	if err := db.QueryRow(`SELECT
  (SELECT counter=21 AND name='new' AND updated_at=12 FROM otp_profiles WHERE id=2)
  AND (SELECT ip_scan_last_id=34 AND ip_list_last_id=17 FROM entity_ids)`).Scan(&ok); err != nil || !ok {
		t.Fatal("lost Qt fields", err)
	}
}

// Matching the selected row is insufficient: a return may change what that
// row connects through. Only the unrelated table forces an explicit choice.
func TestReturnChecksRememberedPath(t *testing.T) {
	const changeHop = `UPDATE profiles SET outbound_json='{"type":"socks","server":"192.0.2.90","server_port":1080}' WHERE id=12`
	const changeDNS = `UPDATE settings SET value='192.0.2.91' WHERE key='direct_dns'`
	const globalRoute = `UPDATE groups SET route_id=-1 WHERE id=1;`
	const nested = `
		UPDATE profiles SET type='chain', outbound_json='{"type":"chain","list":[13,14]}' WHERE id=11;
		INSERT INTO profiles(id,type,name,gid,outbound_json) VALUES
			(13,'chain','Inner',1,'{"type":"chain","list":[12,15]}'),
			(14,'socks','Outer exit',1,'{"type":"socks","server":"192.0.2.14","server_port":1080}'),
			(15,'socks','Inner exit',1,'{"type":"socks","server":"192.0.2.15","server_port":1080}');
		UPDATE groups SET profiles_json='[11,13,14,15]' WHERE id=1;
		UPDATE entity_ids SET profile_last_id=15;`

	for _, tc := range []struct {
		name, setup, edit string
		disable, mode     bool
		want              string
	}{
		{name: "unchanged", want: "11"},
		{name: "disabled", edit: changeDNS, disable: true, want: "11"},
		{name: "nested chain", setup: nested, edit: changeHop, want: "-1"},
		{name: "front hop", setup: "UPDATE groups SET front_proxy_id=12 WHERE id=1", edit: changeHop, want: "-1"},
		{name: "landing hop", setup: "UPDATE groups SET landing_proxy_id=12 WHERE id=1", edit: changeHop, want: "-1"},
		{name: "new front", edit: "UPDATE groups SET front_proxy_id=12 WHERE id=1", want: "-1"},
		{name: "group route", edit: "UPDATE groups SET route_id=5 WHERE id=1", want: "-1"},
		{name: "global route", setup: globalRoute, edit: "UPDATE settings SET value='6' WHERE key='current_route_id'", want: "-1"},
		{name: "route rule", setup: globalRoute, edit: `UPDATE route_rules SET ip_cidr_json='["192.0.2.99/32"]' WHERE route_profile_id=5 AND rule_order=0`, want: "-1"},
		{name: "rule outbound", setup: globalRoute + "UPDATE route_rules SET outbound_id=12 WHERE route_profile_id=5 AND rule_order=0", edit: changeHop, want: "-1"},
		{name: "default outbound", setup: "UPDATE route_profiles SET default_outbound_id=12 WHERE id=6", edit: changeHop, want: "-1"},
		{name: "endpoint", setup: "UPDATE route_profiles SET endpoint_profile_ids='[12]' WHERE id=6", edit: `UPDATE profiles SET endpoint_json='{"server":"192.0.2.55"}' WHERE id=12`, want: "-1"},
		{name: "inner endpoint", setup: "UPDATE route_profiles SET inner_hop_endpoint_ids='[12]' WHERE id=6", edit: changeHop, want: "-1"},
		{name: "direct DNS", edit: changeDNS, want: "-1"},
		{name: "remote DNS", edit: "UPDATE settings SET value='192.0.2.92' WHERE key='remote_dns'", want: "-1"},
		{name: "traffic mode", mode: true, want: "-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := makeProfile(t, tempDir(t), "subscriptions")
			setLive(t, config, "UPDATE settings SET value='true' WHERE key='remember_enable';"+tc.setup)
			s, err := Open(config)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			rp, report, err := s.Begin(testSupport())
			if err != nil || report.DB == nil || report.DB.ActiveProfile != 11 {
				t.Fatalf("invalid starting profile: %v %+v", err, report)
			}
			setLive(t, config, "CREATE TABLE crown_go_only (x)")
			if tc.edit != "" {
				db, err := openSQLite(filepath.Join(config, "crown.db"))
				if err != nil {
					t.Fatal(err)
				}
				result, err := db.Exec(tc.edit)
				closeErr := db.Close()
				if err != nil || closeErr != nil {
					t.Fatalf("fixture edit: %v %v", err, closeErr)
				}
				if n, err := result.RowsAffected(); err != nil || n != 1 {
					t.Fatalf("edited %d rows: %v", n, err)
				}
			}
			if tc.disable {
				setLive(t, config, "UPDATE settings SET value='false' WHERE key='remember_enable'")
			}
			if tc.mode {
				current, err := readCrownSettings(config)
				if err != nil {
					t.Fatal(err)
				}
				next, err := MergeCrownJSON(current, []byte(`{"traffic_mode":"smart"}`))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(config, crownSettings), next, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			plan, err := s.PlanReturn(rp, tempDir(t))
			if err != nil || plan.Compatible || !strings.Contains(strings.Join(plan.Incompatible, ","), "crown_go_only") {
				t.Fatalf("not an explicit incompatible return: %+v %v", plan, err)
			}
			path := filepath.Join(tempDir(t), "current.thrn")
			if err := s.Export(path, AllParts, tempDir(t)); err != nil {
				t.Fatal(err)
			}
			if err := s.RestoreReturnPoint(rp, ReturnChoice{ExportPath: path, Confirmed: true}); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(config)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if qtRead(t, config, "SELECT count(*) FROM sqlite_master WHERE name='crown_go_only'") != "0" {
				t.Fatal("portable data was not restored")
			}
			current, err := readCrownSettings(config)
			if err != nil {
				t.Fatal(err)
			}
			fields, err := decodeCrownSettings(current)
			if err != nil || string(fields["traffic_mode"]) != `"custom"` {
				t.Fatalf("saved traffic mode not restored: %v", err)
			}
			enabled := "true"
			if tc.disable {
				enabled = "false"
			}
			if got := qtRead(t, config, "SELECT value FROM settings WHERE key='remember_enable'"); got != enabled {
				t.Fatalf("device preference = %q, want %q", got, enabled)
			}
			if got := qtRead(t, config, "SELECT value FROM settings WHERE key='remember_id'"); got != tc.want {
				t.Errorf("remember_id = %q after return, want %q", got, tc.want)
			}
		})
	}
}
