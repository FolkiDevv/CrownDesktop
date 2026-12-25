package storage

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLockIsExclusiveAndReadable(t *testing.T) {
	dir := filepath.Join(tempDir(t), "Профиль ✓ data")
	os.MkdirAll(dir, 0o700)
	l, err := Acquire(dir, "qt-gui")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(dir, LockMode); !errors.Is(err, ErrBusy) {
		t.Fatalf("second owner: %v, want ErrBusy", err)
	}
	o, ok := ReadOwner(dir)
	if !ok || o.Mode != "qt-gui" || o.PID != int64(os.Getpid()) {
		t.Fatalf("owner %+v %v", o, ok)
	}
	if !strings.Contains(o.Describe(), "PID") {
		t.Fatal(o.Describe())
	}
	if _, err := Open(dir); !errors.Is(err, ErrBusy) {
		t.Fatalf("Open under another owner: %v", err)
	}
	l.Release()
	l2, err := Acquire(dir, LockMode)
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Release()
	if err := RequireHeld(l2, filepath.Join(dir, ".")); err != nil {
		t.Fatal(err)
	}
	if err := RequireHeld(l2, tempDir(t)); err == nil {
		t.Fatal("a lock on one directory allowed writing another")
	}
}

func TestResolveDataDir(t *testing.T) {
	base := tempDir(t)
	install, user := filepath.Join(base, "Crown"), filepath.Join(base, "Пользователь", "Crown")
	usable := func(bool) func(string) bool { return nil }
	_ = usable
	yes := func(string) bool { return true }
	no := func(string) bool { return false }

	d := ResolveDataDir(DataDirOptions{InstallDir: install, UserDir: user, Usable: yes})
	if d.Root != install || d.UseAppdata || d.ConfigDir != filepath.Join(install, "config") {
		t.Fatalf("portable: %+v", d)
	}
	d = ResolveDataDir(DataDirOptions{Args: []string{"-appdata"}, InstallDir: install, UserDir: user, Usable: yes})
	if d.Root != user || !d.UseAppdata {
		t.Fatalf("-appdata: %+v", d)
	}
	d = ResolveDataDir(DataDirOptions{Args: []string{"-appdata", "профиль"}, RelativeBase: install, InstallDir: install, UserDir: user})
	if d.Root != filepath.Join(install, "профиль") || d.AppdataDir != "профиль" {
		t.Fatalf("-appdata dir: %+v", d)
	}
	d = ResolveDataDir(DataDirOptions{Args: []string{"-appdata", "-many"}, InstallDir: install, UserDir: user})
	if d.Root != user {
		t.Fatalf("-appdata followed by an option: %+v", d)
	}
	d = ResolveDataDir(DataDirOptions{ForceAppdata: true, InstallDir: install, UserDir: user})
	if d.Root != user {
		t.Fatalf("packaged Linux: %+v", d)
	}
	os.MkdirAll(filepath.Join(install, "config"), 0o700)
	os.WriteFile(filepath.Join(install, "config", "crown.db"), nil, 0o600)
	d = ResolveDataDir(DataDirOptions{InstallDir: install, UserDir: user, Usable: no})
	if d.Root != user || !d.NeedsAdoption {
		t.Fatalf("unwritable install dir: %+v", d)
	}
	if _, err := os.Stat(filepath.Join(user, "config")); err == nil {
		t.Fatal("resolution created the user directory")
	}
	os.MkdirAll(filepath.Join(user, "config"), 0o700)
	os.WriteFile(filepath.Join(user, "config", ".install-dir-unwritable"), []byte(filepath.ToSlash(install)), 0o600)
	d = ResolveDataDir(DataDirOptions{InstallDir: install, UserDir: user, Usable: yes})
	if d.Root != user || d.NeedsAdoption {
		t.Fatalf("pinned fallback: %+v", d)
	}
}

func TestVanishedSQLiteTemp(t *testing.T) {
	for _, name := range []string{"CROWN.DB-SHM.tmp", "throne_stats.db-wal.tmp"} {
		if !vanishedSQLiteTemp(name, &os.PathError{Op: "open", Path: name, Err: os.ErrNotExist}) ||
			vanishedSQLiteTemp(name, os.ErrPermission) || vanishedSQLiteTemp(name, nil) {
			t.Fatalf("wrong temporary file handling for %s", name)
		}
	}
	for _, name := range []string{"crown.db", "crown.db-wal", "icons/crown.db-shm.tmp", "crown.json-wal.tmp", "future-file.tmp"} {
		if vanishedSQLiteTemp(name, os.ErrNotExist) {
			t.Fatalf("would lose %s", name)
		}
	}
	if sqliteSide("hwid-journal") || !sqliteSide("crown.db-journal") {
		t.Fatal("only SQLite databases have side files")
	}
}

func TestInventoryClassifies(t *testing.T) {
	config := makeProfile(t, tempDir(t), "repair")
	inv, err := TakeInventory(config)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Class{
		"crown.db": ClassPortable, "crown.json": ClassPortable, "hwid": ClassDevice, "repair-journal.json": ClassDevice,
		"crown/telemetry/queue.json": ClassDevice, "crown/auto-memory.json": ClassCache, "future-file.bin": ClassUnknown,
	}
	for path, class := range want {
		e, ok := inv.Find(path)
		if !ok || e.Class != class {
			t.Errorf("%s: %+v %v, want %s", path, e, ok, class)
		}
	}
}

// Preflight on every profile: it reads, finds the right problems and changes nothing in the directory.
func TestPreflightIsReadOnly(t *testing.T) {
	for _, kase := range []string{"clean", "upgrade", "subscriptions", "dependencies", "repair"} {
		t.Run(kase, func(t *testing.T) {
			config := makeProfile(t, tempDir(t), kase)
			before := treeHash(t, config)
			rep, err := Preflight(config, tempDir(t), testSupport())
			if err != nil {
				t.Fatal(err)
			}
			if after := treeHash(t, config); after != before {
				t.Fatalf("preflight changed the directory:\n%s\n%s", before, after)
			}
			if rep.Blocked() {
				t.Fatalf("blocked: %+v %+v", rep.Findings, rep.DB.Findings)
			}
			if kase == "clean" {
				return
			}
			if rep.DB.Counts["profiles"] == 0 || rep.DB.ActiveProfile != 11 {
				t.Fatalf("db: %+v", rep.DB)
			}
			if kase == "dependencies" && !hasCode(rep.DB.Findings, "chain_member") {
				t.Fatalf("missing chain member not found: %+v", rep.DB.Findings)
			}
			if !hasCode(rep.Findings, "unknown_entry") {
				t.Fatal("the unknown file was not reported")
			}
		})
	}
}

func TestPreflightBlocksUnsupportedActiveDependency(t *testing.T) {
	config := makeProfile(t, tempDir(t), "dependencies")
	setLive(t, config, "UPDATE settings SET value='14' WHERE key='remember_id'")
	rep, err := Preflight(config, tempDir(t), testSupport())
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Blocked() || !hasCode(rep.DB.Findings, "active_missing") {
		t.Fatalf("chain to a missing profile: %+v", rep.DB.Findings)
	}
	setLive(t, config, "UPDATE settings SET value='12' WHERE key='remember_id'")
	rep, _ = Preflight(config, tempDir(t), Support{ProfileTypes: map[string]bool{"shadowsocks": true}})
	if !hasCode(rep.DB.Findings, "active_unsupported") {
		t.Fatalf("unsupported type: %+v", rep.DB.Findings)
	}
	s, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	before := treeHash(t, config)
	if _, _, err := s.Begin(Support{ProfileTypes: map[string]bool{"shadowsocks": true}}); !errors.Is(err, ErrBlocked) {
		t.Fatalf("Begin: %v", err)
	}
	if treeHash(t, config) != before {
		t.Fatal("a blocked Begin changed data")
	}
}

// The WAL holds committed rows the main file does not have yet: a copy of crown.db alone loses them.
func TestSnapshotFoldsWAL(t *testing.T) {
	config := makeProfile(t, tempDir(t), "subscriptions")
	live, err := openSQLite(filepath.Join(config, "crown.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	mustExec(t, live, "PRAGMA wal_autocheckpoint = 0")
	mustExec(t, live, `INSERT INTO profiles (id,type,name,gid,outbound_json) VALUES (20,'socks','Только в WAL',1,'{}')`)
	if info, err := os.Stat(filepath.Join(config, "crown.db-wal")); err != nil || info.Size() == 0 {
		t.Fatalf("no WAL: %v", err)
	}
	work := tempDir(t)
	snap, err := SnapshotDatabase(filepath.Join(config, "crown.db"), filepath.Join(work, "snap.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Sources["crown.db-wal"]; !ok {
		t.Fatal("the WAL was not copied")
	}
	rep, err := ValidateDatabase(snap.Path, DefaultSupport())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Counts["profiles"] != 3 {
		t.Fatalf("snapshot holds %d profiles, want 3", rep.Counts["profiles"])
	}
	// Control: the main file alone.
	alone := filepath.Join(work, "alone.db")
	copyFile(filepath.Join(config, "crown.db"), alone)
	rep, _ = ValidateDatabase(alone, DefaultSupport())
	if rep.Counts["profiles"] == 3 {
		t.Fatal("control: the main file already had the WAL rows")
	}
}

func TestValidateFindsBrokenData(t *testing.T) {
	config := makeProfile(t, tempDir(t), "subscriptions")
	setLive(t, config, "UPDATE entity_ids SET profile_last_id = 1")
	setLive(t, config, "CREATE TABLE future_table (x)")
	rep, err := Preflight(config, tempDir(t), DefaultSupport())
	if err != nil {
		t.Fatal(err)
	}
	if !hasCode(rep.DB.Findings, "entity_ids_behind") || !hasCode(rep.DB.Findings, "unknown_table") {
		t.Fatalf("%+v", rep.DB.Findings)
	}
	// A corrupted copy is a blocker, never a silent pass.
	bad := filepath.Join(tempDir(t), "bad.db")
	data, _ := os.ReadFile(filepath.Join(config, "crown.db"))
	if len(data) < 8192 {
		t.Skip("database too small to corrupt a page")
	}
	for i := 4096; i < 4096+12; i++ {
		data[i] ^= 0x5a
	}
	os.WriteFile(bad, data, 0o600)
	rep2, err := ValidateDatabase(bad, DefaultSupport())
	if err == nil && !rep2.Blocked() {
		t.Fatal("corruption was not found")
	}
}

func TestThrnReadsQtArchives(t *testing.T) {
	db := []byte("SQLite format 3\x00 fake")
	v1 := qtArchive(1, map[string]any{"backup_version": 1}, map[string][]byte{"database": db})
	a, err := ReadArchive(bytes.NewReader(v1))
	if err != nil {
		t.Fatal(err)
	}
	if p := a.Parts(); !p.Profiles || !p.Routes || !p.Settings || p.OTP || p.Icons {
		t.Fatalf("v1 parts %+v", p)
	}
	v2 := qtArchive(2, map[string]any{"backup_version": 2, "future_meta": "kept",
		"parts": map[string]bool{"profiles": true, "routes": true, "settings": true, "icons": true}},
		map[string][]byte{"database": db, "crown.json": []byte(`{"traffic_mode":"custom"}`), "icons/Стрелка.png": {1}})
	a, err = ReadArchive(bytes.NewReader(v2))
	if err != nil {
		t.Fatal(err)
	}
	if p := a.Parts(); !p.Profiles || !p.Icons || p.OTP {
		t.Fatalf("v2 parts %+v", p)
	}
	// Go writes v2 that Qt's layout decodes byte for byte the same way.
	var out bytes.Buffer
	if err := WriteArchive(&out, a.Meta, a.Parts(), a.Files); err != nil {
		t.Fatal(err)
	}
	b, err := ReadArchive(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if b.Version != 2 || string(b.Meta["future_meta"]) != `"kept"` || !bytes.Equal(b.Files["icons/Стрелка.png"], []byte{1}) {
		t.Fatalf("round trip: %+v", b)
	}
	for name, data := range map[string][]byte{
		"broken":  v2[:len(v2)-17],
		"magic":   append([]byte("XXXX"), v2[4:]...),
		"newer":   append(append([]byte("THRN"), 3, 0, 0, 0), v2[8:]...),
		"odd str": append(append([]byte("THRN"), 2, 0, 0, 0), 3, 0, 0, 0, 'a', 'b', 'c'),
		"empty":   qtArchive(2, map[string]any{"parts": map[string]bool{}}, map[string][]byte{}),
	} {
		if _, err := ReadArchive(bytes.NewReader(data)); err == nil {
			t.Errorf("%s archive was accepted", name)
		}
	}
	old := MaxArchiveSize
	MaxArchiveSize = 16
	defer func() { MaxArchiveSize = old }()
	if _, err := ReadArchive(bytes.NewReader(v2)); !errors.Is(err, ErrThrnTooLarge) {
		t.Fatalf("oversized: %v", err)
	}
}

func treeHash(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		// A -wal or -shm SQLite just deleted can still be listed on Windows while a scanner holds it.
		if err != nil || strings.HasSuffix(path, "-wal") || strings.HasSuffix(path, "-shm") {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		if info.IsDir() {
			b.WriteString(rel + "/\n")
			return nil
		}
		sum, readErr := fileSHA256(path)
		if vanishedSQLiteTemp(rel, readErr) {
			return nil
		}
		if readErr != nil {
			t.Fatalf("cannot verify %q: %v", rel, readErr)
		}
		b.WriteString(rel + " " + sum + "\n")
		return nil
	})
	return b.String()
}

func hasCode(fs []Finding, code string) bool {
	for _, f := range fs {
		if f.Code == code {
			return true
		}
	}
	return false
}

// setLive changes the Qt data as the Qt client would, between runs.
func setLive(t *testing.T, config, q string) {
	t.Helper()
	db, err := openSQLite(filepath.Join(config, "crown.db"))
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, q)
	db.Close()
}
