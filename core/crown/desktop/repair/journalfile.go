package repair

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// JournalFileName is the journal's file next to crown.json in the data directory, as the Qt client names it
// (src/crown/repair/RepairJournal.cpp, JournalFile::FileName).
const JournalFileName = "repair-journal.json"

// journalFileVersion is the format: {"version": 1, "changes": [{id, step, kind, keep_if, setting, before, after,
// at_ms}]}. A newer format is left alone: its records are not this build's to drop.
const journalFileVersion = 1

// Record is one change in effect: the setting the client wrote, with its values before and after.
type Record struct {
	ID      string `json:"id"`
	Step    string `json:"step"`
	Kind    string `json:"kind"`
	KeepIf  string `json:"keep_if"`
	Setting string `json:"setting"`
	Before  string `json:"before"`
	After   string `json:"after"`
	AtMs    int64  `json:"at_ms"`
}

// ErrJournalUnreadable: the file is there but cannot be read now (held by another process, a newer format). Nothing
// is written over it, and no change that needs a record may be made.
var ErrJournalUnreadable = errors.New("repair journal: file cannot be read")

// JournalFile is the journal on disk. Every journal of the process writes into the same one; it is safe for
// concurrent use. Each change rewrites the whole file through a temporary file and a rename, so a crash leaves the old
// file or the new one, never half of it.
type JournalFile struct {
	path string

	mu      sync.Mutex
	loaded  bool
	records []Record
	// dirty: a removal whose write failed, written again with every later use.
	dirty bool
	// pending: removals asked for while the file could not be read.
	pending map[string]bool
	// Warn gets the file's problems (set aside, newer format); nil drops them.
	Warn func(string)
}

// OpenJournalFile returns the journal file at path; nothing is read yet.
func OpenJournalFile(path string) *JournalFile {
	return &JournalFile{path: path, pending: map[string]bool{}}
}

// JournalFileIn returns the journal file of the data directory dir.
func JournalFileIn(dir string) *JournalFile {
	return OpenJournalFile(filepath.Join(dir, JournalFileName))
}

// Path is where the file lives.
func (f *JournalFile) Path() string { return f.path }

func (f *JournalFile) warn(format string, args ...any) {
	if f.Warn != nil {
		f.Warn(fmt.Sprintf(format, args...))
	}
}

type journalDoc struct {
	Version int             `json:"version"`
	Changes json.RawMessage `json:"changes"`
}

// recordFromJSON reads one record as the Qt client does: id and setting must be there, before and after must be
// strings; anything else is skipped.
func recordFromJSON(raw json.RawMessage) (Record, bool) {
	var probe struct {
		ID      string  `json:"id"`
		Step    string  `json:"step"`
		Kind    string  `json:"kind"`
		KeepIf  string  `json:"keep_if"`
		Setting string  `json:"setting"`
		Before  *string `json:"before"`
		After   *string `json:"after"`
		AtMs    float64 `json:"at_ms"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return Record{}, false
	}
	if probe.ID == "" || probe.Setting == "" || probe.Before == nil || probe.After == nil {
		return Record{}, false
	}
	return Record{ID: probe.ID, Step: probe.Step, Kind: probe.Kind, KeepIf: probe.KeepIf, Setting: probe.Setting,
		Before: *probe.Before, After: *probe.After, AtMs: int64(probe.AtMs)}, true
}

func (f *JournalFile) loadLocked() bool {
	if f.loaded {
		if f.dirty && f.saveLocked() == nil {
			f.dirty = false
		}
		return true
	}
	data, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		f.loaded = true
		clear(f.pending)
		return true
	}
	if err != nil {
		f.warn("repair journal: cannot read %s: %v", f.path, err)
		return false
	}
	var doc journalDoc
	err = json.Unmarshal(data, &doc)
	if err == nil && doc.Version > journalFileVersion {
		f.warn("repair journal: newer format, left alone: %s", f.path)
		return false
	}
	var changes []json.RawMessage
	if err == nil && doc.Changes != nil {
		err = json.Unmarshal(doc.Changes, &changes)
	}
	if err != nil || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		// Kept aside for a look, never read again: the next change writes a good file.
		aside := f.path + ".damaged"
		_ = os.Remove(aside)
		_ = os.Rename(f.path, aside)
		f.warn("repair journal: set aside damaged %s", f.path)
		f.loaded = true
		return true
	}
	for _, raw := range changes {
		if r, ok := recordFromJSON(raw); ok {
			f.records = append(f.records, r)
		} else {
			f.warn("repair journal: skipping an unreadable change in %s", f.path)
		}
	}
	f.loaded = true
	if len(f.pending) > 0 {
		before := len(f.records)
		f.records = dropRecords(f.records, func(r Record) bool { return f.pending[r.ID] })
		clear(f.pending)
		if len(f.records) != before && f.saveLocked() != nil {
			f.dirty = true
		}
	}
	return true
}

func dropRecords(records []Record, drop func(Record) bool) []Record {
	out := records[:0:0]
	for _, r := range records {
		if !drop(r) {
			out = append(out, r)
		}
	}
	return out
}

// marshalJournal writes the file as Qt's QJsonDocument::Indented does: four spaces, keys in this order.
func marshalJournal(records []Record) ([]byte, error) {
	doc := struct {
		Changes []Record `json:"changes"`
		Version int      `json:"version"`
	}{records, journalFileVersion}
	data, err := json.MarshalIndent(doc, "", "    ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func (f *JournalFile) saveLocked() error {
	if len(f.records) == 0 {
		// Nothing in effect: no file, so a healthy data directory has none.
		if err := os.Remove(f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			f.warn("repair journal: cannot remove %s: %v", f.path, err)
			return err
		}
		return nil
	}
	data, err := marshalJournal(f.records)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.path), JournalFileName+".*.tmp")
	if err != nil {
		f.warn("repair journal: cannot write %s: %v", f.path, err)
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(name)
		f.warn("repair journal: cannot write %s: %v", f.path, err)
		return err
	}
	if err := os.Rename(name, f.path); err != nil {
		_ = os.Remove(name)
		f.warn("repair journal: cannot save %s: %v", f.path, err)
		return err
	}
	return nil
}

// Records returns the changes in effect, oldest first. A missing file has none; a damaged one is set aside (renamed
// with a ".damaged" suffix) and counts as empty; an unreadable one is ErrJournalUnreadable.
func (f *JournalFile) Records() ([]Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.loadLocked() {
		return nil, ErrJournalUnreadable
	}
	return append([]Record(nil), f.records...), nil
}

// Add writes the file with r added. On an error the change must not be applied: it could not be put back after a
// crash.
func (f *JournalFile) Add(r Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.loadLocked() {
		return ErrJournalUnreadable
	}
	f.records = append(f.records, r)
	if err := f.saveLocked(); err != nil {
		f.records = f.records[:len(f.records)-1]
		return err
	}
	f.dirty = false
	return nil
}

// Remove writes the file without the record id; nil when it is gone from disk (also when there was none). On an
// error the removal is kept and written with a later use of the file.
func (f *JournalFile) Remove(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.loadLocked() {
		f.pending[id] = true
		return ErrJournalUnreadable
	}
	before := len(f.records)
	f.records = dropRecords(f.records, func(r Record) bool { return r.ID == id })
	if len(f.records) == before {
		return nil
	}
	if err := f.saveLocked(); err != nil {
		// Still on disk: a kept change would be put back at the next start. Written again with every later use.
		f.dirty = true
		return err
	}
	f.dirty = false
	return nil
}
