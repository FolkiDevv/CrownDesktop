package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	_ "modernc.org/sqlite" // the "sqlite" driver: pure Go, no cgo
)

// ErrSourceChanged means a database file changed while it was copied: an owner is writing, the copy is unusable.
var ErrSourceChanged = errors.New("storage: the database changed while it was copied")

type fileStamp struct {
	exists bool
	size   int64
	mod    time.Time
}

func stamp(path string) fileStamp {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fileStamp{}
	}
	return fileStamp{true, info.Size(), info.ModTime()}
}

// openSQLite opens a database Go owns (a copy, never Qt's live file).
func openSQLite(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Windows can briefly list a SQLite scratch file while its last handle
// still excludes readers. Retry the open only, before creating any copy.
// A persistent error still aborts the backup.
func openSource(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err == nil || runtime.GOOS != "windows" || os.IsNotExist(err) {
		return f, err
	}
	base, tmp := strings.CutSuffix(strings.ToLower(filepath.Base(path)), ".tmp")
	if tmp && sqliteSide(base) {
		for i := 0; i < 20 && err != nil && !os.IsNotExist(err); i++ {
			time.Sleep(25 * time.Millisecond)
			f, err = os.Open(path)
		}
	}
	return f, err
}

// copyFile copies src to dst and fsyncs dst; it returns the SHA-256 of the bytes copied.
func copyFile(src, dst string) (string, error) {
	in, err := openSource(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), in); err != nil {
		out.Close()
		return "", err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), out.Close()
}

// Snapshot is a self-contained copy of a SQLite database, its WAL already folded in.
type Snapshot struct {
	Path string
	// Sources holds the SHA-256 of each source file copied: the database, and its -wal or -journal if present.
	Sources map[string]string
	// keep is what the live database held that a change must conserve; Session.Snapshot fills it.
	keep *conserved
}

// SnapshotDatabase makes a consistent copy of srcDB at dstPath. The database and its -wal (and a hot -journal) are
// copied together, never the main file alone; SQLite then reads the copies and VACUUM INTO writes one file. Qt's
// files are only read. A change during the copy fails with ErrSourceChanged: take the lock first so nobody writes.
func SnapshotDatabase(srcDB, dstPath string) (*Snapshot, error) {
	return snapshotDatabase(srcDB, dstPath, "")
}

// A nonempty workDir belongs to the caller, which removes it after the
// operation. Otherwise keep scratch beside the destination for this call.
func snapshotDatabase(srcDB, dstPath, workDir string) (*Snapshot, error) {
	if !exists(srcDB) {
		return nil, fmt.Errorf("storage: %s is not a regular file", srcDB)
	}
	if exists(dstPath) {
		return nil, fmt.Errorf("storage: %s already exists", dstPath)
	}
	parent := workDir
	if parent == "" {
		parent = filepath.Dir(dstPath)
	}
	work, err := os.MkdirTemp(parent, ".snapshot-")
	if err != nil {
		return nil, err
	}
	if workDir == "" {
		defer os.RemoveAll(work)
	}

	names := []string{"", "-wal", "-journal"}
	before := map[string]fileStamp{}
	for _, s := range names {
		before[s] = stamp(srcDB + s)
	}
	snap := &Snapshot{Path: dstPath, Sources: map[string]string{}}
	copyDB := filepath.Join(work, "db.sqlite")
	for _, s := range names {
		if !before[s].exists {
			continue
		}
		sum, err := copyFile(srcDB+s, copyDB+s)
		if err != nil {
			return nil, err
		}
		snap.Sources[filepath.Base(srcDB)+s] = sum
	}
	for _, s := range names {
		if stamp(srcDB+s) != before[s] {
			return nil, ErrSourceChanged
		}
	}

	if err := finishSnapshot(srcDB, copyDB, dstPath); err != nil {
		return nil, err
	}
	return snap, nil
}

// Only open the private working copy, with any WAL or hot journal beside it.
func finishSnapshot(srcDB, copyDB, dstPath string) error {
	db, err := openSQLite(copyDB)
	if err != nil {
		return err
	}
	// VACUUM INTO accepts an empty file. Reserve it exclusively with the
	// same private mode as the other backup entries. SQLite's default
	// creation mode can otherwise expose the snapshot to other users.
	if err := writeSynced(dstPath, nil); err != nil {
		db.Close()
		return err
	}
	_, err = db.Exec("VACUUM INTO ?", dstPath)
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dstPath)
		return fmt.Errorf("storage: snapshot of %s: %w", srcDB, err)
	}
	return syncFile(dstPath)
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// fileSHA256 hashes a file.
func fileSHA256(path string) (string, error) {
	f, err := openSource(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
