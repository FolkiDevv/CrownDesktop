package storage

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupCrownSettings(t *testing.T) {
	dir := makeProfile(t, tempDir(t), "upgrade")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	part := Parts{Settings: true}
	p := filepath.Join(tempDir(t), "settings.thrn")
	if err := s.Export(p, part, tempDir(t)); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	a, err := ReadArchive(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	settings, err := decodeCrownSettings(a.Files[crownSettings])
	if err != nil || settings["connection_method"] != nil || settings["future_ui"] == nil {
		t.Fatal("wrong portable settings", err)
	}
	arch := func(data string) []byte {
		a.Files[crownSettings] = []byte(data)
		return qtArchive(2, map[string]any{"parts": part}, a.Files)
	}
	before, _ := readCrownSettings(dir)
	for _, invalid := range []string{`{"x":`, `{"traffic_mode":"future"}`, `{"connection_method":"proxy","connection_method":"tun"}`} {
		if err := s.RestoreArchive(arch(invalid), part, tempDir(t), testSupport()); err == nil {
			t.Fatal("restored invalid settings")
		}
		if after, _ := readCrownSettings(dir); !bytes.Equal(before, after) {
			t.Fatal("failed restore wrote settings")
		}
	}
	if err := s.RestoreArchive(arch(`{"connection_method":"tun","traffic_mode":"smart"}`), part, tempDir(t), testSupport()); err != nil {
		t.Fatal(err)
	}
	data, _ := readCrownSettings(dir)
	got, err := decodeCrownSettings(data)
	if err != nil || string(got["connection_method"]) != `"proxy_only"` || string(got["traffic_mode"]) != `"smart"` || got["future_ui"] == nil {
		t.Fatal("restore lost the current method, portable change or retained field", err)
	}
}

func TestBlockUnreproduciblePreferences(t *testing.T) {
	dir := makeProfile(t, tempDir(t), "upgrade")
	for _, data := range []string{"", `{}`, `{"connection_method":"tun"}`, `{"connection_method":"proxy"}`, `{"connection_method":"proxy_only","traffic_mode":"secret"}`, `{"connection_method":"proxy","connection_method":"proxy_only"}`} {
		if err := os.WriteFile(filepath.Join(dir, crownSettings), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		rep, err := Preflight(dir, tempDir(t), testSupport())
		if err != nil || !rep.Blocked() || strings.Contains(fmt.Sprint(rep.Findings), "secret") {
			t.Fatalf("invalid preference %q: %+v %v", data, rep, err)
		}
	}
	if err := os.Remove(filepath.Join(dir, crownSettings)); err != nil {
		t.Fatal(err)
	}
	rep, err := Preflight(dir, tempDir(t), testSupport())
	if err != nil || !rep.Blocked() {
		t.Fatal("did not account for default TUN", err)
	}
	sup := testSupport()
	sup.TUN = true
	rep, err = Preflight(dir, tempDir(t), sup)
	if err != nil || rep.Blocked() {
		t.Fatal("TUN unavailable with capability", err)
	}
	setLive(t, dir, "INSERT OR REPLACE INTO settings(key,value) VALUES ('system_proxy_enabled','true')")
	rep, err = Preflight(dir, tempDir(t), sup)
	if err != nil || !rep.Blocked() {
		t.Fatal("system proxy ignored", err)
	}
	sup.SystemProxy = true
	setLive(t, dir, "UPDATE settings SET value='secret' WHERE key='system_proxy_enabled'")
	rep, err = Preflight(dir, tempDir(t), sup)
	if err != nil || !rep.Blocked() || strings.Contains(fmt.Sprint(rep.DB.Findings), "secret") {
		t.Fatal("unreadable setting skipped or echoed", err)
	}
}

func TestReplaceIncludesCommittedWAL(t *testing.T) {
	dir := makeProfile(t, tempDir(t), "upgrade")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	snap, _, err := s.Snapshot(tempDir(t), testSupport())
	if err != nil {
		t.Fatal(err)
	}
	db, err := openSQLite(snap.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mustExec(t, db, "PRAGMA journal_mode=WAL")
	mustExec(t, db, "UPDATE profiles SET name='saved-in-wal' WHERE id=11")
	if info, err := os.Stat(snap.Path + "-wal"); err != nil || info.Size() == 0 {
		t.Fatal("no pending WAL", err)
	}
	if err := s.ReplaceDatabase(snap, snap.Path, nil, testSupport()); err != nil {
		t.Fatal(err)
	}
	if got := qtRead(t, dir, "SELECT name FROM profiles WHERE id=11"); got != "saved-in-wal" {
		t.Fatalf("installed stale value %q", got)
	}
}

func TestCheckpointRefusesBusyReader(t *testing.T) {
	dir := makeProfile(t, tempDir(t), "upgrade")
	path := filepath.Join(dir, "crown.db")
	writer, err := openSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	mustExec(t, writer, "PRAGMA journal_mode=WAL")
	tx, err := writer.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var name string
	if err := tx.QueryRow("SELECT name FROM profiles WHERE id=11").Scan(&name); err != nil {
		t.Fatal(err)
	}
	setLive(t, dir, "UPDATE profiles SET name='new' WHERE id=11")
	if err := checkpointLive(path); !errors.Is(err, ErrConflict) {
		t.Fatalf("busy reader: %v", err)
	}
	if !exists(path+"-wal") || !exists(path+"-shm") || qtRead(t, dir, "SELECT name FROM profiles WHERE id=11") != "new" {
		t.Fatal("busy checkpoint damaged a live database")
	}
}
