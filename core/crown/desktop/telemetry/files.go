package telemetry

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Files keeps the client's files of telemetry: the core's state blob and the ledger of Удалённые изменения. Load
// answers fs.ErrNotExist for a file never written; any other error means the file is there but unreadable, and
// nothing is written over it.
type Files interface {
	Load(name string) ([]byte, error)
	Save(name string, data []byte) error
}

const (
	// StateFile is the core's blob (CrownTelemetryExportState).
	StateFile = "telemetry.state"
	// LedgerFile is the client's ledger of remote changes.
	LedgerFile = "telemetry-remote.json"
	// maxStateBytes: a blob is at most 8 MiB (telemetry.proto); a bigger file is not one.
	maxStateBytes = 8 << 20
)

// Dir is Files in a folder of the data directory.
type Dir string

func (d Dir) Load(name string) ([]byte, error) {
	path := filepath.Join(string(d), name)
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxStateBytes {
		return nil, errTooLarge
	}
	return os.ReadFile(path)
}

// Save writes a temporary file and renames it over the old one: a crash leaves the old file or the new one.
func (d Dir) Save(name string, data []byte) error {
	if err := os.MkdirAll(string(d), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(string(d), name+".*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(string(d), name)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

var errTooLarge = errors.New("telemetry: the stored file is larger than a state")

func notExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }
