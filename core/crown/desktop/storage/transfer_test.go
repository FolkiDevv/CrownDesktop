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
			db, _ := openSQLite(snap.Path)
			mustExec(t, db, "INSERT INTO profiles (id,type,name,gid,outbound_json) VALUES (30,'vless','Из Go',1,'{\"type\":\"vless\"}')")
			mustExec(t, db, "UPDATE entity_ids SET profile_last_id = MAX(profile_last_id, 30)")
			db.Close()
			ui := []byte(`{"traffic_mode":"smart","future_ui":{"version":42}}`)
			if err := s.ReplaceDatabase(snap, snap.Path, map[string][]byte{"crown.json": ui}, testSupport()); err != nil {
				t.Fatal(err)
			}
			plan, err := s.PlanReturn(rp, tempDir(t))
			if err != nil || !plan.Compatible {
				t.Fatalf("plan %+v %v", plan, err)
			}
			s.Close()

			// Qt side: takes its lock, reads new and old rows and its device settings.
			l, err := Acquire(config, "gui")
			if err != nil {
				t.Fatalf("Qt could not take its lock back: %v", err)
			}
			l.Release()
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
