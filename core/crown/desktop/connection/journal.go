package connection

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// Settings is a flat view of the system proxy settings an adapter owns. A key that is absent was unset.
type Settings map[string]string

func (s Settings) clone() Settings {
	out := make(Settings, len(s))
	for k, v := range s {
		out[k] = v
	}
	return out
}

// ProxyRecord is what Apply changed: the user's values before and ours after, key by key.
type ProxyRecord struct {
	Before  Settings `json:"before"`
	Applied Settings `json:"applied"`
}

// Record is the durable state of the connection. It is written before every change to the system and removed once
// everything is undone, so a crash of the process at any point leaves enough to recover on the next start.
type Record struct {
	Version    int          `json:"version"`
	Generation uint64       `json:"generation"`
	Mode       Mode         `json:"mode"`
	Proxy      *ProxyRecord `json:"proxy,omitempty"`
	// GuardArmed: the guard disarms itself once our stdin closes, so this only explains a recovery.
	GuardArmed bool `json:"guard_armed,omitempty"`
	// CoreStarted: a TUN may be left behind by a core that died with us.
	CoreStarted bool `json:"core_started,omitempty"`
}

const recordVersion = 1

// Journal stores one Record. It is never shared between processes of different users.
type Journal interface {
	Load() (*Record, error)
	Save(*Record) error
	Clear() error
}

// FileJournal keeps the record in one file, replaced atomically.
type FileJournal struct {
	Path string
	mu   sync.Mutex
}

func (j *FileJournal) Load() (*Record, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	data, err := os.ReadFile(j.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, fmt.Errorf("connection journal is damaged: %w", err)
	}
	if record.Version != recordVersion {
		return nil, fmt.Errorf("connection journal version %d is unknown", record.Version)
	}
	return &record, nil
}

func (j *FileJournal) Save(record *Record) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	copy := *record
	copy.Version = recordVersion
	data, err := json.Marshal(&copy)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(j.Path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(j.Path), ".connection-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, j.Path)
}

func (j *FileJournal) Clear() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	err := os.Remove(j.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// MemoryJournal is for tests and for a headless run without a data folder.
type MemoryJournal struct {
	mu     sync.Mutex
	record *Record
	// FailSave makes the next Save fail, once.
	FailSave error
}

func (j *MemoryJournal) Load() (*Record, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.record == nil {
		return nil, nil
	}
	copy := *j.record
	return &copy, nil
}

func (j *MemoryJournal) Save(record *Record) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.FailSave; err != nil {
		j.FailSave = nil
		return err
	}
	copy := *record
	copy.Version = recordVersion
	if record.Proxy != nil {
		copy.Proxy = &ProxyRecord{Before: record.Proxy.Before.clone(), Applied: record.Proxy.Applied.clone()}
	}
	j.record = &copy
	return nil
}

func (j *MemoryJournal) Clear() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.record = nil
	return nil
}
