package routing

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"ThroneCore/crown/selector/experience"
)

// MemoryPath is where Опыт is kept in the data directory, apart from the settings: a backup does not carry it to
// another device and its networks (Qt AutoMemory::StoragePath).
const MemoryPath = "crown/auto-memory.json"

// MemoryKeeper keeps the core's Опыт (ADR 0014) on disk by revision: the core may run as a system service and never
// writes the user's files. Опыт stays local and is off when the user turns it off. Not safe for concurrent use: the
// coordinator owns it.
type MemoryKeeper struct {
	path    string
	enabled bool
	// revision is the core's revision the file holds; 0 asks the core for everything (a restarted core counts anew).
	revision int64
}

// NewMemoryKeeper keeps Опыт under dataDir. enabled is the user's switch («Авто» учится), on by default.
func NewMemoryKeeper(dataDir string, enabled bool) *MemoryKeeper {
	return &MemoryKeeper{path: filepath.Join(dataDir, filepath.FromSlash(MemoryPath)), enabled: enabled}
}

// Enabled is the switch.
func (k *MemoryKeeper) Enabled() bool { return k.enabled }

// SetEnabled moves the switch; it takes effect with the next connection. Turning it off keeps nothing more and gives
// the core no memory; the file is left as it is.
func (k *MemoryKeeper) SetEnabled(on bool) { k.enabled = on }

// Revision is the revision to ask the core for (CrownQueryAutoMemory): only what is newer is sent.
func (k *MemoryKeeper) Revision() int64 { return k.revision }

// ForStart is the switch and the kept memory for a Start (CrownPrepareStart auto_memory); none while off.
func (k *MemoryKeeper) ForStart() (enabled bool, memory []byte) {
	// A new core starts counting from 1: the next query asks for everything.
	k.revision = 0
	if !k.enabled {
		return false, nil
	}
	data, err := readMemory(k.path)
	if err != nil {
		return true, nil
	}
	return true, data
}

// Keep writes what the core answered when it is newer than what the file holds. An empty blob writes nothing: a core
// that knows nothing must not replace what an earlier one learned. While off nothing is kept.
func (k *MemoryKeeper) Keep(memory []byte, revision int64) (bool, error) {
	if !k.enabled || len(memory) == 0 || revision <= k.revision {
		return false, nil
	}
	if len(memory) > experience.MaxStored {
		return false, errors.New("routing: memory too large")
	}
	if err := writeAtomically(k.path, memory); err != nil {
		return false, err
	}
	k.revision = revision
	return true, nil
}

func readMemory(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(experience.MaxStored) {
		return nil, fmt.Errorf("routing: %s is not a memory file", filepath.Base(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, int64(experience.MaxStored)+1))
}

func writeAtomically(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		_ = os.Remove(name)
	}
	return err
}
