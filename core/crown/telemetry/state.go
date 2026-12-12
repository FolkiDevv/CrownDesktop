package telemetry

import (
	"bytes"
	"encoding/json"
	"errors"
	"sync"
)

// The state blob (PR #63: the core writes no file of telemetry). Everything lasting — the queue, seq, the counters,
// on_since, and the state other packages keep (sending, remote changes, the journal) — goes into one blob of named
// sections, which the client stores and gives back to the next core process (CrownTelemetryExportState,
// CrownTelemetryRestoreState).

const (
	// MaxStateBytes caps the blob.
	MaxStateBytes = 8 << 20
	// stateFormat is the version of the blob's format; a blob of another version is refused.
	stateFormat = 1
	// The sections of this package.
	switchSection    = "switch"
	queueSectionName = "queue"
)

// stateMagic starts every blob: a file that is not one is refused before it is parsed.
var stateMagic = []byte("crown-telemetry-state\n")

var (
	errBadState      = errors.New("telemetry: the stored state is broken or foreign, telemetry starts with an empty one")
	errRestoreClosed = errors.New("telemetry: the state is restored once, before the first SetDevice and the first event")
	errStateTooBig   = errors.New("telemetry: the state is over 8 MiB")
)

// A Section is the lasting state of another package in the blob. Save gives its JSON (nil for none); Load takes it
// back from a stored blob, or nil to start empty, and returns an error for a value it cannot take. Load(nil) must
// not fail.
type Section struct {
	Save func() (json.RawMessage, error)
	Load func(json.RawMessage) error
}

var (
	sectionsAccess sync.Mutex
	sections       = map[string]Section{}
)

// RegisterSection adds the section name to the blob; call it from an init function, before the client restores the
// state. A name repeats or takes one of this package's: it panics.
func RegisterSection(name string, section Section) {
	sectionsAccess.Lock()
	defer sectionsAccess.Unlock()
	if _, taken := sections[name]; taken || name == switchSection || name == queueSectionName || name == "" {
		panic("telemetry: section " + name + " is registered twice")
	}
	sections[name] = section
}

// AddSection adds the section name to the blob of t only, next to the registered ones: a sender of its own (its tests)
// keeps its state in its own Telemetry this way. A name that is taken panics, as in RegisterSection.
func (t *Telemetry) AddSection(name string, section Section) {
	sectionsAccess.Lock()
	defer sectionsAccess.Unlock()
	_, global := sections[name]
	_, own := t.sections[name]
	if global || own || name == switchSection || name == queueSectionName || name == "" {
		panic("telemetry: section " + name + " is registered twice")
	}
	if t.sections == nil {
		t.sections = map[string]Section{}
	}
	t.sections[name] = section
}

// registeredSections are the sections of every Telemetry and those of t alone.
func (t *Telemetry) registeredSections() map[string]Section {
	sectionsAccess.Lock()
	defer sectionsAccess.Unlock()
	out := make(map[string]Section, len(sections)+len(t.sections))
	for name, section := range sections {
		out[name] = section
	}
	for name, section := range t.sections {
		out[name] = section
	}
	return out
}

// blob is the JSON after stateMagic.
type blob struct {
	Format   int                        `json:"format"`
	Sections map[string]json.RawMessage `json:"sections"`
}

// switchState is the switch's section: whether telemetry is on, since when, and the identity pairs it keeps (they
// stay after the last own subscription is gone, for the farewell send of #100).
type switchState struct {
	Enabled bool       `json:"enabled"`
	OnSince int64      `json:"on_since"`
	Pairs   []Identity `json:"pairs"`
}

func encodeBlob(parts map[string]json.RawMessage) ([]byte, error) {
	data, err := json.Marshal(blob{Format: stateFormat, Sections: parts})
	if err != nil {
		return nil, err
	}
	out := append(append([]byte(nil), stateMagic...), data...)
	if len(out) > MaxStateBytes {
		return nil, errStateTooBig
	}
	return out, nil
}

func decodeBlob(data []byte) (map[string]json.RawMessage, error) {
	if len(data) > MaxStateBytes || !bytes.HasPrefix(data, stateMagic) {
		return nil, errBadState
	}
	decoder := json.NewDecoder(bytes.NewReader(data[len(stateMagic):]))
	decoder.DisallowUnknownFields()
	var parsed blob
	if err := decoder.Decode(&parsed); err != nil || decoder.More() || parsed.Format != stateFormat {
		return nil, errBadState
	}
	return parsed.Sections, nil
}

// decodeSection reads one of this package's sections strictly; a missing one is the empty value.
func decodeSection(raw json.RawMessage, into any) error {
	if len(raw) == 0 {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return errBadState
	}
	return nil
}
