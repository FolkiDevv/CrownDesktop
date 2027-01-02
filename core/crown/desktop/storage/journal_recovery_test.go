package storage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func pendingRecord(t *testing.T, dir string) journalRecord {
	t.Helper()
	raw, err := os.ReadFile(journalPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	var rec journalRecord
	if json.Unmarshal(raw, &rec) != nil || !rec.valid() {
		t.Fatal("invalid journal")
	}
	return rec
}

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
			rec := pendingRecord(t, dir)
			broken := target + rec.suffix(stagedSuffix)
			if step == "swapped" {
				broken = target
			}
			if err := os.Remove(broken); err != nil {
				t.Fatal(err)
			}
			if res, err := Recover(l, dir); err == nil || res.RolledOn || !exists(journalPath(dir)) {
				t.Fatalf("missing file was accepted: %+v %v", res, err)
			}
			backup := target + rec.suffix(previousSuffix)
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
			if name == "journal-temp" || name == "b"+stagedSuffix {
				if err != nil {
					t.Fatal(err)
				}
				if b, err := os.ReadFile(filepath.Join(dir, "b")); err != nil || string(b) != "second" {
					t.Fatal("failed to commit around an unrelated file")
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

// A panic bypasses the normal error path. Reopen with a fresh lock to
// exercise recovery from disk without starting a subprocess.
func TestInterruptedStageRetry(t *testing.T) {
	for _, step := range []string{"stage:crown.db", "stage:icons/Off.png", "prepared"} {
		t.Run(step, func(t *testing.T) {
			dir := tempDir(t)
			target := filepath.Join(dir, "crown.db")
			if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			foreign := target + ".unrelated" + stagedSuffix
			if err := os.WriteFile(foreign, []byte("unrelated"), 0600); err != nil {
				t.Fatal(err)
			}
			s, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			func() {
				defer s.Close()
				old := failpoint
				defer func() {
					failpoint = old
					if recover() != step {
						t.Fatal("interruption not reached")
					}
				}()
				failpoint = func(at string) error {
					if at == step {
						panic(at)
					}
					return nil
				}
				_ = CommitFiles(s.Lock, dir, map[string][]byte{"crown.db": []byte("staged"), "icons/Off.png": []byte("new")})
			}()
			rec := pendingRecord(t, dir)
			want := stateStaging
			if step == "prepared" {
				want = statePrepared
			}
			if rec.State != want {
				t.Fatal("stage was not covered by a rollback record")
			}
			s, err = Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if !s.Recovered.RolledBack || exists(journalPath(dir)) {
				t.Fatal("no verified rollback")
			}
			for _, c := range rec.Changes {
				if exists(abs(dir, c.Target) + rec.suffix(stagedSuffix)) {
					t.Fatal("owned stage remains")
				}
			}
			if b, err := os.ReadFile(target); err != nil || string(b) != "original" || exists(filepath.Join(dir, "icons", "Off.png")) {
				t.Fatal("interruption changed targets")
			}
			if err := CommitFiles(s.Lock, dir, map[string][]byte{"crown.db": []byte("retry"), "icons/Off.png": []byte("retry icon")}); err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(target); err != nil || string(b) != "retry" {
				t.Fatal("retry failed")
			}
			if b, err := os.ReadFile(foreign); err != nil || string(b) != "unrelated" {
				t.Fatal("deleted unrelated file")
			}
		})
	}
}

func TestLegacyStageDoesNotBlockRetry(t *testing.T) {
	dir := tempDir(t)
	target := filepath.Join(dir, "crown.db")
	if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	// An old process may have died before publishing its journal. This
	// could also be somebody else's file, even if its contents match.
	if err := os.WriteFile(target+stagedSuffix, []byte("retry"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := CommitFiles(s.Lock, dir, map[string][]byte{"crown.db": []byte("retry")}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{target, target + stagedSuffix} {
		if b, err := os.ReadFile(path); err != nil || string(b) != "retry" {
			t.Fatal("wrong bytes after retry")
		}
	}
}

func TestLegacyJournalRecovery(t *testing.T) {
	for _, state := range []string{statePrepared, stateCommitted} {
		t.Run(state, func(t *testing.T) {
			dir := tempDir(t)
			target := filepath.Join(dir, "a")
			if err := writeSynced(target, []byte("original")); err != nil {
				t.Fatal(err)
			}
			if err := writeSynced(target+stagedSuffix, []byte("replacement")); err != nil {
				t.Fatal(err)
			}
			sum, err := fileSHA256(target + stagedSuffix)
			if err != nil {
				t.Fatal(err)
			}
			if err := writeJournal(dir, journalRecord{Version: 1, State: state, Changes: []journalChange{{Target: "a", SHA256: sum}}}); err != nil {
				t.Fatal(err)
			}
			s, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			want := "original"
			if state == stateCommitted {
				want = "replacement"
			}
			if got, err := os.ReadFile(target); err != nil || string(got) != want || exists(target+stagedSuffix) || exists(journalPath(dir)) {
				t.Fatal("incorrect legacy recovery")
			}
		})
	}
}

func TestJournalUnverifiedPayload(t *testing.T) {
	for _, state := range []string{stateStaging, statePrepared, stateCommitted} {
		t.Run(state, func(t *testing.T) {
			dir := tempDir(t)
			target := filepath.Join(dir, "a")
			if err := writeSynced(target, []byte("original")); err != nil {
				t.Fatal(err)
			}
			sum, err := fileSHA256(target)
			if err != nil {
				t.Fatal(err)
			}
			rec := journalRecord{Version: 2, State: state, ID: "00112233445566778899aabbccddeeff", Changes: []journalChange{{Target: "a", SHA256: sum}}}
			if err := writeJournal(dir, rec); err != nil {
				t.Fatal(err)
			}
			stage := target + rec.suffix(stagedSuffix)
			if err := writeSynced(stage, []byte("orig")); err != nil {
				t.Fatal(err)
			}
			s, err := Open(dir)
			if state == stateStaging {
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				if !s.Recovered.RolledBack {
					t.Fatal("did not recover interrupted write")
				}
				if err := CommitFiles(s.Lock, dir, map[string][]byte{"a": []byte("original")}); err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, ErrConflict) || !exists(journalPath(dir)) {
				t.Fatal("unverified payload accepted")
			}
			if got, err := os.ReadFile(stage); err != nil || string(got) != "orig" {
				t.Fatal("removed or changed unverified file")
			}
			if got, err := os.ReadFile(target); err != nil || string(got) != "original" {
				t.Fatal("changed original")
			}
		})
	}
}

func TestJournalRejectsInvalidIdentity(t *testing.T) {
	for _, rec := range []journalRecord{
		{Version: 1, State: stateStaging},
		{Version: 1, State: stateCommitted, ID: "00112233445566778899aabbccddeeff"},
		{Version: 2, State: statePrepared},
		{Version: 2, State: stateStaging, ID: "00112233445566778899aabbccdd/../"},
		{Version: 2, State: "unknown", ID: "00112233445566778899aabbccddeeff"},
	} {
		dir := tempDir(t)
		if err := writeJournal(dir, rec); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(dir); err == nil || !exists(journalPath(dir)) {
			t.Fatal("malformed journal accepted or lost")
		}
	}
}
