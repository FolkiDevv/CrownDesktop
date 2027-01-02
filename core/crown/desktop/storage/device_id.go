package storage

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
)

// PersistedDeviceID reads Qt's existing fallback ID only when it is still
// the one recorded at Begin. Absence on both sides is not an identity.
// Call before a transaction: verification reads the entire return point.
func (s *Session) PersistedDeviceID(rp *ReturnPoint) (string, error) {
	if s == nil || rp == nil || RequireHeld(s.Lock, s.ConfigDir) != nil || s.verifyReturnPoint(rp) != nil {
		return "", ErrConflict
	}
	return s.persistedDeviceID(rp)
}

// MatchesDeviceID rechecks the live file before a worker starts a transaction.
// The owner must have established this point through PersistedDeviceID first.
// Reference checks the in-memory manifest without rereading the backup.
func (s *Session) MatchesDeviceID(rp *ReturnPoint) bool {
	if s == nil || rp == nil || RequireHeld(s.Lock, s.ConfigDir) != nil || rp.Reference() == "" {
		return false
	}
	_, err := s.persistedDeviceID(rp)
	return err == nil
}

// Only after verifying the return point and holding its config lock.
func (s *Session) persistedDeviceID(rp *ReturnPoint) (string, error) {
	const name = "hwid"
	const limit = 256
	root, err := os.OpenRoot(s.ConfigDir)
	if err != nil {
		return "", ErrConflict
	}
	defer root.Close()
	if !s.deviceRootHeld(root) {
		return "", ErrConflict
	}
	want, recorded := rp.Files[name]
	before, err := root.Lstat(name)
	if !recorded {
		if !os.IsNotExist(err) || !s.deviceRootHeld(root) {
			return "", ErrConflict
		}
		if _, err = root.Lstat(name); !os.IsNotExist(err) {
			return "", ErrConflict
		}
		return "", nil
	}
	if err != nil || !before.Mode().IsRegular() || before.Size() < 32 || before.Size() > limit {
		return "", ErrConflict
	}
	// A FIFO substituted after Lstat must not block opening on Unix.
	file, err := root.OpenFile(name, returnReadFlags, 0)
	if err != nil {
		return "", ErrConflict
	}
	defer file.Close()
	stable := func() bool {
		opened, err := file.Stat()
		if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) || !singleReturnFile(file) {
			return false
		}
		current, err := root.Lstat(name)
		return err == nil && current.Mode().IsRegular() && os.SameFile(opened, current) &&
			before.Size() == current.Size() && before.ModTime().Equal(current.ModTime())
	}
	if !stable() {
		return "", ErrConflict
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(raw)) != before.Size() || !stable() || !s.deviceRootHeld(root) ||
		fmt.Sprintf("%x", sha256.Sum256(raw)) != want {
		return "", ErrConflict
	}

	// Qt reads this particular file as Latin-1, then applies trimmed().
	// Match its whitespace byte by byte, after verifying the exact bytes.
	for len(raw) > 0 && deviceIDSpace(raw[0]) {
		raw = raw[1:]
	}
	for len(raw) > 0 && deviceIDSpace(raw[len(raw)-1]) {
		raw = raw[:len(raw)-1]
	}
	if len(raw) != 32 {
		return "", ErrConflict
	}
	for _, c := range raw {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return "", ErrConflict
		}
	}
	return string(raw), nil
}

func deviceIDSpace(c byte) bool {
	return c >= '\t' && c <= '\r' || c == ' ' || c == 0x85 || c == 0xa0
}

// An open directory can survive a rename. Bind the read to both the
// current config path and the lock descriptor that authorized the point.
func (s *Session) deviceRootHeld(root *os.Root) bool {
	if RequireHeld(s.Lock, s.ConfigDir) != nil || s.Lock.ConfigDir() != s.ConfigDir {
		return false
	}
	config, err := os.Lstat(s.ConfigDir)
	if err != nil || config.Mode().Type() != os.ModeDir {
		return false
	}
	dir, err := root.Stat(".")
	if err != nil || !os.SameFile(config, dir) {
		return false
	}
	held, err := s.Lock.file.Stat()
	if err != nil || !singleReturnFile(s.Lock.file) {
		return false
	}
	entry, err := root.Lstat(LockFileName)
	return err == nil && entry.Mode().IsRegular() && os.SameFile(held, entry)
}
