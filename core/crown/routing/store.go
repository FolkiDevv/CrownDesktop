package routing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"ThroneCore/crown/checkconfig"
)

const (
	// SourceURL is this very file on the main branch, so the list can change without a release. Until the branch
	// exists the download gets 404 and the bundled copy stays in effect.
	SourceURL = "https://raw.githubusercontent.com/FolkiDevv/CrownDesktop/main/core/crown/routing/services.json"
	// MaxDownloadSize bounds the download: the real file is a few kilobytes.
	MaxDownloadSize = 256 << 10
	// RefreshTimeout bounds one download, from the request to the last byte.
	RefreshTimeout = 30 * time.Second
	// RefreshInterval is how often Run downloads while the core runs.
	RefreshInterval = 12 * time.Hour

	storedDir  = "crown"
	storedFile = "routing-services.json"
)

// Store is where the list in effect comes from: the bundled copy and the last valid download, kept in
// <data dir>/crown/routing-services.json, which wins only when its version is newer than the bundled one. A damaged
// or invalid download is refused and the previous copy stays. Unlike checkconfig.Store, a valid download replaces the
// stored copy whatever its version: the file on main is the one source, so reverting it, or a release with a newer
// bundled list, undoes a bad list published once with a huge version.
type Store struct {
	path string
	// URL is where Refresh downloads from; SourceURL by default.
	URL string
	// Dialer returns how the next download reaches the network: nil dials directly. It is asked on every Refresh, so
	// the download follows the box being started or stopped.
	Dialer func() checkconfig.DialFunc
	// Timeout bounds one download; RefreshTimeout by default.
	Timeout time.Duration
	// Log receives a line per failed background download or refused stored copy; log.Printf-like. Nil drops them.
	Log func(format string, args ...any)

	// mu serializes the version check with the replacement, and reads with writes of the file.
	mu    sync.Mutex
	stamp fileStamp
	cache *List
	// memory is the downloaded copy of a store without a file (NewMemoryStore), nil before one.
	memory *List
}

type fileStamp struct {
	modTime time.Time
	size    int64
}

// NewMemoryStore keeps the downloaded copy in memory only, for a core that must not write where the user can: an
// elevated or root core. Each process starts from the bundled copy and downloads again.
func NewMemoryStore() *Store {
	return &Store{URL: SourceURL, Timeout: RefreshTimeout}
}

// NewStore keeps the downloaded copy under dataDir, the directory where the core keeps its files.
func NewStore(dataDir string) *Store {
	return &Store{path: filepath.Join(dataDir, storedDir, storedFile), URL: SourceURL, Timeout: RefreshTimeout}
}

// Path is the file of the downloaded copy, "" for a store in memory.
func (s *Store) Path() string { return s.path }

// Current returns the list in effect: Choose(Bundled(), stored copy). The file is read again only after it changes.
// Safe for concurrent use; the result is the caller's own copy.
func (s *Store) Current() List {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return clone(Choose(Bundled(), s.memory))
	}
	stamp, exists := s.stat()
	if s.cache != nil && stamp == s.stamp {
		return clone(*s.cache)
	}
	var stored *List
	if exists {
		stored = s.readStored()
	}
	list := Choose(Bundled(), stored)
	s.stamp, s.cache = stamp, &list
	return clone(list)
}

// Refresh downloads the list and keeps it when it is valid, in place of the stored copy.
func (s *Store) Refresh(ctx context.Context) error {
	data, err := s.download(ctx)
	if err != nil {
		return fmt.Errorf("routing services: %w", err)
	}
	downloaded, err := Parse(data)
	if err != nil {
		return fmt.Errorf("routing services refused: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		s.memory = &downloaded
		return nil
	}
	if err := writeAtomically(s.path, data); err != nil {
		return fmt.Errorf("routing services: %w", err)
	}
	s.cache = nil
	return nil
}

// Run refreshes at once and then every RefreshInterval until ctx is done. A failure is only a log line: the copy in
// effect stays, and 404 is expected until the main branch exists.
func (s *Store) Run(ctx context.Context) {
	ticker := time.NewTicker(RefreshInterval)
	defer ticker.Stop()
	for {
		if err := s.Refresh(ctx); err != nil && ctx.Err() == nil && s.Log != nil {
			s.Log("%v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Store) download(ctx context.Context) ([]byte, error) {
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = RefreshTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	transport := &http.Transport{
		Proxy:             nil,
		ForceAttemptHTTP2: true,
		DisableKeepAlives: true,
	}
	if s.Dialer != nil {
		if dial := s.Dialer(); dial != nil {
			transport.DialContext = dial
		}
	}
	if transport.DialContext == nil {
		transport.DialContext = (&net.Dialer{}).DialContext
	}
	defer transport.CloseIdleConnections()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return nil, err
	}
	// No redirects: the list comes from SourceURL itself.
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", s.URL, response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, MaxDownloadSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxDownloadSize {
		return nil, fmt.Errorf("%s: larger than %d bytes", s.URL, MaxDownloadSize)
	}
	return data, nil
}

// stat returns the modification time and size of the stored copy, so a replacement is noticed.
func (s *Store) stat() (fileStamp, bool) {
	info, err := os.Stat(s.path)
	if err != nil || !info.Mode().IsRegular() {
		return fileStamp{}, false
	}
	return fileStamp{info.ModTime(), info.Size()}, true
}

// readStored is nil when the stored copy cannot be read or is refused; the bundled one is then in effect.
func (s *Store) readStored() *List {
	data, err := readRegular(s.path, MaxDownloadSize+1)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) && s.Log != nil {
			s.Log("routing services: stored copy unreadable: %v", err)
		}
		return nil
	}
	if len(data) > MaxDownloadSize {
		if s.Log != nil {
			s.Log("routing services: stored copy refused: larger than %d bytes", MaxDownloadSize)
		}
		return nil
	}
	list, err := Parse(data)
	if err != nil {
		if s.Log != nil {
			s.Log("routing services: stored copy refused: %v", err)
		}
		return nil
	}
	return &list
}

// readRegular reads at most limit bytes of path, which must be a regular file: something swapped in for it, such as a
// pipe, would block the read under the store's lock.
func readRegular(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return io.ReadAll(io.LimitReader(file, limit))
}

// writeAtomically writes a temporary file of this writer only and renames it over path.
func writeAtomically(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
