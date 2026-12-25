package storage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// LockFileName is the name of Qt's lock file inside the config directory (DataDirLock.cpp).
const LockFileName = ".lock"

// maxOwnerRecord matches MAX_OWNER_RECORD in DataDirLock.cpp.
const maxOwnerRecord = 4096

// ErrBusy means another owner (Qt or another Go process) holds the config directory.
var ErrBusy = errors.New("storage: the data directory is held by another owner")

// Owner is the record an owner writes into the lock file: {"mode","pid","started"}.
type Owner struct {
	Mode    string `json:"mode"`
	PID     int64  `json:"pid"`
	Started int64  `json:"started"`
}

// Describe renders the owner as DataDirLock::DescribeOwner does.
func (o Owner) Describe() string {
	text := o.Mode
	if text == "" {
		text = "another Throne"
	}
	var details []string
	if o.PID > 0 {
		details = append(details, "PID "+strconv.FormatInt(o.PID, 10))
	}
	if o.Started > 0 {
		details = append(details, "since "+time.Unix(o.Started, 0).Format("2006-01-02 15:04:05"))
	}
	if len(details) > 0 {
		text += " (" + strings.Join(details, ", ") + ")"
	}
	return text
}

// Lock is an exclusive hold on a config directory, compatible with Qt's DataDirLock on every platform.
type Lock struct {
	configDir string
	file      *os.File
	// WriteError is set when the lock is held but the owner record could not be written; the hold stays valid.
	WriteError error
}

// ConfigDir is the directory this lock holds.
func (l *Lock) ConfigDir() string { return l.configDir }

// Held reports whether the lock is still held.
func (l *Lock) Held() bool { return l != nil && l.file != nil }

// Release frees the lock. It is safe to call twice.
func (l *Lock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := unlockFile(l.file)
	if cerr := l.file.Close(); err == nil {
		err = cerr
	}
	l.file = nil
	return err
}

// Acquire takes the lock of configDir without waiting. It returns ErrBusy when another owner holds it and another
// error when exclusivity cannot be confirmed (a link, a FIFO, a read-only directory): the caller must not write then.
func Acquire(configDir, mode string) (*Lock, error) {
	abs, err := filepath.Abs(configDir)
	if err != nil {
		return nil, err
	}
	record, _ := json.Marshal(Owner{Mode: mode, PID: int64(os.Getpid()), Started: time.Now().Unix()})
	f, err := lockFile(filepath.Join(abs, LockFileName))
	if err != nil {
		return nil, err
	}
	l := &Lock{configDir: abs, file: f}
	if err := f.Truncate(0); err != nil {
		l.WriteError = err
	} else if _, err := f.WriteAt(record, 0); err != nil {
		l.WriteError = err
	}
	return l, nil
}

// ReadOwner reads the owner record without taking the lock; ok is false when there is none or it is not JSON.
func ReadOwner(configDir string) (Owner, bool) {
	data, err := readOwnerBytes(filepath.Join(configDir, LockFileName))
	if err != nil {
		return Owner{}, false
	}
	if len(data) > maxOwnerRecord {
		data = data[:maxOwnerRecord]
	}
	var o Owner
	if json.Unmarshal([]byte(strings.TrimSpace(string(data))), &o) != nil {
		return Owner{}, false
	}
	return o, true
}

// RequireHeld returns an error unless l holds configDir: every write path calls it first.
func RequireHeld(l *Lock, configDir string) error {
	if !l.Held() {
		return errors.New("storage: writing needs the data directory lock")
	}
	abs, err := filepath.Abs(configDir)
	if err != nil {
		return err
	}
	if !samePath(abs, l.configDir) {
		return errors.New("storage: the lock is held on another directory")
	}
	return nil
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if filepath.Separator == '\\' {
		return strings.EqualFold(a, b)
	}
	return a == b
}
