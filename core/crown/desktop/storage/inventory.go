package storage

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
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
