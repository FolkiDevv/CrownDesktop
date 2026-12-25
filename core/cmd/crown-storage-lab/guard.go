package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// The lab only touches data it made itself: a scratch directory that did not exist before `init`, marked with a
// nonce, and copies of the synthetic fixtures inside it that carry the same nonce.
const (
	scratchMarker = "crown-storage-lab.json"
	appdataMarker = "CROWN-STORAGE-LAB"
	markerKind    = "crown-storage-lab/v1"
	// A scratch directory older than this is not fresh any more: make a new one for the next run.
	maxScratchAge = 24 * time.Hour
)

var errRefused = errors.New("refused: not a fresh disposable lab directory")

type marker struct {
	Kind    string `json:"kind"`
	Nonce   string `json:"nonce"`
	Created int64  `json:"created"`
}

// initScratch creates scratch (which must not exist yet) and copies each fixture case from input into it.
func initScratch(scratch, input string, cases []string, now time.Time) error {
	scratch, err := filepath.Abs(scratch)
	if err != nil {
		return err
	}
	if len(cases) == 0 {
		return errors.New("no cases")
	}
	// Mkdir, not MkdirAll: an existing directory, even an empty one, is refused.
	if err := os.Mkdir(scratch, 0o700); err != nil {
		return fmt.Errorf("%w: %v", errRefused, err)
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	m := marker{Kind: markerKind, Nonce: hex.EncodeToString(buf), Created: now.Unix()}
	data, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(scratch, scratchMarker), data, 0o600); err != nil {
		return err
	}
	for _, c := range cases {
		if !validName(c) {
			return fmt.Errorf("bad case name %q", c)
		}
		src := filepath.Join(input, c)
		if info, err := os.Lstat(filepath.Join(src, "config")); err != nil || !info.IsDir() {
			return fmt.Errorf("fixture %s has no config directory", c)
		}
		dst := filepath.Join(scratch, c)
		if err := copyTree(src, dst); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dst, appdataMarker), []byte(m.Nonce), 0o600); err != nil {
			return err
		}
		// A synthetic device identity, so the run can show it survives: fixtures.py writes none.
		hwid := filepath.Join(dst, "config", "hwid")
		if _, err := os.Lstat(hwid); errors.Is(err, fs.ErrNotExist) {
			id := make([]byte, 16)
			rand.Read(id)
			if err := os.WriteFile(hwid, []byte(hex.EncodeToString(id)), 0o600); err != nil {
				return err
			}
		}
	}
	return nil
}

func validName(s string) bool {
	if s == "" || len(s) > 40 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// copyTree copies regular files and directories only; any link or special file in a fixture is refused.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o700)
		case d.Type().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(target, data, 0o600)
		default:
			return fmt.Errorf("fixture entry %s is not a regular file", rel)
		}
	})
}

// labConfig checks that appdata is a marked case inside a fresh marked scratch directory and returns its config
// directory. Nothing is opened for writing before this passes.
func labConfig(appdata string, now time.Time) (string, error) {
	abs, err := filepath.Abs(appdata)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	real, err := filepath.EvalSymlinks(abs)
	if err != nil || !samePath(real, abs) {
		return "", fmt.Errorf("%w: %s goes through a link", errRefused, appdata)
	}
	scratch := filepath.Dir(abs)
	var m marker
	data, err := os.ReadFile(filepath.Join(scratch, scratchMarker))
	if err != nil || json.Unmarshal(data, &m) != nil || m.Kind != markerKind || len(m.Nonce) != 32 {
		return "", fmt.Errorf("%w: no scratch marker beside %s", errRefused, appdata)
	}
	created := time.Unix(m.Created, 0)
	if now.Sub(created) > maxScratchAge || created.After(now.Add(time.Minute)) {
		return "", fmt.Errorf("%w: the scratch directory is not fresh", errRefused)
	}
	own, err := os.ReadFile(filepath.Join(abs, appdataMarker))
	if err != nil || string(own) != m.Nonce {
		return "", fmt.Errorf("%w: %s is not marked by this scratch directory", errRefused, appdata)
	}
	config := filepath.Join(abs, "config")
	info, err := os.Lstat(config)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: %s has no config directory", errRefused, appdata)
	}
	return config, nil
}

// insideScratch checks a work or output path stays in the scratch directory of appdata.
func insideScratch(appdata, path string) error {
	a, _ := filepath.Abs(appdata)
	p, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(filepath.Dir(a), p)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return fmt.Errorf("%w: %s is outside the scratch directory", errRefused, path)
	}
	// The config directory itself is Qt's: lab files never go there.
	if r, err := filepath.Rel(filepath.Join(a, "config"), p); err == nil && !strings.HasPrefix(r, "..") {
		return fmt.Errorf("%w: %s is inside the config directory", errRefused, path)
	}
	return nil
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
