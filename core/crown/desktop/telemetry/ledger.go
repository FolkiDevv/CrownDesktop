package telemetry

import (
	"encoding/json"
	"maps"
	"sort"
	"sync"

	"ThroneCore/crown/telemetry/sender"
)

// Steps of a change in the ledger.
const (
	stepSettings = "settings"
	// stepStarted marks a step begun and not ended: after a crash it is not run again.
	stepStarted = "started"
)

// entry is what the client did with one change. It is written before each step and after it, so a restart neither
// applies a step twice nor loses the result of one that ended.
type entry struct {
	At int64 `json:"at"`
	// Steps: settings and each action, the result of each that ended, stepStarted for one that began.
	Steps     map[string]string `json:"steps"`
	Unapplied []string          `json:"unapplied,omitempty"`
	Reloaded  bool              `json:"reloaded,omitempty"`
	LogID     string            `json:"log_id,omitempty"`
	// Answer is the result once every step ended; sent again while the core offers the change.
	Answer *sender.RemoteResult `json:"answer,omitempty"`
}

// maxLedger bounds the client ledger independently of the core history.
const maxLedger = 200

// ledger is the client's record of the changes it applies, kept in Files.
type ledger struct {
	mu      sync.Mutex
	files   Files
	entries map[string]*entry
}

func loadLedger(files Files) (*ledger, error) {
	l := &ledger{files: files, entries: map[string]*entry{}}
	data, err := files.Load(LedgerFile)
	if notExist(err) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &l.entries); err != nil || l.entries == nil {
		// A broken ledger: keep nothing of it rather than guess. The core's last_n still stops a replay.
		l.entries = map[string]*entry{}
	}
	for id, e := range l.entries {
		if e == nil || e.Steps == nil {
			delete(l.entries, id)
		}
	}
	return l, nil
}

// get gives a copy of the entry of id.
func (l *ledger) get(id string) (entry, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[id]
	if !ok {
		return entry{}, false
	}
	return clone(*e), true
}

// Publish both the new entry and any evictions only after the write succeeds.
// Stored entries are immutable: get and put clone the entry being changed.
func (l *ledger) put(id string, e entry) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := maps.Clone(l.entries)
	c := clone(e)
	next[id] = &c
	if len(next) > maxLedger {
		ids := make([]string, 0, len(next)-1)
		for k := range next {
			if k != id {
				ids = append(ids, k)
			}
		}
		sort.Slice(ids, func(i, j int) bool { return next[ids[i]].At > next[ids[j]].At })
		for _, k := range ids[maxLedger-1:] {
			delete(next, k)
		}
	}
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := l.files.Save(LedgerFile, data); err != nil {
		return err
	}
	l.entries = next
	return nil
}

func clone(e entry) entry {
	c := e
	c.Steps = make(map[string]string, len(e.Steps))
	for k, v := range e.Steps {
		c.Steps[k] = v
	}
	c.Unapplied = append([]string(nil), e.Unapplied...)
	if e.Answer != nil {
		a := *e.Answer
		a.Reasons = append([]string(nil), a.Reasons...)
		a.Skipped = append([]string(nil), a.Skipped...)
		c.Answer = &a
	}
	return c
}
