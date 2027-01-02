package storage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Keep the actual SQLite source copies alive across verification. This makes
// the late cleanup case deterministic without depending on a Windows scanner.
func TestBeginSnapshotScratch(t *testing.T) {
	config := makeProfile(t, tempDir(t), "upgrade")
	stats, err := openSQLite(filepath.Join(config, "throne_stats.db"))
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, stats, "CREATE TABLE sample (n INTEGER); INSERT INTO sample VALUES (42)")
	if err := stats.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(config)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	work := tempDir(t)
	point, _, err := s.beginLocked(testSupport(), work)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(work)
	if err != nil {
		t.Fatal(err)
	}
	var copies int
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".snapshot-") {
			continue
		}
		file := filepath.Join(work, entry.Name(), "db.sqlite")
		if st, err := os.Lstat(file); err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			t.Fatal("missing temporary database outside the point")
		}
		copies++
	}
	if copies != 2 || point.Files["crown.db"] == "" || point.Files["throne_stats.db"] == "" {
		t.Fatal("expected separate scratch and preserved copies for both databases")
	}
	if err := s.verifyReturnPoint(point); err != nil {
		t.Fatalf("private scratch invalidated the point: %v", err)
	}
}

func TestBeginRejectsSnapshotDirectory(t *testing.T) {
	s, point := returnFixture(t)
	extra := filepath.Join(point.Dir, "files", ".snapshot-407864920")
	if err := os.Mkdir(extra, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.verifyReturnPoint(point); !errors.Is(err, ErrLinkEscape) {
		t.Fatalf("unexpected directory in closed inventory: got %v, want ErrLinkEscape", err)
	}
}
