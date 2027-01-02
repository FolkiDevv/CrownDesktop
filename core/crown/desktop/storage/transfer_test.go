package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Qt → Go → change → return → Qt on every synthetic profile: old and new data are both there for Qt, device
// identity and unknown data survive, and Qt's lock is free again.
func TestQtGoQtRoundTrip(t *testing.T) {
	for _, kase := range []string{"upgrade", "subscriptions", "dependencies", "repair"} {
		t.Run(kase, func(t *testing.T) {
			config := makeProfile(t, tempDir(t), kase)
			const membersSQL = "SELECT profiles_json FROM groups WHERE id=1"
			const northSQL = "SELECT outbound_json FROM profiles WHERE id=11 AND type='shadowsocks' AND gid=1"
			north := qtRead(t, config, northSQL)
			var members []int
			if err := json.Unmarshal([]byte(qtRead(t, config, membersSQL)), &members); err != nil {
				t.Fatal(err)
			}
			wantMembers, err := json.Marshal(append(members, 30, 40))
			if err != nil {
				t.Fatal(err)
			}
			hwid, _ := os.ReadFile(filepath.Join(config, "hwid"))
			telemetry, _ := os.ReadFile(filepath.Join(config, "crown", "telemetry", "queue.json"))

			s, err := Open(config)
			if err != nil {
				t.Fatal(err)
			}
			if o, _ := ReadOwner(config); o.Mode != LockMode {
				t.Fatalf("owner %+v", o)
			}
			rp, rep, err := s.Begin(testSupport())
			if err != nil {
				t.Fatalf("Begin: %v %+v", err, rep)
			}
			if _, ok := rp.Files["hwid"]; !ok {
				t.Fatal("the return point lacks the device identity")
			}
			work := tempDir(t)
			snap, _, err := s.Snapshot(work, testSupport())
			if err != nil {
				t.Fatal(err)
			}
			db, err := openSQLite(snap.Path)
			if err != nil {
				t.Fatal(err)
			}
			mustExec(t, db, "INSERT INTO profiles (id,type,name,gid,outbound_json) VALUES (30,'vless','Из Go',1,'{\"type\":\"vless\"}')")
			const socks = `{"type":"socks","server":"192.0.2.40","server_port":1080}`
			mustExec(t, db, "INSERT INTO profiles (id,type,name,gid,outbound_json) VALUES (40,'socks','New portable',1,?)", socks)
			mustExec(t, db, "UPDATE groups SET profiles_json = json_insert(profiles_json, '$[#]', 30, '$[#]', 40) WHERE id=1")
			mustExec(t, db, "UPDATE entity_ids SET profile_last_id = MAX(profile_last_id, 40)")
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			ui := []byte(`{"traffic_mode":"smart","future_ui":{"version":42}}`)
			if err := s.ReplaceDatabase(snap, snap.Path, map[string][]byte{"crown.json": ui}, testSupport()); err != nil {
				t.Fatal(err)
			}
			plan, err := s.PlanReturn(rp, tempDir(t))
			if err != nil || !plan.Compatible {
				t.Fatalf("plan %+v %v", plan, err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}

			// Qt side: takes its lock, reads new and old rows and its device settings.
			l, err := Acquire(config, "gui")
			if err != nil {
				t.Fatalf("Qt could not take its lock back: %v", err)
			}
			defer l.Release()
			if got := qtRead(t, config, northSQL); got != north {
				t.Fatal("profile 11 lost connection settings")
			}
			if got := qtRead(t, config, "SELECT outbound_json FROM profiles WHERE id=40 AND type='socks' AND name='New portable' AND gid=1"); got != socks {
				t.Fatalf("profile 40 connection settings: %s", got)
			}
			if got := qtRead(t, config, membersSQL); got != string(wantMembers) {
				t.Fatalf("group 1 members: got %s, want %s", got, wantMembers)
			}
			if kase == "subscriptions" && qtRead(t, config, "SELECT profiles_json FROM groups WHERE id=2") != "[12]" {
				t.Fatal("group 2 membership changed")
			}
			if got := qtRead(t, config, "SELECT profile_last_id FROM entity_ids"); got != "40" {
				t.Fatalf("profile_last_id: got %s, want 40", got)
			}
			if qtRead(t, config, "SELECT name FROM profiles WHERE id=30") != "Из Go" ||
				qtRead(t, config, "SELECT name FROM profiles WHERE id=11") != "North" ||
				qtRead(t, config, "SELECT value FROM settings WHERE key='future_setting'") != "keep me" ||
				qtRead(t, config, "SELECT value FROM settings WHERE key='device_id'") != "dev-fixture" {
				t.Fatal("Qt does not read the data back")
			}
			var merged map[string]any
			got, _ := os.ReadFile(filepath.Join(config, "crown.json"))
			if json.Unmarshal(got, &merged) != nil || merged["traffic_mode"] != "smart" || merged["connection_method"] != "proxy_only" || merged["future_ui"] == nil {
				t.Fatalf("crown.json lost fields or the change: %s", got)
			}
			got, _ = os.ReadFile(filepath.Join(config, "hwid"))
			q, _ := os.ReadFile(filepath.Join(config, "crown", "telemetry", "queue.json"))
			if !bytes.Equal(got, hwid) || !bytes.Equal(q, telemetry) {
				t.Fatal("device identity or the telemetry queue changed")
			}
			if _, err := os.Stat(filepath.Join(config, "future-file.bin")); err != nil {
				t.Fatal("unknown data was lost")
			}
			if _, err := os.Stat(journalPath(config)); err == nil {
				t.Fatal("the journal was left behind")
			}
		})
	}
}

// A change Qt cannot read is offered as an explicit choice; the older return point is never put back by itself.
func TestIncompatibleReturnNeedsExplicitChoice(t *testing.T) {
	config := makeProfile(t, tempDir(t), "subscriptions")
	s, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rp, _, err := s.Begin(testSupport())
	if err != nil {
		t.Fatal(err)
	}
	work := tempDir(t)
	stale := filepath.Join(tempDir(t), "stale.thrn")
	if err := s.Export(stale, AllParts, tempDir(t)); err != nil {
		t.Fatal(err)
	}
	snap, _, _ := s.Snapshot(work, testSupport())
	db, _ := openSQLite(snap.Path)
	mustExec(t, db, "CREATE TABLE crown_go_only (x)")
	mustExec(t, db, "INSERT INTO profiles (id,type,name,gid,outbound_json) VALUES (40,'socks','Новый',1,'{}')")
	db.Close()
	if err := s.ReplaceDatabase(snap, snap.Path, nil, testSupport()); err != nil {
		t.Fatal(err)
	}
	plan, err := s.PlanReturn(rp, tempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Compatible || len(plan.Choices) == 0 || !strings.Contains(strings.Join(plan.Incompatible, ","), "crown_go_only") {
		t.Fatalf("plan %+v", plan)
	}
	if err := s.RestoreReturnPoint(rp, ReturnChoice{Confirmed: true}); err == nil {
		t.Fatal("the return point was restored without an export")
	}
	partial := filepath.Join(tempDir(t), "partial.thrn")
	if err := s.Export(partial, Parts{Settings: true}, tempDir(t)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{partial, stale} {
		if err := s.RestoreReturnPoint(rp, ReturnChoice{ExportPath: path, Confirmed: true}); !errors.Is(err, ErrConflict) {
			t.Fatalf("restore using a partial or stale export: %v", err)
		}
	}
	if qtRead(t, config, "SELECT name FROM profiles WHERE id=40") != "Новый" {
		t.Fatal("new data was lost")
	}
	export := filepath.Join(tempDir(t), "export.thrn")
	if err := s.Export(export, AllParts, tempDir(t)); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreReturnPoint(rp, ReturnChoice{ExportPath: export, Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	if qtRead(t, config, "SELECT COUNT(*) FROM profiles WHERE id=40") != "0" {
		t.Fatal("the return point was not restored")
	}
	// The export keeps the new data for the user and carries no device settings.
	data, _ := os.ReadFile(export)
	a, err := ReadArchive(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	bak := filepath.Join(tempDir(t), "bak.db")
	os.WriteFile(bak, a.Files["database"], 0o600)
	rep, _ := ValidateDatabase(bak, Support{})
	if rep.Counts["profiles"] != 3 || rep.Settings["device_id"] != "" || rep.Settings["inbound_socks_port"] != "" ||
		rep.Settings["future_setting"] != "keep me" {
		t.Fatalf("export: %+v %+v", rep.Counts, rep.Settings)
	}
}

// Partial restore of a THRN v2 export: only the chosen part changes, local connection settings stay.
func TestPartialRestoreKeepsDeviceSettings(t *testing.T) {
	src := makeProfile(t, tempDir(t), "subscriptions")
	s, _ := Open(src)
	export := filepath.Join(tempDir(t), "v2.thrn")
	if err := s.Export(export, Parts{Profiles: true, Routes: true, Settings: true}, tempDir(t)); err != nil {
		t.Fatal(err)
	}
	s.Close()

	dst := makeProfile(t, tempDir(t), "upgrade")
	setLive(t, dst, "UPDATE settings SET value='23456' WHERE key='inbound_socks_port'")
	setLive(t, dst, "UPDATE settings SET value='9.9.9.9' WHERE key='direct_dns'")
	d, err := Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	archive, _ := os.ReadFile(export)
	if err := d.RestoreArchive(archive, Parts{Profiles: true}, tempDir(t), testSupport()); err != nil {
		t.Fatal(err)
	}
	if qtRead(t, dst, "SELECT COUNT(*) FROM profiles") != "2" || qtRead(t, dst, "SELECT COUNT(*) FROM groups") != "2" {
		t.Fatal("profiles were not restored")
	}
	if qtRead(t, dst, "SELECT value FROM settings WHERE key='inbound_socks_port'") != "23456" ||
		qtRead(t, dst, "SELECT value FROM settings WHERE key='direct_dns'") != "9.9.9.9" {
		t.Fatal("a part not chosen, or a device setting, changed")
	}
	if qtRead(t, dst, "SELECT route_id FROM groups WHERE id=1") != "-1" {
		t.Fatal("a group kept a route override into routes that were not restored")
	}
	if err := d.RestoreArchive(archive, Parts{Settings: true}, tempDir(t), testSupport()); err != nil {
		t.Fatal(err)
	}
	if qtRead(t, dst, "SELECT value FROM settings WHERE key='inbound_socks_port'") != "23456" ||
		qtRead(t, dst, "SELECT value FROM settings WHERE key='device_id'") != "dev-fixture" ||
		qtRead(t, dst, "SELECT value FROM settings WHERE key='direct_dns'") != "192.0.2.53" {
		t.Fatal("settings restore lost device settings or did not apply")
	}
	broken := archive[:len(archive)-17]
	if err := d.RestoreArchive(broken, Parts{Profiles: true}, tempDir(t), testSupport()); err == nil {
		t.Fatal("a broken archive was restored")
	}
}

// An interruption at every step of a multi-file change leaves either all old or all new files after recovery.
func TestJournalSurvivesInterruptionAtEveryStep(t *testing.T) {
	steps := []string{"stage:a.json", "stage:b/c.json", "prepared", "committed", "swap:a.json", "swap:b/c.json", "swapped"}
	for _, step := range steps {
		t.Run(step, func(t *testing.T) {
			config := tempDir(t)
			os.WriteFile(filepath.Join(config, "a.json"), []byte("old-a"), 0o600)
			l, err := Acquire(config, LockMode)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Release()
			crash := errors.New("crash")
			failpoint = func(s string) error {
				if s == step {
					return crash
				}
				return nil
			}
			err = CommitFiles(l, config, map[string][]byte{"a.json": []byte("new-a"), "b/c.json": []byte("new-c")})
			failpoint = func(string) error { return nil }
			if !errors.Is(err, crash) {
				t.Fatalf("commit: %v", err)
			}
			if _, err := Recover(l, config); err != nil {
				t.Fatal(err)
			}
			a, _ := os.ReadFile(filepath.Join(config, "a.json"))
			c, cerr := os.ReadFile(filepath.Join(config, "b", "c.json"))
			committed := step == "committed" || strings.HasPrefix(step, "swap")
			switch {
			case committed && (string(a) != "new-a" || string(c) != "new-c"):
				t.Fatalf("after the commit point: a=%q c=%q", a, c)
			case !committed && (string(a) != "old-a" || cerr == nil):
				t.Fatalf("before the commit point: a=%q c=%q", a, c)
			}
			left, _ := filepath.Glob(filepath.Join(config, "*.crown-*"))
			if len(left) > 0 {
				t.Fatalf("left behind: %v", left)
			}
			if _, err := Recover(l, config); err != nil {
				t.Fatal("recovery is not repeatable")
			}
		})
	}
}

func TestCommitRefusesWithoutLockFullDiskAndDeniedWrite(t *testing.T) {
	config := tempDir(t)
	if err := CommitFiles(nil, config, map[string][]byte{"a": {1}}); err == nil {
		t.Fatal("wrote without the lock")
	}
	l, _ := Acquire(config, LockMode)
	defer l.Release()
	for _, bad := range []string{"../x", "/etc/x", "C:/x", ".lock", "a/../../x"} {
		if err := CommitFiles(l, config, map[string][]byte{bad: {1}}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	old := freeSpace
	freeSpace = func(string) (uint64, error) { return 10, nil }
	err := CommitFiles(l, config, map[string][]byte{"a": make([]byte, 100)})
	freeSpace = old
	if !errors.Is(err, ErrNoSpace) {
		t.Fatalf("full disk: %v", err)
	}
	denied := fmt.Errorf("write: %w", syscall.EACCES)
	failpoint = func(s string) error {
		if s == "stage:b" {
			return denied
		}
		return nil
	}
	err = CommitFiles(l, config, map[string][]byte{"a": {1}, "b": {2}})
	failpoint = func(string) error { return nil }
	if !errors.Is(err, syscall.EACCES) {
		t.Fatalf("denied write: %v", err)
	}
	if entries, _ := os.ReadDir(config); len(entries) != 1 {
		t.Fatalf("a refused change left files: %v", entries)
	}
}

// A change made on an older copy is refused when the live database moved on.
func TestReplaceRefusesStaleBase(t *testing.T) {
	config := makeProfile(t, tempDir(t), "subscriptions")
	s, _ := Open(config)
	defer s.Close()
	snap, _, _ := s.Snapshot(tempDir(t), testSupport())
	setLive(t, config, "UPDATE profiles SET name='changed' WHERE id=11")
	if err := s.ReplaceDatabase(snap, snap.Path, nil, testSupport()); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale base: %v", err)
	}
}

// An older portable backup must not rewind the device that owns it now.
// The OTP fixture is only inspected. No code is generated.
func TestExplicitReturnKeepsCurrentDevice(t *testing.T) {
	for _, stop := range []string{"complete", "prepared", "committed", "swap:crown.db"} {
		t.Run(stop, func(t *testing.T) {
			testExplicitReturn(t, stop)
		})
	}
}

func testExplicitReturn(t *testing.T, stop string) {
	config := makeProfile(t, tempDir(t), "subscriptions")
	write := func(name, contents string) {
		t.Helper()
		path := filepath.Join(config, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stats := func(n int) {
		t.Helper()
		db, err := openSQLite(filepath.Join(config, "throne_stats.db"))
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, db, "CREATE TABLE IF NOT EXISTS samples(n INTEGER)")
		mustExec(t, db, "INSERT INTO samples VALUES (?)", n)
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	stats(1)
	write("icons/Off.png", "old icon")
	write("icons/extra.png", "old extra")
	write("runner.ini", "score=1")
	write("tailscale/state", "old state")
	write("repair-journal.json", `{"version":1,"changes":[]}`)
	setLive(t, config, `
		CREATE TABLE otp_profiles(id INTEGER PRIMARY KEY,secret TEXT,algorithm INTEGER,type INTEGER,digits INTEGER,period INTEGER,counter INTEGER,updated_at INTEGER);
		INSERT INTO otp_profiles VALUES(1,'GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ',0,1,6,30,4,0);
		UPDATE profiles SET type='openvpn', outbound_json='{"type":"openvpn","username":"u","password":"fixture{otp}","otp_profile_id":1}' WHERE id=12;
		UPDATE entity_ids SET otp_profile_last_id=1;`)
	first, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	rp, rep, err := first.Begin(testSupport())
	if closeErr := first.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil || rep.DB == nil || hasCode(rep.DB.Findings, "profile_otp") {
		t.Fatalf("invalid starting fixture: %v", err)
	}
	backup := treeHash(t, rp.Dir)

	// A different owner changes portable data, local settings and a valid
	// counter between sessions. There are no live SQLite connections at handoff.
	owner, err := Acquire(config, "gui")
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Release()
	if other, err := Open(config); !errors.Is(err, ErrBusy) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("second owner: %v", err)
	}
	setLive(t, config, `
		CREATE TABLE crown_go_only (x);
		UPDATE profiles SET name='Changed' WHERE id=11;
		INSERT INTO profiles(id,type,name,gid,outbound_json) VALUES(40,'socks','New portable',1,'{"type":"socks","server":"192.0.2.40","server_port":1080}');
		UPDATE groups SET profiles_json='[11,40]' WHERE id=1;
		UPDATE entity_ids SET profile_last_id=40;
		UPDATE settings SET value='current-device' WHERE key='device_id';
		UPDATE settings SET value='23080' WHERE key='inbound_socks_port';
		INSERT INTO settings VALUES('device_name',CAST('local' AS BLOB));
		DELETE FROM settings WHERE key='remember_enable';
		UPDATE settings SET value='192.0.2.77' WHERE key='direct_dns';
		UPDATE otp_profiles SET counter=11,updated_at=100 WHERE id=1;`)
	write("crown.json", `{"connection_method":"tun","traffic_mode":"smart","new_ui":true}`)
	write("icons/Off.png", "current icon")
	write("icons/extra.png", "current extra")
	write("hwid", "11111111111111111111111111111111")
	write("runner.ini", "score=99")
	write("tailscale/state", "current state")
	write("repair-journal.json", `{"version":1,"changes":[{}]}`)
	write("crown/telemetry/queue.json", `[{"event":"current"}]`)
	write("crown/auto-memory.json", `{"generation":9}`)
	write("future-file.bin", "current opaque")
	write("new-file.bin", "not in return point")
	stats(2)
	local := map[string]Class{
		"hwid": ClassDevice, "crown/telemetry/queue.json": ClassDevice,
		"runner.ini": ClassDevice, "tailscale/state": ClassDevice,
		"repair-journal.json": ClassDevice, "throne_stats.db": ClassDevice,
		"future-file.bin": ClassUnknown, "new-file.bin": ClassUnknown,
		"crown/auto-memory.json": ClassCache, "icons/extra.png": ClassPortable,
	}
	digests := make(map[string]string)
	for name := range local {
		digests[name], err = fileSHA256(filepath.Join(config, name))
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := owner.Release(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	plan, err := s.PlanReturn(rp, tempDir(t))
	if err != nil || plan.Compatible || !strings.Contains(strings.Join(plan.Incompatible, ","), "crown_go_only") {
		t.Fatalf("missing incompatible return plan: %+v %v", plan, err)
	}
	export := filepath.Join(tempDir(t), "current.thrn")
	if err := s.Export(export, AllParts, tempDir(t)); err != nil {
		t.Fatal(err)
	}
	stopErr := errors.New("test interruption")
	func() {
		original := failpoint
		defer func() { failpoint = original }()
		failpoint = func(step string) error {
			if step == stop {
				return stopErr
			}
			return nil
		}
		err = s.RestoreReturnPoint(rp, ReturnChoice{ExportPath: export, Confirmed: true})
	}()
	if stop == "complete" && err != nil || stop != "complete" && !errors.Is(err, stopErr) {
		t.Fatalf("restore at %s: %v", stop, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	restored := stop != "prepared"
	if r := again.Recovered; r.Found != (stop != "complete") || r.RolledBack != !restored || r.RolledOn != (restored && stop != "complete") {
		t.Fatalf("unexpected recovery: %+v", r)
	}
	if _, err := os.Stat(journalPath(config)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pending journal: %v", err)
	}
	if treeHash(t, rp.Dir) != backup {
		t.Error("return point was modified")
	}
	inv, err := TakeInventory(config)
	if err != nil {
		t.Fatal(err)
	}
	for name, class := range local {
		e, ok := inv.Find(name)
		sum, err := fileSHA256(filepath.Join(config, name))
		if !ok || e.Class != class || e.Dir || err != nil || sum != digests[name] {
			t.Errorf("%s was replaced, lost or misclassified", name)
		}
	}

	check := func(query, want string) {
		t.Helper()
		if got := qtRead(t, config, query); got != want {
			t.Errorf("%s: got %q, want %q", query, got, want)
		}
	}
	check("SELECT counter FROM otp_profiles WHERE id=1", "11")
	check("SELECT profile_last_id FROM entity_ids", "40")
	check("SELECT value FROM settings WHERE key='device_id'", "current-device")
	check("SELECT value FROM settings WHERE key='inbound_socks_port'", "23080")
	check("SELECT count(*) FROM settings WHERE key='device_name' AND typeof(value)='blob' AND value=CAST('local' AS BLOB)", "1")
	check("SELECT count(*) FROM settings WHERE key='remember_enable'", "0")
	ui, err := readCrownSettings(config)
	if err != nil {
		t.Fatal(err)
	}
	fields, err := decodeCrownSettings(ui)
	if err != nil {
		t.Fatal(err)
	}
	if string(fields["connection_method"]) != `"tun"` {
		t.Error("preferred connection method was rolled back")
	}
	icon, err := os.ReadFile(filepath.Join(config, "icons", "Off.png"))
	if err != nil {
		t.Fatal(err)
	}
	if restored {
		check("SELECT name FROM profiles WHERE id=11", "North")
		check("SELECT count(*) FROM profiles WHERE id=40", "0")
		check("SELECT count(*) FROM sqlite_master WHERE name='crown_go_only'", "0")
		check("SELECT value FROM settings WHERE key='direct_dns'", "192.0.2.53")
		if string(icon) != "old icon" || string(fields["traffic_mode"]) != `"custom"` || fields["future_ui"] == nil || fields["new_ui"] != nil {
			t.Error("portable settings or icon not restored")
		}
	} else {
		check("SELECT name FROM profiles WHERE id=11", "Changed")
		check("SELECT name FROM profiles WHERE id=40", "New portable")
		if string(icon) != "current icon" || string(fields["traffic_mode"]) != `"smart"` || fields["new_ui"] == nil {
			t.Error("prepared return replaced portable data")
		}
	}
	data, err := os.ReadFile(export)
	if err != nil {
		t.Fatal(err)
	}
	a, err := ReadArchive(bytes.NewReader(data))
	if err != nil || a.Parts() != AllParts || string(a.Files["icons/Off.png"]) != "current icon" {
		t.Fatalf("missing full export: %v", err)
	}
	exported := tempDir(t)
	if err := os.WriteFile(filepath.Join(exported, "crown.db"), a.Files["database"], 0o600); err != nil {
		t.Fatal(err)
	}
	if qtRead(t, exported, "SELECT name FROM profiles WHERE id=40") != "New portable" ||
		qtRead(t, exported, "SELECT count(*) FROM settings WHERE key='device_id'") != "0" ||
		bytes.Contains(a.Files["crown.json"], []byte("connection_method")) {
		t.Error("current portable row missing or device settings leaked to export")
	}
}

// A restarted client has only the persisted reference, not the original
// ReturnPoint object. Load it under the new session's lock and use it.
func TestExplicitReturnAfterRestart(t *testing.T) {
	config := makeProfile(t, tempDir(t), "subscriptions")
	reference := func() string {
		s, err := Open(config)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		rp, _, err := s.Begin(testSupport())
		if err != nil {
			t.Fatal(err)
		}
		ref := rp.Reference()
		if ref == "" {
			t.Fatal("empty return point reference")
		}
		return ref
	}()

	owner, err := Acquire(config, "gui")
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Release()
	setLive(t, config, `CREATE TABLE crown_go_only (x);
		UPDATE profiles SET name='After restart' WHERE id=11;
		UPDATE settings SET value='new-device' WHERE key='device_id'`)
	if err := owner.Release(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rp, err := s.LoadReturnPoint(reference)
	if err != nil || rp == nil || rp.Reference() != reference {
		t.Fatalf("reload return point: %v", err)
	}
	plan, err := s.PlanReturn(rp, tempDir(t))
	if err != nil || plan.Compatible || qtRead(t, config, "SELECT name FROM profiles WHERE id=11") != "After restart" {
		t.Fatalf("planning after restart: %+v %v", plan, err)
	}
	export := filepath.Join(tempDir(t), "current.thrn")
	if err := s.Export(export, AllParts, tempDir(t)); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreReturnPoint(rp, ReturnChoice{ExportPath: export, Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	if qtRead(t, config, "SELECT name FROM profiles WHERE id=11") != "North" ||
		qtRead(t, config, "SELECT value FROM settings WHERE key='device_id'") != "new-device" {
		t.Fatal("reloaded return point did not restore portable data and keep device settings")
	}
}
