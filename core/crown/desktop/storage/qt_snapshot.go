package storage

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Keep the identity and the hashes of the actual preflight inputs private.
// Changes to public report fields cannot redirect a confirmed import.
type qtSource struct {
	dir   string
	files map[string]os.FileInfo
	sums  map[string]string
}

var qtInputs = []string{LockFileName, "crown.db", "crown.db-wal", "crown.db-journal", crownSettings}

// An ordinary Preflight can still inspect an unlocked or incomplete profile.
// Only a profile with an existing lock and unambiguous names can be imported.
func identifyQtSource(inv Inventory) *qtSource {
	if _, ok := inv.Find(LockFileName); !ok {
		return nil
	}
	dir, err := filepath.Abs(inv.ConfigDir)
	if err != nil {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	q := &qtSource{dir: dir, files: make(map[string]os.FileInfo)}
	for _, name := range append([]string{"."}, qtInputs...) {
		entry, err := root.Lstat(name)
		_, listed := inv.Find(name)
		if name != "." && !listed && os.IsNotExist(err) && name != LockFileName && name != "crown.db" {
			continue
		}
		if err != nil || name != "." && (!listed || !entry.Mode().IsRegular()) {
			return nil
		}
		// Stat the open handle. Path-based FileInfo on Windows can defer
		// looking up the file ID until SameFile is called after the dialog.
		f, err := root.OpenFile(name, returnReadFlags, 0)
		if err != nil {
			return nil
		}
		info, err := f.Stat()
		ok := err == nil && os.SameFile(info, entry) && (name == "." || singleReturnFile(f))
		f.Close()
		if !ok {
			return nil
		}
		q.files[name] = info
	}
	return q
}

// SnapshotQtProfile is called only after the user approves this Preflight
// report. The caller owns the returned directory under its private workDir.
// No owner record is written and no recovery runs on the original.
func SnapshotQtProfile(confirmed *PreflightReport, workDir string, support Support) (string, error) {
	if confirmed == nil || confirmed.qt == nil || confirmed.DB == nil || confirmed.Blocked() {
		return "", ErrBlocked
	}
	q := confirmed.qt
	dir, err := filepath.Abs(confirmed.Inventory.ConfigDir)
	if err != nil || dir != q.dir || workDir == "" {
		return "", ErrConflict
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	current, err := root.Stat(".")
	if err != nil || !os.SameFile(current, q.files["."]) {
		return "", ErrConflict
	}
	lock, err := root.Lstat(LockFileName)
	if err != nil || !lock.Mode().IsRegular() || !os.SameFile(lock, q.files[LockFileName]) {
		return "", ErrConflict
	}
	f, err := lockExisting(filepath.Join(dir, LockFileName))
	if err != nil {
		return "", err
	}
	s := &Session{ConfigDir: dir, Lock: &Lock{configDir: dir, file: f}}
	defer s.Close()
	held, err := f.Stat()
	if err != nil || !os.SameFile(held, q.files[LockFileName]) || !s.deviceRootHeld(root) {
		return "", ErrConflict
	}
	parent, err := q.privateParent(workDir)
	if err != nil {
		return "", err
	}
	raw, err := os.MkdirTemp(parent, ".qt-input-")
	if err != nil {
		return "", err
	}
	defer func() {
		if raw != "" {
			os.RemoveAll(raw)
		}
	}()
	if err := q.read(s, root, raw); err != nil {
		return "", err
	}
	data, err := readCrownSettings(raw)
	if err != nil || support.settingsBlocker(data, true) != nil {
		return "", ErrBlocked
	}
	out, err := os.MkdirTemp(parent, ".qt-profile-")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(out)
		}
	}()
	db := filepath.Join(out, "crown.db")
	if err := finishSnapshot(filepath.Join(dir, "crown.db"), filepath.Join(raw, "crown.db"), db); err != nil {
		return "", err
	}
	report, err := ValidateDatabase(db, support)
	if err != nil || report.Blocked() || !report.has("settings", "key") || !report.has("settings", "value") ||
		!report.has("profiles", "id") || !report.has("profiles", "outbound_json") {
		return "", ErrBlocked
	}
	if data != nil {
		if err := writeSynced(filepath.Join(out, crownSettings), data); err != nil {
			return "", err
		}
	}
	if err := os.RemoveAll(raw); err != nil {
		return "", err
	}
	raw = ""
	if err := q.read(s, root, ""); err != nil {
		return "", err
	}
	if err := s.Close(); err != nil {
		return "", err
	}
	keep = true
	return out, nil
}

// Check actual ancestors, including a different spelling of the same
// directory. SQLite interprets '?' as the start of DSN options.
func (q *qtSource) privateParent(workDir string) (string, error) {
	parent, err := filepath.Abs(workDir)
	if err != nil {
		return "", err
	}
	parent, err = filepath.EvalSymlinks(parent)
	if err != nil || strings.Contains(parent, "?") {
		return "", ErrConflict
	}
	for path := parent; ; path = filepath.Dir(path) {
		info, err := os.Stat(path)
		if err != nil || os.SameFile(info, q.files["."]) {
			return "", ErrConflict
		}
		if filepath.Dir(path) == path {
			return parent, nil
		}
	}
}

// With no destination, verify the live bytes again after SQLite validation.
// Include absence: a new WAL or settings file invalidates the approval too.
func (q *qtSource) read(s *Session, root *os.Root, dst string) error {
	if !s.deviceRootHeld(root) {
		return ErrConflict
	}
	if err := checkJournalPath(q.dir); err != nil {
		return err
	}
	if _, err := os.Lstat(journalPath(q.dir)); !os.IsNotExist(err) {
		return ErrJournalPending
	}
	inv, err := TakeInventory(q.dir)
	if err != nil {
		return err
	}
	for _, entry := range inv.Entries {
		if entry.Kind == "link" {
			return ErrLinkEscape
		}
		for _, name := range qtInputs {
			if entry.Path != name && strings.EqualFold(entry.Path, name) {
				return ErrConflict
			}
		}
	}
	for _, name := range qtInputs {
		if name == LockFileName {
			continue
		}
		want, known := q.files[name]
		_, listed := inv.Find(name)
		if !known && !listed && q.sums[name] == "" {
			if _, err := root.Lstat(name); os.IsNotExist(err) {
				continue
			}
		}
		if !known || !listed || q.sums[name] == "" {
			return ErrConflict
		}
		h := sha256.New()
		if dst == "" {
			err = copyPinnedFile(root, name, h, want)
		} else {
			f, openErr := os.OpenFile(filepath.Join(dst, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if openErr != nil {
				return openErr
			}
			err = copyPinnedFile(root, name, io.MultiWriter(f, h), want)
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
		}
		if err != nil {
			return err
		}
		if fmt.Sprintf("%x", h.Sum(nil)) != q.sums[name] {
			return ErrConflict
		}
	}
	if !s.deviceRootHeld(root) {
		return ErrConflict
	}
	return nil
}
