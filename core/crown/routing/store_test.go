package routing

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/checkconfig"
)

// versioned is a valid list of the given version.
func versioned(version int) string {
	return strings.Replace(minimal, `"version": 3`, `"version": `+strconv.Itoa(version), 1)
}

// body is the answer the next requests get.
type body struct {
	mu     sync.Mutex
	text   string
	status int
}

func (b *body) set(text string) {
	b.mu.Lock()
	b.text, b.status = text, http.StatusOK
	b.mu.Unlock()
}

func (b *body) fail(status int) {
	b.mu.Lock()
	b.status = status
	b.mu.Unlock()
}

func (b *body) handler(w http.ResponseWriter, _ *http.Request) {
	b.mu.Lock()
	text, status := b.text, b.status
	b.mu.Unlock()
	w.WriteHeader(status)
	_, _ = w.Write([]byte(text))
}

// serve returns a store downloading from a local server into a fresh directory, and what the server answers.
func serve(t *testing.T, memory bool) (*Store, *body) {
	t.Helper()
	answer := &body{status: http.StatusOK}
	server := httptest.NewServer(http.HandlerFunc(answer.handler))
	t.Cleanup(server.Close)
	store := NewStore(t.TempDir())
	if memory {
		store = NewMemoryStore()
	}
	store.URL = server.URL + "/services.json"
	store.Timeout = 5 * time.Second
	return store, answer
}

func bundledVersion() int { return Bundled().Version }

func TestStoreStartsFromBundledWithoutNetwork(t *testing.T) {
	store := NewStore(t.TempDir())
	// Nothing listens there: the download fails at once and the bundled copy stays in effect.
	store.URL = "http://127.0.0.1:9/services.json"
	store.Timeout = 2 * time.Second
	if err := store.Refresh(context.Background()); err == nil {
		t.Fatalf("Refresh to a closed port succeeded")
	}
	if got := store.Current(); got.Version != bundledVersion() || len(got.Services) != len(Bundled().Services) {
		t.Errorf("Current: version %d, %d services", got.Version, len(got.Services))
	}
	if _, err := os.Stat(store.Path()); !os.IsNotExist(err) {
		t.Errorf("stored copy exists: %v", err)
	}
}

func TestStoreKeepsNewerDownload(t *testing.T) {
	for _, memory := range []bool{false, true} {
		store, answer := serve(t, memory)
		answer.set(versioned(bundledVersion() + 1))
		if err := store.Refresh(context.Background()); err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		if got := store.Current(); got.Version != bundledVersion()+1 || len(got.Services) != 3 {
			t.Errorf("memory=%v: version %d, %d services", memory, got.Version, len(got.Services))
		}
		if !memory {
			data, err := os.ReadFile(store.Path())
			if err != nil || string(data) != versioned(bundledVersion()+1) {
				t.Errorf("stored copy: %v", err)
			}
		}
	}
}

func TestStoreRefusesDamagedAndInvalid(t *testing.T) {
	for _, memory := range []bool{false, true} {
		store, answer := serve(t, memory)
		answer.set(versioned(bundledVersion() + 1))
		if err := store.Refresh(context.Background()); err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		for name, text := range map[string]string{
			"cut":         versioned(bundledVersion() + 2)[:100],
			"not allowed": strings.Replace(versioned(bundledVersion()+2), `"source": "metacubex"`, `"source": "elsewhere"`, 1),
			"too big":     versioned(bundledVersion()+2) + strings.Repeat(" ", MaxDownloadSize),
		} {
			answer.set(text)
			if err := store.Refresh(context.Background()); err == nil {
				t.Errorf("memory=%v %s: accepted", memory, name)
			}
			if got := store.Current().Version; got != bundledVersion()+1 {
				t.Errorf("memory=%v %s: version %d after a refused download", memory, name, got)
			}
		}
		answer.fail(http.StatusNotFound)
		if err := store.Refresh(context.Background()); err == nil {
			t.Errorf("memory=%v: 404 accepted", memory)
		}
		if got := store.Current().Version; got != bundledVersion()+1 {
			t.Errorf("memory=%v: version %d after 404", memory, got)
		}
	}
}

// A list published once with a huge version must not stay: the file on main is the one source, so a later valid
// download replaces it whatever its version, and the bundled copy wins again when the download is not newer.
func TestStoreOlderDownloadUndoesABadOne(t *testing.T) {
	for _, memory := range []bool{false, true} {
		store, answer := serve(t, memory)
		answer.set(versioned(2147483647))
		if err := store.Refresh(context.Background()); err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		answer.set(versioned(bundledVersion() + 1))
		if err := store.Refresh(context.Background()); err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		if got := store.Current().Version; got != bundledVersion()+1 {
			t.Errorf("memory=%v: version %d after a revert of main", memory, got)
		}
		answer.set(versioned(bundledVersion()))
		if err := store.Refresh(context.Background()); err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		if got := store.Current(); got.Version != bundledVersion() || len(got.Services) != len(Bundled().Services) {
			t.Errorf("memory=%v: version %d, %d services: the bundled copy must win", memory, got.Version, len(got.Services))
		}
	}
}

func TestStoreRefusesRedirects(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(versioned(bundledVersion() + 1)))
	}))
	t.Cleanup(target.Close)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/services.json", http.StatusFound)
	}))
	t.Cleanup(redirect.Close)
	store := NewMemoryStore()
	store.URL = redirect.URL + "/services.json"
	store.Timeout = 5 * time.Second
	if err := store.Refresh(context.Background()); err == nil {
		t.Errorf("followed a redirect")
	}
	if got := store.Current().Version; got != bundledVersion() {
		t.Errorf("version %d", got)
	}
}

func TestStoreDownloadNotNewerThanBundledKeepsBundled(t *testing.T) {
	store, answer := serve(t, false)
	answer.set(versioned(bundledVersion()))
	if err := store.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	// Same version: the bundled copy stays in effect, the core's own.
	if got := store.Current(); len(got.Services) != len(Bundled().Services) {
		t.Errorf("%d services", len(got.Services))
	}
}

func TestStoreRefusesDamagedStoredCopy(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	var logged []string
	store.Log = func(format string, args ...any) { logged = append(logged, format) }
	if err := os.MkdirAll(filepath.Dir(store.Path()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Path(), []byte(versioned(bundledVersion() + 1)[:50]), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := store.Current().Version; got != bundledVersion() {
		t.Errorf("version %d from a damaged stored copy", got)
	}
	if len(logged) != 1 {
		t.Errorf("logged %d lines", len(logged))
	}
	// A valid stored copy written later (another core of the same data directory) is noticed.
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(store.Path(), []byte(versioned(bundledVersion()+1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := store.Current().Version; got != bundledVersion()+1 {
		t.Errorf("version %d after the stored copy changed", got)
	}
}

func TestStoreDialsThroughDialer(t *testing.T) {
	store, answer := serve(t, true)
	answer.set(versioned(bundledVersion() + 1))
	dialed := 0
	store.Dialer = func() checkconfig.DialFunc {
		return func(ctx context.Context, network, address string) (net.Conn, error) {
			dialed++
			return (&net.Dialer{}).DialContext(ctx, network, address)
		}
	}
	if err := store.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if dialed != 1 {
		t.Errorf("dialed %d times", dialed)
	}
}

func TestStoreRunStopsWithContext(t *testing.T) {
	store, answer := serve(t, true)
	answer.set(versioned(bundledVersion() + 1))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		store.Run(ctx)
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for store.Current().Version != bundledVersion()+1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := store.Current().Version; got != bundledVersion()+1 {
		t.Errorf("Run did not refresh at once: version %d", got)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}
