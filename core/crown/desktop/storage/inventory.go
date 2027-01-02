package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Class says what an entry of the config directory is for a transfer between clients.
type Class string

const (
	// ClassPortable moves with a user export: profiles, routes, portable settings, icons.
	ClassPortable Class = "portable"
	// ClassDevice belongs to this device: identity, local ports and secrets, queues. It stays in the reversal backup
	// and is never exported or replayed from a test copy.
	ClassDevice Class = "device"
	// ClassCache can be rebuilt: logs, statistics caches, auto-select memory.
	ClassCache Class = "cache"
	// ClassControl is the lock and SQLite side files, never copied on their own.
	ClassControl Class = "control"
	// ClassUnknown is not known to this version: preserved as it is.
	ClassUnknown Class = "unknown"
)

// Entry is one known or unknown item of the config directory.
type Entry struct {
	Path  string // slash-separated, relative to the config directory
	Class Class
	Kind  string // "database", "json", "ini", "dir", "file"
	Size  int64
	Dir   bool
}

// Inventory lists the config directory without opening any file for writing.
type Inventory struct {
	ConfigDir string
	Entries   []Entry
}

// Find returns the entry at path.
func (inv Inventory) Find(path string) (Entry, bool) {
	for _, e := range inv.Entries {
		if e.Path == path {
			return e, true
		}
	}
	return Entry{}, false
}

// Size is the total size of the entries of a class ("" for all).
func (inv Inventory) Size(class Class) int64 {
	var n int64
	for _, e := range inv.Entries {
		if class == "" || e.Class == class {
			n += e.Size
		}
	}
	return n
}

// known maps the top-level names of Qt's config directory to their class and kind. Directories hold their class for
// everything inside.
var known = map[string][2]string{
	"crown.db":                {string(ClassPortable), "database"},
	"throne_stats.db":         {string(ClassDevice), "database"},
	"crown.json":              {string(ClassPortable), "json"},
	"runner.ini":              {string(ClassDevice), "ini"},
	"hwid":                    {string(ClassDevice), "file"},
	"repair-journal.json":     {string(ClassDevice), "json"},
	"icons":                   {string(ClassPortable), "dir"},
	"tailscale":               {string(ClassDevice), "dir"},
	"logs":                    {string(ClassCache), "dir"},
	LockFileName:              {string(ClassControl), "file"},
	".install-dir-unwritable": {string(ClassDevice), "file"},
}

// knownCrown classifies crown/<name>.
var knownCrown = map[string][2]string{
	"auto-memory.json": {string(ClassCache), "json"},
	"telemetry":        {string(ClassDevice), "dir"},
	journalDirName:     {string(ClassControl), "dir"},
	returnDirName:      {string(ClassDevice), "dir"},
}

var sqliteSideSuffixes = []string{"-wal", "-shm", "-journal"}

func sqliteSide(name string) bool {
	for _, suffix := range sqliteSideSuffixes {
		if base, ok := strings.CutSuffix(name, suffix); ok && known[base][1] == "database" {
			return true
		}
	}
	return false
}

// Windows may briefly expose CROWN.DB-SHM.tmp after SQLite closes.
// Only a scratch file that has actually vanished is dispensable. Preserve
// any file that still exists, even if its name looks temporary.
func vanishedSQLiteTemp(name string, err error) bool {
	base, tmp := strings.CutSuffix(strings.ToLower(name), ".tmp")
	return tmp && sqliteSide(base) && os.IsNotExist(err)
}

// TakeInventory walks configDir read-only. Symbolic links are listed, never followed.
func TakeInventory(configDir string) (Inventory, error) {
	inv := Inventory{ConfigDir: configDir}
	err := filepath.WalkDir(configDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == configDir {
			return nil
		}
		rel, _ := filepath.Rel(configDir, path)
		rel = filepath.ToSlash(rel)
		e := Entry{Path: rel, Dir: d.IsDir()}
		info, ierr := d.Info()
		if ierr == nil && !d.IsDir() {
			e.Size = info.Size()
		}
		e.Class, e.Kind = classify(rel, d)
		if d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			e.Kind = "link"
		}
		inv.Entries = append(inv.Entries, e)
		return nil
	})
	sort.Slice(inv.Entries, func(i, j int) bool { return inv.Entries[i].Path < inv.Entries[j].Path })
	return inv, err
}

func classify(rel string, d fs.DirEntry) (Class, string) {
	parts := strings.Split(rel, "/")
	kind := "file"
	if d.IsDir() {
		kind = "dir"
	}
	if parts[0] == "crown" {
		if len(parts) == 1 {
			return ClassPortable, "dir"
		}
		if k, ok := knownCrown[parts[1]]; ok {
			if len(parts) > 2 {
				return Class(k[0]), kind
			}
			return Class(k[0]), k[1]
		}
		return ClassUnknown, kind
	}
	if k, ok := known[parts[0]]; ok {
		if len(parts) > 1 {
			return Class(k[0]), kind
		}
		return Class(k[0]), k[1]
	}
	if len(parts) == 1 {
		name := parts[0]
		if runtime.GOOS == "windows" {
			name = strings.ToLower(name)
		}
		if sqliteSide(name) {
			return ClassControl, "sqlite-side"
		}
		switch filepath.Ext(parts[0]) {
		case ".srs", ".dat":
			return ClassCache, kind
		}
	}
	return ClassUnknown, kind
}

// exists reports whether a regular file is at path.
func exists(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// Reference identifies exactly one Begin result under this config directory.
// Save it independently while the point is trusted. A checksum supplied with
// a backup is not proof of its origin or freshness.
func (rp *ReturnPoint) Reference() string {
	if rp == nil || rp.reference == "" {
		return ""
	}
	data, err := json.MarshalIndent(rp, "", " ")
	if err != nil || returnReference(rp.Dir, data) != rp.reference {
		return ""
	}
	return rp.reference
}

const pointTime = "20060102T150405.000000000Z"

func returnReference(dir string, manifest []byte) string {
	return fmt.Sprintf("%s:%x:%x", filepath.Base(dir), sha256.Sum256([]byte(dir)), sha256.Sum256(manifest))
}

// Pin the directory below the current lock. Check the directory entries as
// well as the opened objects: a session's path alone cannot prove ownership.
func (s *Session) openReturnRoot(dir string) (*os.Root, error) {
	if s == nil || RequireHeld(s.Lock, s.ConfigDir) != nil || s.ConfigDir != s.Lock.ConfigDir() {
		return nil, ErrConflict
	}
	name := filepath.Base(dir)
	stamp, err := time.Parse(pointTime, name)
	if err != nil || stamp.Format(pointTime) != name || filepath.Join(s.ConfigDir, "crown", returnDirName, name) != dir {
		return nil, ErrConflict
	}
	conf, err := os.Lstat(s.ConfigDir)
	if err != nil || conf.Mode().Type() != fs.ModeDir {
		return nil, ErrLinkEscape
	}
	root, err := os.OpenRoot(s.ConfigDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(info, conf) {
		return nil, ErrConflict
	}
	held, err := s.Lock.file.Stat()
	if err != nil || !singleReturnFile(s.Lock.file) {
		return nil, ErrConflict
	}
	lock, err := root.Lstat(LockFileName)
	if err != nil || !lock.Mode().IsRegular() || !os.SameFile(lock, held) {
		return nil, ErrConflict
	}
	var rel string
	for _, part := range []string{"crown", returnDirName, name} {
		rel = filepath.Join(rel, part)
		info, err = root.Lstat(rel)
		if err != nil || info.Mode().Type() != fs.ModeDir {
			return nil, ErrLinkEscape
		}
	}
	point, err := root.OpenRoot(rel)
	if err != nil {
		return nil, err
	}
	got, err := point.Stat(".")
	if err != nil || !os.SameFile(got, info) {
		point.Close()
		return nil, ErrConflict
	}
	return point, nil
}

// Hash the same open, single-link file from which the caller gets bytes.
// Never let SQLite open a path inside the preserved snapshot.
func copyReturnFile(root *os.Root, rel string, dst io.Writer) error {
	return copyPinnedFile(root, rel, dst, nil)
}

func copyPinnedFile(root *os.Root, rel string, dst io.Writer, expected os.FileInfo) error {
	var path string
	parts := strings.Split(rel, "/")
	for _, part := range parts[:len(parts)-1] {
		path = filepath.Join(path, part)
		st, err := root.Lstat(path)
		if err != nil || st.Mode().Type() != fs.ModeDir {
			return ErrLinkEscape
		}
	}
	path = filepath.FromSlash(rel)
	st, err := root.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return ErrLinkEscape
	}
	if rel == "manifest.json" && st.Size() > 16<<20 {
		return ErrConflict
	}
	f, err := root.OpenFile(path, returnReadFlags, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) || !singleReturnFile(f) {
		return ErrLinkEscape
	}
	if expected != nil && (!os.SameFile(expected, opened) || expected.Size() != opened.Size()) {
		return ErrConflict
	}
	n, err := io.Copy(dst, io.LimitReader(f, st.Size()+1))
	if err != nil {
		return err
	}
	after, err := root.Lstat(path)
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(opened, after) ||
		n != st.Size() || n != after.Size() || !st.ModTime().Equal(after.ModTime()) || !singleReturnFile(f) {
		return ErrConflict
	}
	return nil
}

// Check the complete closed inventory, including device files that restore
// will deliberately leave alone. Empty extra directories and sidecars are
// unexpected too. No current SQLite connection or live files are consulted.
func (rp *ReturnPoint) checkCopies(root *os.Root) error {
	dirs := map[string]bool{".": true}
	for rel := range rp.Files {
		if !fs.ValidPath(rel) || checkRelative(rel) != nil || sqliteSide(strings.ToLower(rel)) ||
			strings.HasPrefix(strings.ToLower(rel)+"/", "crown/"+returnDirName+"/") {
			return ErrConflict
		}
		for dir := path.Dir("files/" + rel); !dirs[dir]; dir = path.Dir(dir) {
			dirs[dir] = true
		}
	}
	var seen int
	err := fs.WalkDir(root.FS(), ".", func(name string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if item.Type() == fs.ModeDir && dirs[name] {
			return nil
		}
		if !item.Type().IsRegular() {
			return ErrLinkEscape
		}
		if name == "manifest.json" {
			return nil
		}
		rel, ok := strings.CutPrefix(name, "files/")
		sum, recorded := rp.Files[rel]
		if !ok || !recorded {
			return ErrConflict
		}
		h := sha256.New()
		if err := copyReturnFile(root, name, h); err != nil {
			return err
		}
		if hex.EncodeToString(h.Sum(nil)) != sum {
			return ErrConflict
		}
		seen++
		return nil
	})
	if err != nil {
		return err
	}
	if seen != len(rp.Files) {
		return ErrConflict
	}
	return nil
}

// LoadReturnPoint reopens only the point named by an independently retained
// Reference. There is deliberately no directory scan or latest-point fallback.
func (s *Session) LoadReturnPoint(reference string) (*ReturnPoint, error) {
	if s == nil || len(reference) != len(pointTime)+2+4*sha256.Size {
		return nil, ErrConflict
	}
	name, _, ok := strings.Cut(reference, ":")
	if !ok || len(name) != len(pointTime) || !filepath.IsLocal(name) || filepath.Base(name) != name {
		return nil, ErrConflict
	}
	dir := filepath.Join(s.ConfigDir, "crown", returnDirName, name)
	root, err := s.openReturnRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	const manifest = "manifest.json"
	var raw bytes.Buffer
	if err := copyReturnFile(root, manifest, &raw); err != nil {
		return nil, err
	}
	if returnReference(dir, raw.Bytes()) != reference {
		return nil, ErrConflict
	}
	rp := &ReturnPoint{Dir: dir, reference: reference}
	if json.Unmarshal(raw.Bytes(), rp) != nil || rp.Created <= 0 || rp.Files == nil ||
		!sort.StringsAreSorted(rp.Tables) || rp.Reference() != reference {
		return nil, ErrConflict
	}
	if err := rp.checkCopies(root); err != nil {
		return nil, err
	}
	// An open directory handle survives rename. Reject a switched directory
	// or lock, and check the selected manifest again after the full walk.
	current, err := s.openReturnRoot(dir)
	if err != nil {
		return nil, err
	}
	defer current.Close()
	first, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	last, err := current.Stat(".")
	if err != nil || !os.SameFile(first, last) {
		return nil, ErrConflict
	}
	raw.Reset()
	if err := copyReturnFile(current, manifest, &raw); err != nil {
		return nil, err
	}
	if returnReference(dir, raw.Bytes()) != reference {
		return nil, ErrConflict
	}
	return rp, nil
}

func (s *Session) verifyReturnPoint(rp *ReturnPoint) error {
	loaded, err := s.LoadReturnPoint(rp.Reference())
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(rp, loaded) {
		return ErrConflict
	}
	return nil
}

// Call only after verifyReturnPoint. Check the recorded digest again on
// consumption so a changed file can never provide different restore bytes.
func (s *Session) readReturnFile(rp *ReturnPoint, rel string) ([]byte, error) {
	if rp == nil || rp.reference == "" || checkRelative(rel) != nil || rp.Files[rel] == "" {
		return nil, ErrConflict
	}
	root, err := s.openReturnRoot(rp.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var out bytes.Buffer
	if err := copyReturnFile(root, "files/"+rel, &out); err != nil {
		return nil, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(out.Bytes())) != rp.Files[rel] {
		return nil, ErrConflict
	}
	return out.Bytes(), nil
}
