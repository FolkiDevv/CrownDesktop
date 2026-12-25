package repair

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	shared "ThroneCore/crown/repair"
)

// Entry is one change «Починка» made in a run, with how to put it back (design.md D8: every fix registers its
// rollback). The journal records it before it is applied, keeps it once its check passes, and puts it back when the
// check still fails or the run is stopped.
type Entry struct {
	// Step is the check the change was made for.
	Step shared.Step
	// Kind is the fix shown as «исправлено»; empty for a change that is no fix of its own (the VPN raised for the
	// checks through it).
	Kind shared.Fix
	// KeepIf is the check whose failure puts the change back.
	KeepIf shared.Step
	// Key is the setting the change wrote, when one is known. Changes of one setting form a chain (A → B → C): they
	// are put back newest first, and an older one waits while a newer one of the same setting is not put back.
	Key string
	// Reversible: a restore reverses the change. False for provider content (an updated subscription).
	Reversible bool
	// Retriable: a later run may retry a failed restore. False for a change bound to this run, such as the VPN it
	// started: a retry later could stop a VPN the user started since.
	Retriable bool

	stillOurs func() (bool, error)
	restore   func() error
	// persist: what its record holds, so a kept change whose restore failed is written to the file again.
	persist *Persist

	reversed atomic.Bool

	recordMu   sync.Mutex
	recordID   string
	recordFile *JournalFile
}

// Reversed: the change was put back by a restore that reversed it (not superseded, not provider content).
func (e *Entry) Reversed() bool { return e.reversed.Load() }

// RecordID is the id of its record in the journal file; empty while it has none.
func (e *Entry) RecordID() string {
	e.recordMu.Lock()
	defer e.recordMu.Unlock()
	return e.recordID
}

// Persist is a change on disk: written to the journal file before the change is applied.
type Persist struct {
	Setting, Before, After string
}

// RecordOptions shape one Record call.
type RecordOptions struct {
	// KeepIf: empty is the step itself.
	KeepIf shared.Step
	// StillOurs is the compare of compare-and-set: whether the value the change wrote is still in place. nil: always.
	// An error is no answer: the change is neither restored nor dropped, it stays for a retry.
	StillOurs func() (bool, error)
	// Irreversible marks provider content; NotRetriable a change bound to this run.
	Irreversible bool
	NotRetriable bool
	// Key: empty is Persist's setting, if any.
	Key string
	// Persist is written to the journal file (when the journal has one) before Record returns.
	Persist *Persist
	// RecordID: a record already in the file (recovery): the entry takes it over, nothing is written.
	RecordID string
}

// Journal is what «Починка» changed so far in a run, in order. Safe for concurrent use; restores of one journal run
// one at a time through Atomically.
type Journal struct {
	// OnRestoreFailed: a restore failed; the entry stays (a later rollback tries again), the others go on.
	OnRestoreFailed func(e *Entry, err error)
	// OnSuperseded: the setting was changed since by something else (the user, a later run): dropped without a write.
	OnSuperseded func(e *Entry)
	// Atomically runs one compare-and-set so that no other writer of the settings can come between the compare and
	// the write. nil: the call itself.
	Atomically func(func())

	file *JournalFile
	now  func() time.Time

	mu      sync.Mutex
	entries []*Entry
	failed  map[*Entry]bool
}

// NewJournal returns an empty journal writing its records to file (nil: in memory only).
func NewJournal(file *JournalFile) *Journal {
	return &Journal{file: file, now: time.Now, failed: map[*Entry]bool{}}
}

// ErrNotRecorded: the record could not be written; the change must not be made.
var ErrNotRecorded = errors.New("repair journal: change not recorded")

func newRecordID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// Record records a change about to be made. With opts.Persist and a file the record is on disk when Record returns;
// an error means the change must not be made.
func (j *Journal) Record(step shared.Step, kind shared.Fix, opts RecordOptions, restore func() error) (*Entry, error) {
	e := &Entry{Step: step, Kind: kind, KeepIf: opts.KeepIf, Key: opts.Key, Reversible: !opts.Irreversible,
		Retriable: !opts.NotRetriable, stillOurs: opts.StillOurs, restore: restore}
	if e.KeepIf == "" {
		e.KeepIf = step
	}
	if e.stillOurs == nil {
		e.stillOurs = func() (bool, error) { return true, nil }
	}
	e.persist = opts.Persist
	if e.Key == "" && opts.Persist != nil {
		e.Key = opts.Persist.Setting
	}
	switch {
	case opts.RecordID != "":
		e.recordID, e.recordFile = opts.RecordID, j.file
	case opts.Persist != nil && j.file != nil:
		r := Record{ID: newRecordID(), Step: string(step), Kind: string(kind), KeepIf: string(e.KeepIf),
			Setting: opts.Persist.Setting, Before: opts.Persist.Before, After: opts.Persist.After, AtMs: j.now().UnixMilli()}
		if err := j.file.Add(r); err != nil {
			return nil, errors.Join(ErrNotRecorded, err)
		}
		e.recordID, e.recordFile = r.ID, j.file
	}
	j.mu.Lock()
	j.entries = append(j.entries, e)
	j.mu.Unlock()
	return e, nil
}

// Keep: the fix helped and stays. Its record leaves the file, so a later crash does not put it back; it stays in the
// journal, so a stop of this run still does.
func (j *Journal) Keep(e *Entry) {
	if e != nil {
		dropRecord(e)
	}
}

// Applied returns the changes in effect, oldest first.
func (j *Journal) Applied() []*Entry {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.entries)
}

// Unrestored returns the changes a rollback tried to put back and could not, oldest first.
func (j *Journal) Unrestored() []*Entry {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []*Entry
	for _, e := range j.entries {
		if j.failed[e] {
			out = append(out, e)
		}
	}
	return out
}

// Restore puts e back; true when it was in effect and is back now (or was superseded).
func (j *Journal) Restore(e *Entry) bool {
	j.mu.Lock()
	in := slices.Contains(j.entries, e)
	j.mu.Unlock()
	if !in || !j.run(e) {
		return false
	}
	j.mu.Lock()
	j.entries = slices.DeleteFunc(j.entries, func(x *Entry) bool { return x == e })
	j.mu.Unlock()
	return true
}

// RestoreKeptBy puts back the changes that stay only while step passes.
func (j *Journal) RestoreKeptBy(step shared.Step) []*Entry {
	return j.restoreWhere(func(e *Entry) bool { return e.KeepIf == step })
}

// RestoreAll puts back every change, newest first (the stop).
func (j *Journal) RestoreAll() []*Entry { return j.restoreWhere(func(*Entry) bool { return true }) }

// RetryFailed tries the retriable changes that could not be put back again, newest first.
func (j *Journal) RetryFailed() []*Entry {
	return j.restoreWhere(func(e *Entry) bool { return j.failed[e] && e.Retriable })
}

// TakeRetriable hands over the changes that could not be put back and that a later run may retry; they leave j.
func (j *Journal) TakeRetriable() []*Entry {
	j.mu.Lock()
	defer j.mu.Unlock()
	var taken []*Entry
	for _, e := range j.entries {
		if j.failed[e] && e.Retriable {
			taken = append(taken, e)
		}
	}
	for _, e := range taken {
		delete(j.failed, e)
	}
	j.entries = slices.DeleteFunc(j.entries, func(e *Entry) bool { return slices.Contains(taken, e) })
	return taken
}

// Adopt takes over changes still to be put back, after the ones it holds (they are newer).
func (j *Journal) Adopt(changes []*Entry) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, e := range changes {
		j.entries = append(j.entries, e)
		j.failed[e] = true
	}
}

func (j *Journal) restoreWhere(pick func(*Entry) bool) []*Entry {
	j.mu.Lock()
	var chosen []*Entry
	for _, e := range j.entries {
		if pick(e) {
			chosen = append(chosen, e)
		}
	}
	j.mu.Unlock()
	// Newest first: a later change may stand on an earlier one. A failed restore stops none of the others, but an
	// older change of the same setting waits for it (its compare would see the newer value and drop it as
	// superseded); it is kept as not put back, for a retry.
	blocked := map[string]bool{}
	var restored []*Entry
	for i := len(chosen) - 1; i >= 0; i-- {
		e := chosen[i]
		if e.Key != "" && blocked[e.Key] {
			j.mu.Lock()
			j.failed[e] = true
			j.mu.Unlock()
			continue
		}
		if j.run(e) {
			restored = append(restored, e)
		} else if e.Key != "" {
			blocked[e.Key] = true
		}
	}
	j.mu.Lock()
	j.entries = slices.DeleteFunc(j.entries, func(e *Entry) bool { return slices.Contains(restored, e) })
	j.mu.Unlock()
	return restored
}

// run is one compare-and-set: the value is put back only while it is still the one the change wrote.
func (j *Journal) run(e *Entry) bool {
	var superseded bool
	var err error
	atomically := j.Atomically
	if atomically == nil {
		atomically = func(f func()) { f() }
	}
	atomically(func() {
		ours, cerr := e.stillOurs()
		switch {
		case cerr != nil:
			// No answer is no permission: the value is not written, the change stays.
			err = cerr
		case !ours:
			superseded = true
		default:
			if err = e.restore(); err == nil && e.Reversible {
				e.reversed.Store(true)
			}
		}
	})
	if err != nil {
		j.mu.Lock()
		j.failed[e] = true
		j.mu.Unlock()
		j.rerecord(e)
		if j.OnRestoreFailed != nil {
			j.OnRestoreFailed(e, err)
		}
		return false
	}
	if superseded && j.OnSuperseded != nil {
		j.OnSuperseded(e)
	}
	j.mu.Lock()
	delete(j.failed, e)
	j.mu.Unlock()
	dropRecord(e)
	return true
}

func dropRecord(e *Entry) {
	e.recordMu.Lock()
	id, file := e.recordID, e.recordFile
	e.recordID, e.recordFile = "", nil
	e.recordMu.Unlock()
	// A removal that could not be written stays with the file, which writes it with its next use.
	if id != "" && file != nil {
		_ = file.Remove(id)
	}
}

// rerecord writes a kept change whose restore failed back to the file, so a client closed before the retry puts it
// back at its next start.
func (j *Journal) rerecord(e *Entry) {
	if j.file == nil || e.persist == nil || !e.Reversible {
		return
	}
	e.recordMu.Lock()
	defer e.recordMu.Unlock()
	if e.recordID != "" {
		return
	}
	r := Record{ID: newRecordID(), Step: string(e.Step), Kind: string(e.Kind), KeepIf: string(e.KeepIf),
		Setting: e.persist.Setting, Before: e.persist.Before, After: e.persist.After, AtMs: j.now().UnixMilli()}
	if j.file.Add(r) == nil {
		e.recordID, e.recordFile = r.ID, j.file
	}
}
