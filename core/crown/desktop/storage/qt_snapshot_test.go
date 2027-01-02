package storage

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func qtSnapshotFixture(t *testing.T) string {
	t.Helper()
	dir := makeProfile(t, tempDir(t), "subscriptions")
	if err := writeSynced(filepath.Join(dir, LockFileName), []byte("{ \"mode\": \"qt-gui\" }\n")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func qtApproval(t *testing.T, dir string, support Support) *PreflightReport {
	t.Helper()
	rep, err := Preflight(dir, tempDir(t), support)
	if err != nil || rep.Blocked() || rep.DB == nil {
		t.Fatalf("preflight: %v %+v", err, rep)
	}
	return rep
}

func TestSnapshotQtProfilePrivateWAL(t *testing.T) {
	dir := qtSnapshotFixture(t)
	settings := []byte("{ \"connection_method\": \"proxy_only\", \"traffic_mode\": \"custom\", \"unknown\": 1.00 }\r\n")
	if err := os.WriteFile(filepath.Join(dir, crownSettings), settings, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := openSQLite(filepath.Join(dir, "crown.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mustExec(t, db, "PRAGMA wal_autocheckpoint = 0")
	mustExec(t, db, "INSERT INTO settings VALUES ('language','4')")
	wal := filepath.Join(dir, "crown.db-wal")
	sum, err := fileSHA256(wal)
	if err != nil || stamp(wal).size == 0 {
		t.Fatal("expected a pending WAL", err)
	}
	before := treeHash(t, dir)
	support := testSupport()
	rep := qtApproval(t, dir, support)
	checked := false
	support.CheckOutbound = func(_, _ string) bool {
		checked = true
		if f, err := lockExisting(filepath.Join(dir, LockFileName)); !errors.Is(err, ErrBusy) {
			if f != nil {
				f.Close()
			}
			t.Fatal("validation without exclusive ownership", err)
		}
		return true
	}
	work := tempDir(t)
	out, err := SnapshotQtProfile(rep, work, support)
	if err != nil || !checked {
		t.Fatal("snapshot or second validation failed", err)
	}
	entries, err := os.ReadDir(out)
	if err != nil || len(entries) != 2 || entries[0].Name() != "crown.db" || entries[1].Name() != crownSettings {
		t.Fatal("unexpected output", entries, err)
	}
	for _, name := range []string{".", "crown.db", crownSettings} {
		st, err := os.Stat(filepath.Join(out, name))
		if err != nil || runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
			t.Fatal("non-private output", name, err)
		}
	}
	if got, err := readCrownSettings(out); err != nil || !bytes.Equal(got, settings) {
		t.Fatal("settings changed", err)
	}
	if got := qtRead(t, out, "SELECT value FROM settings WHERE key='language'"); got != "4" {
		t.Fatal("lost language from WAL", got)
	}
	setLive(t, out, "UPDATE settings SET value='1' WHERE key='language'")
	if now, err := fileSHA256(wal); err != nil || now != sum || treeHash(t, dir) != before {
		t.Fatal("changed the original", err)
	}
	if entries, err := os.ReadDir(work); err != nil || len(entries) != 1 {
		t.Fatal("left raw inputs behind", err)
	}
}

func TestSnapshotQtProfileRefusesChanges(t *testing.T) {
	for _, tc := range []string{"no approval", "missing lock", "busy", "same lock bytes", "same JSON bytes", "linked DB",
		"new journal", "pending recovery", "inside source", "changed DB", "changed JSON", "during validation", "unsupported"} {
		t.Run(tc, func(t *testing.T) {
			dir, work := qtSnapshotFixture(t), tempDir(t)
			support := testSupport()
			rep := qtApproval(t, dir, support)
			lock, settings := filepath.Join(dir, LockFileName), filepath.Join(dir, crownSettings)
			var err error
			switch tc {
			case "no approval":
				rep = &PreflightReport{Inventory: rep.Inventory, DB: rep.DB}
			case "missing lock":
				err = os.Remove(lock)
			case "busy":
				var f *os.File
				f, err = lockExisting(lock)
				if err == nil {
					defer f.Close()
				}
			case "same lock bytes", "same JSON bytes":
				path := lock
				if tc == "same JSON bytes" {
					path = settings
				}
				if err = os.Rename(path, path+".old"); err == nil {
					_, err = copyFile(path+".old", path)
				}
			case "linked DB":
				err = os.Link(filepath.Join(dir, "crown.db"), filepath.Join(work, "alias"))
				if err != nil {
					t.Skip(err)
				}
			case "new journal":
				err = writeSynced(filepath.Join(dir, "crown.db-journal"), nil)
			case "pending recovery":
				if err = os.MkdirAll(filepath.Dir(journalPath(dir)), 0o700); err == nil {
					err = writeSynced(journalPath(dir), []byte("{}"))
				}
			case "inside source":
				work = filepath.Join(dir, "crown")
			case "changed DB":
				setLive(t, dir, "INSERT INTO settings VALUES ('language','1')")
			case "changed JSON":
				data, readErr := readCrownSettings(dir)
				if readErr != nil {
					t.Fatal(readErr)
				}
				err = os.WriteFile(settings, bytes.Replace(data, []byte("42"), []byte("43"), 1), 0o600)
			case "during validation":
				support.CheckOutbound = func(_, _ string) bool {
					if err := os.WriteFile(settings, []byte("{}"), 0o600); err != nil {
						t.Fatal(err)
					}
					return true
				}
			case "unsupported":
				support.ProfileTypes = nil
			}
			if err != nil {
				t.Fatal(err)
			}
			before := treeHash(t, work)
			out, err := SnapshotQtProfile(rep, work, support)
			if err == nil || out != "" || tc == "busy" && !errors.Is(err, ErrBusy) {
				t.Fatal("expected rejection", out, err)
			}
			if treeHash(t, work) != before {
				t.Fatal("left partial output or changed existing files")
			}
			if tc == "missing lock" {
				if _, err := os.Lstat(lock); !os.IsNotExist(err) {
					t.Fatal("created a lock")
				}
			}
		})
	}
}

func TestSnapshotQtProfileAbsentSettings(t *testing.T) {
	dir := qtSnapshotFixture(t)
	if err := os.Remove(filepath.Join(dir, crownSettings)); err != nil {
		t.Fatal(err)
	}
	support := testSupport()
	support.TUN = true
	rep := qtApproval(t, dir, support)
	if out, err := SnapshotQtProfile(rep, tempDir(t), testSupport()); out != "" || !errors.Is(err, ErrBlocked) {
		t.Fatal("accepted the default TUN method without support", out, err)
	}
	out, err := SnapshotQtProfile(rep, tempDir(t), support)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(out, crownSettings)); !os.IsNotExist(err) {
		t.Fatal("invented settings")
	}
}
