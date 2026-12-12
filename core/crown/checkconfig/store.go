package checkconfig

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
	"slices"
	"sync"
	"time"

	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

const (
	// SourceURL is this very file on the main branch, so the lists can change without a release. Until the branch
	// exists the download gets 404 and the bundled copy stays in effect.
	SourceURL = "https://raw.githubusercontent.com/FolkiDevv/CrownDesktop/main/core/crown/checkconfig/config.json"
	// MaxDownloadSize bounds the download: the real file is a few hundred bytes, a bigger answer is not a config.
	MaxDownloadSize = 64 << 10
	// RefreshTimeout bounds one download, from the request to the last byte.
	RefreshTimeout = 30 * time.Second
	// RefreshInterval is how often Run downloads while the core runs.
	RefreshInterval = 12 * time.Hour

	storedDir  = "crown"
	storedFile = "config.json"
)

// DialFunc opens a TCP connection for the download.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// ThroughDialer dials through a sing-box outbound, such as the default outbound of the running box, so the download
// goes the way any application's traffic goes: GitHub can be closed by a whitelist.
func ThroughDialer(dialer N.Dialer) DialFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, M.ParseSocksaddr(address))
	}
}

// Store is where the configuration in effect comes from (SimpleConfigRepo.kt of FolkiDevv/Crown): the bundled copy
// and a downloaded one in <data dir>/crown/config.json that wins only when its version is newer. A damaged,
// incomplete or older download is refused and the previous copy stays.
type Store struct {
	path string
	// URL is where Refresh downloads from; SourceURL by default.
	URL string
	// Dialer returns how the next download reaches the network: nil dials directly. It is asked on every Refresh, so
	// the download follows the box being started or stopped. A nil Dialer always dials directly.
	Dialer func() DialFunc
	// Timeout bounds one download; RefreshTimeout by default.
	Timeout time.Duration
	// Log receives a line per failed background download; log.Printf-like. Nil drops them.
	Log func(format string, args ...any)

	// mu serializes the version check with the replacement, and reads with writes of the file.
	mu    sync.Mutex
	stamp fileStamp
	cache *Config
	// memory is the downloaded copy of a store without a file (NewMemoryStore), nil before one.
	memory *Config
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

// Current returns the configuration in effect: Choose(Bundled(), stored copy). The file is read again only after it
// changes. Safe for concurrent use.
func (s *Store) Current() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return clone(Choose(Bundled(), s.memory))
	}
	stamp, exists := s.stat()
	if s.cache != nil && stamp == s.stamp {
		return clone(*s.cache)
	}
	var stored *Config
	if exists {
		stored = s.readStored()
	}
	config := Choose(Bundled(), stored)
	s.stamp, s.cache = stamp, &config
	return clone(config)
}

// Refresh downloads the configuration and keeps it when it is valid and not older than the one in effect. The
// version check and the replacement run under one lock, so a slower, older download never replaces a newer one.
func (s *Store) Refresh(ctx context.Context) error {
	data, err := s.download(ctx)
	if err != nil {
		return fmt.Errorf("check config: %w", err)
	}
	downloaded, err := Parse(data)
	if err != nil {
		return fmt.Errorf("check config refused: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		if downloaded.Version >= Choose(Bundled(), s.memory).Version {
			s.memory = &downloaded
		}
		return nil
	}
	// The stored copy itself, not the cache: it may have been replaced since.
	var stored *Config
	if _, exists := s.stat(); exists {
		stored = s.readStored()
	}
	if downloaded.Version < Choose(Bundled(), stored).Version {
		return nil
	}
	if err := writeAtomically(s.path, data); err != nil {
		return fmt.Errorf("check config: %w", err)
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
	response, err := (&http.Client{Transport: transport}).Do(request)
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
func (s *Store) readStored() *Config {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) && s.Log != nil {
			s.Log("check config: stored copy unreadable: %v", err)
		}
		return nil
	}
	config, err := Parse(data)
	if err != nil {
		if s.Log != nil {
			s.Log("check config: stored copy refused: %v", err)
		}
		return nil
	}
	return &config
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

func clone(config Config) Config {
	for _, list := range []*[]string{
		&config.ProbesAllowed, &config.ProbesBlocked, &config.WhitelistDNS, &config.WLKeywords, &config.TimeHosts,
	} {
		*list = slices.Clone(*list)
	}
	return config
}
