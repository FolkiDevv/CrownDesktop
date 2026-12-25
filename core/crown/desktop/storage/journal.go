package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	journalDirName  = "storage-journal"
	returnDirName   = "return"
	journalFileName = "journal.json"
	stagedSuffix    = ".crown-new"
	previousSuffix  = ".crown-old"
)

// Journal states. "prepared" rolls back on recovery; "committed" (the commit point) rolls forward.
const (
	statePrepared  = "prepared"
	stateCommitted = "committed"
)

type journalChange struct {
	Target string `json:"target"` // relative to the config directory, slash-separated
	SHA256 string `json:"sha256"`
}

type journalRecord struct {
	Version int             `json:"version"`
	State   string          `json:"state"`
	Changes []journalChange `json:"changes"`
}

// failpoint lets tests stop a commit after any step, as a crash or a full disk would.
var failpoint = func(step string) error { return nil }

// ErrJournalPending means an unfinished journal exists: call Recover before another change.
var ErrJournalPending = errors.New("storage: an unfinished change journal exists")

func journalPath(configDir string) string {
	return filepath.Join(configDir, "crown", journalDirName, journalFileName)
}

// CommitFiles replaces several files of the config directory as one change. New contents are staged next to their
// targets and fsynced, the journal is written "prepared", then "committed" (the commit point), and only then are
// targets swapped. A crash before the commit point leaves the old files; after it, Recover finishes the swap.
func CommitFiles(l *Lock, configDir string, files map[string][]byte) error {
	if err := RequireHeld(l, configDir); err != nil {
		return err
	}
	if err := checkJournalPath(configDir); err != nil {
		return err
	}
	if _, err := os.Lstat(journalPath(configDir)); err == nil {
		return ErrJournalPending
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	rec := journalRecord{Version: 1, State: statePrepared}
	for _, rel := range sortedKeys(files) {
		if err := checkRelative(rel); err != nil {
			return err
		}
		if err := checkNoLinks(configDir, rel); err != nil {
			return err
		}
		for _, suffix := range []string{stagedSuffix, previousSuffix} {
			if _, err := os.Lstat(abs(configDir, rel) + suffix); !errors.Is(err, os.ErrNotExist) {
				if err != nil {
					return err
				}
				return fmt.Errorf("storage: auxiliary path for %s is occupied", rel)
			}
		}
		rec.Changes = append(rec.Changes, journalChange{Target: rel})
	}
	var need int64
	for _, data := range files {
		need += int64(len(data))
	}
	if err := ensureSpace(configDir, need*2+1<<20); err != nil {
		return err
	}
	stagedCount := 0
	cleanup := func() {
		for _, c := range rec.Changes[:stagedCount] {
			os.Remove(abs(configDir, c.Target) + stagedSuffix)
		}
	}
	for i, c := range rec.Changes {
		target := abs(configDir, c.Target)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			cleanup()
			return err
		}
		if err := writeSynced(target+stagedSuffix, files[c.Target]); err != nil {
			cleanup()
			return err
		}
		stagedCount++
		sum, err := fileSHA256(target + stagedSuffix)
		if err != nil {
			cleanup()
			return err
		}
		rec.Changes[i].SHA256 = sum
		if err := failpoint("stage:" + c.Target); err != nil {
			cleanup()
			return err
		}
	}
	if err := writeJournal(configDir, rec); err != nil {
		cleanup()
		os.Remove(journalPath(configDir))
		return err
	}
	if err := failpoint("prepared"); err != nil {
		return err
	}
	rec.State = stateCommitted
	if err := writeJournal(configDir, rec); err != nil {
		return err
	}
	if err := failpoint("committed"); err != nil {
		return err
	}
	return finish(configDir, rec)
}

// RecoverResult says what Recover did.
type RecoverResult struct {
	Found      bool
	RolledBack bool
	RolledOn   bool
}

// Recover completes or undoes an interrupted CommitFiles. It is idempotent: a crash inside it is recovered by the
// next call.
func Recover(l *Lock, configDir string) (RecoverResult, error) {
	if err := RequireHeld(l, configDir); err != nil {
		return RecoverResult{}, err
	}
	if err := checkJournalPath(configDir); err != nil {
		return RecoverResult{}, err
	}
	data, err := os.ReadFile(journalPath(configDir))
	if errors.Is(err, os.ErrNotExist) {
		return RecoverResult{}, nil
	}
	if err != nil {
		return RecoverResult{}, err
	}
	var rec journalRecord
	if json.Unmarshal(data, &rec) != nil || rec.Version != 1 || rec.State != statePrepared && rec.State != stateCommitted {
		// A torn journal was never the commit point: the commit record is written by an atomic rename.
		return RecoverResult{Found: true}, fmt.Errorf("storage: the change journal is unreadable; it is kept for a manual check")
	}
	for _, c := range rec.Changes {
		if err := checkRelative(c.Target); err != nil {
			return RecoverResult{Found: true}, err
		}
		if err := checkNoLinks(configDir, c.Target+stagedSuffix); err != nil {
			return RecoverResult{Found: true}, err
		}
	}
	if rec.State != stateCommitted {
		for _, c := range rec.Changes {
			staged := abs(configDir, c.Target) + stagedSuffix
			sum, err := fileSHA256(staged)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil || sum != c.SHA256 {
				return RecoverResult{Found: true}, ErrConflict
			}
			if err := os.Remove(staged); err != nil {
				return RecoverResult{Found: true}, err
			}
		}
		return RecoverResult{Found: true, RolledBack: true}, removeJournal(configDir)
	}
	err = finish(configDir, rec)
	return RecoverResult{Found: true, RolledOn: err == nil}, err
}

func checkJournalPath(dir string) error {
	return checkNoLinks(dir, "crown/"+journalDirName+"/"+journalFileName)
}

// Absence of the stage alone cannot prove a swap. Verify the whole
// transaction before replacing any more targets or discarding a backup.
func finish(configDir string, rec journalRecord) error {
	for _, c := range rec.Changes {
		for _, suffix := range []string{"", stagedSuffix, previousSuffix} {
			if err := checkNoLinks(configDir, c.Target+suffix); err != nil {
				return err
			}
		}
		target := abs(configDir, c.Target)
		sum, err := fileSHA256(target + stagedSuffix)
		if errors.Is(err, os.ErrNotExist) {
			sum, err = fileSHA256(target)
		}
		if err != nil || sum != c.SHA256 {
			return fmt.Errorf("%w: %s does not match the journal", ErrConflict, c.Target)
		}
	}
	for _, c := range rec.Changes {
		target := abs(configDir, c.Target)
		staged := target + stagedSuffix
		if _, err := os.Lstat(staged); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := checkNoLinks(configDir, c.Target); err != nil {
			return err
		}
		if err := checkNoLinks(configDir, c.Target+stagedSuffix); err != nil {
			return err
		}
		if exists(target) {
			if exists(target + previousSuffix) {
				return ErrConflict
			}
			if err := os.Rename(target, target+previousSuffix); err != nil {
				return err
			}
		}
		if err := failpoint("swap:" + c.Target); err != nil {
			return err
		}
		if err := os.Rename(staged, target); err != nil {
			return err
		}
		if err := syncDir(filepath.Dir(target)); err != nil {
			return err
		}
	}
	if err := failpoint("swapped"); err != nil {
		return err
	}
	for _, c := range rec.Changes {
		if sum, err := fileSHA256(abs(configDir, c.Target)); err != nil || sum != c.SHA256 {
			return ErrConflict
		}
	}
	for _, c := range rec.Changes {
		if err := os.Remove(abs(configDir, c.Target) + previousSuffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return removeJournal(configDir)
}

func writeJournal(configDir string, rec journalRecord) error {
	data, _ := json.Marshal(rec)
	path := journalPath(configDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeAtomic(path, data)
}

func removeJournal(configDir string) error {
	err := os.Remove(journalPath(configDir))
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	os.Remove(filepath.Dir(journalPath(configDir)))
	return err
}

// writeAtomic writes a file through a synced temporary file and a rename.
func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".crown-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err := syncContents(f, data); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return syncDir(filepath.Dir(path))
}

func writeSynced(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := syncContents(f, data); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}

func syncContents(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// checkRelative refuses a target that would leave the config directory.
func checkRelative(rel string) error {
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
	lower := strings.ToLower(rel)
	if rel == "." || strings.EqualFold(rel, LockFileName) ||
		strings.HasPrefix(lower+"/", "crown/"+journalDirName+"/") {
		return ErrConflict
	}
	for _, part := range strings.Split(lower, "/") {
		if strings.HasSuffix(part, stagedSuffix) || strings.HasSuffix(part, previousSuffix) {
			return ErrConflict
		}
	}
	if rel == "" || clean != rel || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") || filepath.IsAbs(filepath.FromSlash(rel)) || strings.HasPrefix(clean, "../") ||
		clean == ".." || strings.Contains(rel, ":") {
		return fmt.Errorf("storage: %q is not a file inside the config directory", rel)
	}
	return nil
}

func abs(configDir, rel string) string { return filepath.Join(configDir, filepath.FromSlash(rel)) }

// freeSpace is FreeSpace; tests replace it to simulate a full disk.
var freeSpace = FreeSpace

// ErrNoSpace means the volume has less free space than a step needs.
var ErrNoSpace = errors.New("storage: not enough free space")

func ensureSpace(dir string, need int64) error {
	free, err := freeSpace(dir)
	if err != nil {
		return err
	}
	if free < uint64(need) {
		return fmt.Errorf("%w: %d bytes needed, %d free", ErrNoSpace, need, free)
	}
	return nil
}
