package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCommittedRecoveryRequiresEveryDigest(t *testing.T) {
	for _, step := range []string{"committed", "swap:b", "swapped"} {
		t.Run(step, func(t *testing.T) {
			dir := tempDir(t)
			l, err := Acquire(dir, LockMode)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Release()
			target := filepath.Join(dir, "b")
			if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			crash := errors.New("interrupted")
			old := failpoint
			defer func() { failpoint = old }()
			failpoint = func(s string) error {
				if s == step {
					return crash
				}
				return nil
			}
			err = CommitFiles(l, dir, map[string][]byte{"a": []byte("first"), "b": []byte("second")})
			failpoint = old
			if !errors.Is(err, crash) {
				t.Fatal(err)
			}
			broken := target + stagedSuffix
			if step == "swapped" {
				broken = target
			}
			if err := os.Remove(broken); err != nil {
				t.Fatal(err)
			}
			if res, err := Recover(l, dir); err == nil || res.RolledOn || !exists(journalPath(dir)) {
				t.Fatalf("missing file was accepted: %+v %v", res, err)
			}
			backup := target + previousSuffix
			if step == "committed" {
				backup = target
				if exists(filepath.Join(dir, "a")) {
					t.Fatal("partially applied the suspect journal")
				}
			}
			if data, err := os.ReadFile(backup); err != nil || string(data) != "original" {
				t.Fatal("lost the original while attempting recovery")
			}
			if err := os.WriteFile(broken, []byte("second"), 0600); err != nil {
				t.Fatal(err)
			}
			if res, err := Recover(l, dir); err != nil || !res.RolledOn || exists(journalPath(dir)) {
				t.Fatalf("unable to retry: %+v %v", res, err)
			}
			if data, err := os.ReadFile(target); err != nil || string(data) != "second" {
				t.Fatal("lost new data after retry")
			}
		})
	}
}

func TestJournalNeverClaimsExistingAuxiliaryFiles(t *testing.T) {
	for _, name := range []string{"b" + stagedSuffix, "b" + previousSuffix, "link", "journal-temp"} {
		t.Run(name, func(t *testing.T) {
			dir := tempDir(t)
			l, err := Acquire(dir, LockMode)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Release()
			path := filepath.Join(dir, name)
			switch name {
			case "link":
				path = filepath.Join(tempDir(t), "outside")
				if err := os.Symlink(path, filepath.Join(dir, "b"+stagedSuffix)); err != nil {
					t.Skip(err)
				}
			case "journal-temp":
				path = journalPath(dir) + ".tmp"
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, []byte("unrelated"), 0600); err != nil {
				t.Fatal(err)
			}
			err = CommitFiles(l, dir, map[string][]byte{"a": []byte("first"), "b": []byte("second")})
			if name == "journal-temp" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || exists(filepath.Join(dir, "a")) || exists(journalPath(dir)) {
				t.Fatal("accepted a collision")
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "unrelated" {
				t.Fatal("changed a foreign file")
			}
			if name == "link" {
				if dest, err := os.Readlink(filepath.Join(dir, "b"+stagedSuffix)); err != nil || dest != path {
					t.Fatal("removed the foreign link")
				}
			}
		})
	}
}
