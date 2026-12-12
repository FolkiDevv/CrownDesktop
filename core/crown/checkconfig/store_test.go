package checkconfig

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// The acceptance scenarios of #25 on SimpleConfigRepo.kt of FolkiDevv/Crown, against a local server.

func versioned(version int) string {
	return config(func(f *fields) { f.version = fmt.Sprint(version) })
}

// serve answers every request with handler and returns a store downloading from it into a fresh directory.
func serve(t *testing.T, handler http.HandlerFunc) *Store {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	store := NewStore(t.TempDir())
	store.URL = server.URL + "/config.json"
	store.Timeout = 5 * time.Second
	return store
}

// body is the answer the next requests get.
type body struct {
	mu   sync.Mutex
	text string
}

func (b *body) set(text string) {
	b.mu.Lock()
	b.text = text
	b.mu.Unlock()
}

func (b *body) handler(w http.ResponseWriter, _ *http.Request) {
	b.mu.Lock()
	text := b.text
	b.mu.Unlock()
	_, _ = w.Write([]byte(text))
}

func mustRefresh(t *testing.T, store *Store) {
	t.Helper()
	if err := store.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
}

func storedText(t *testing.T, store *Store) string {
	t.Helper()
	data, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatalf("stored copy: %v", err)
	}
	return string(data)
}

func assertNoStoredCopy(t *testing.T, store *Store) {
	t.Helper()
	if _, err := os.Stat(store.Path()); !os.IsNotExist(err) {
		t.Errorf("stored copy exists: %v", err)
	}
}

func assertVersion(t *testing.T, store *Store, want int) {
	t.Helper()
	if got := store.Current().Version; got != want {
		t.Errorf("Current().Version = %d, want %d", got, want)
	}
}

func TestStorePathIsInCrownDirectory(t *testing.T) {
	dir := t.TempDir()
	if got, want := NewStore(dir).Path(), filepath.Join(dir, "crown", "config.json"); got != want {
		t.Errorf("Path() = %q, want %q", got, want)
	}
}

func TestCurrentWithoutStoredCopyIsBundled(t *testing.T) {
	store := NewStore(t.TempDir())
	assertVersion(t, store, Bundled().Version)
}

func TestRefreshKeepsNewerVersion(t *testing.T) {
	text := versioned(5)
	store := serve(t, (&body{text: text}).handler)
	mustRefresh(t, store)
	if got := storedText(t, store); got != text {
		t.Errorf("stored %q, want the download", got)
	}
	assertVersion(t, store, 5)
	if got := store.Current().WLKeywords; !strings.Contains(strings.Join(got, ","), "LTE") {
		t.Errorf("Current().WLKeywords = %q, want the downloaded ones", got)
	}
	// No temporary file is left behind.
	entries, _ := os.ReadDir(filepath.Dir(store.Path()))
	if len(entries) != 1 {
		t.Errorf("crown directory holds %d entries, want only config.json", len(entries))
	}
}

func TestRefreshOlderDoesNotReplaceNewer(t *testing.T) {
	answer := &body{text: versioned(5)}
	store := serve(t, answer.handler)
	mustRefresh(t, store)
	newer := storedText(t, store)

	answer.set(versioned(4))
	mustRefresh(t, store)
	if storedText(t, store) != newer {
		t.Errorf("an older download replaced the stored copy")
	}
	assertVersion(t, store, 5)
}

func TestRefreshEqualVersionKeepsVersion(t *testing.T) {
	answer := &body{text: versioned(5)}
	store := serve(t, answer.handler)
	mustRefresh(t, store)

	// Like Kotlin, an equal version may refresh the lists of that version, but never lowers it.
	answer.set(config(func(f *fields) { f.version = "5"; f.timeHosts = `["vk.com"]` }))
	mustRefresh(t, store)
	assertVersion(t, store, 5)
}

func TestRefreshNotNewerThanBundledIsNotStored(t *testing.T) {
	store := serve(t, (&body{text: versioned(Bundled().Version - 1)}).handler)
	mustRefresh(t, store)
	assertNoStoredCopy(t, store)
	assertVersion(t, store, Bundled().Version)
}

func TestRefreshRefusesDamagedOrIncomplete(t *testing.T) {
	for name, text := range map[string]string{
		"garbage":    "<html>rate limited</html>",
		"truncated":  versioned(9)[:40],
		"incomplete": strings.Replace(versioned(9), `"timeHosts"`, `"timeHostz"`, 1),
		"invalid":    config(func(f *fields) { f.version = "9"; f.allowed = `["http://ya.ru/"]` }),
		"empty":      "",
	} {
		t.Run(name, func(t *testing.T) {
			answer := &body{text: versioned(5)}
			store := serve(t, answer.handler)
			mustRefresh(t, store)
			previous := storedText(t, store)

			answer.set(text)
			if err := store.Refresh(context.Background()); err == nil {
				t.Errorf("Refresh accepted %q", text)
			}
			if storedText(t, store) != previous {
				t.Errorf("a refused download changed the stored copy")
			}
			assertVersion(t, store, 5)
		})
	}
}

func TestRefreshRefusesTooLargeAnswer(t *testing.T) {
	answer := &body{text: versioned(5)}
	store := serve(t, answer.handler)
	mustRefresh(t, store)
	previous := storedText(t, store)

	// A valid config padded past the limit is still refused: the size alone decides.
	answer.set(versioned(9) + strings.Repeat(" ", MaxDownloadSize))
	err := store.Refresh(context.Background())
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("Refresh = %v, want the size refusal", err)
	}
	if storedText(t, store) != previous {
		t.Errorf("a too large download changed the stored copy")
	}
	assertVersion(t, store, 5)
}

func TestRefreshAcceptsAnswerAtTheLimit(t *testing.T) {
	text := versioned(5)
	store := serve(t, (&body{text: text + strings.Repeat(" ", MaxDownloadSize-len(text))}).handler)
	mustRefresh(t, store)
	assertVersion(t, store, 5)
}

func TestRefreshNotFoundKeepsPreviousCopy(t *testing.T) {
	notFound := atomic.Bool{}
	text := versioned(5)
	store := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if notFound.Load() {
			// What raw.githubusercontent.com answers while the main branch does not exist.
			http.Error(w, "404: Not Found", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(text))
	})

	notFound.Store(true)
	err := store.Refresh(context.Background())
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("Refresh = %v, want HTTP 404", err)
	}
	assertNoStoredCopy(t, store)
	assertVersion(t, store, Bundled().Version)

	notFound.Store(false)
	mustRefresh(t, store)
	notFound.Store(true)
	if err := store.Refresh(context.Background()); err == nil {
		t.Errorf("Refresh accepted a 404")
	}
	if storedText(t, store) != text {
		t.Errorf("a 404 changed the stored copy")
	}
	assertVersion(t, store, 5)
}

func TestRefreshTimeoutKeepsPreviousCopy(t *testing.T) {
	stall := atomic.Bool{}
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	text := versioned(5)
	store := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if stall.Load() {
			// Headers go out, the body never ends: the timeout covers the whole download, not just the connect.
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(versioned(9)[:20]))
			w.(http.Flusher).Flush()
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		_, _ = w.Write([]byte(text))
	})
	mustRefresh(t, store)

	stall.Store(true)
	store.Timeout = 200 * time.Millisecond
	started := time.Now()
	err := store.Refresh(context.Background())
	if err == nil {
		t.Fatalf("Refresh of a stalled download succeeded")
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Errorf("Refresh took %v, want the 200ms timeout", elapsed)
	}
	if storedText(t, store) != text {
		t.Errorf("a timed out download changed the stored copy")
	}
	assertVersion(t, store, 5)
}

func TestParallelRefreshOlderDoesNotOverwriteNewer(t *testing.T) {
	// The first request is slow and older: it answers only after the second, newer one is stored.
	var requests atomic.Int32
	slowGotRequest := make(chan struct{})
	releaseSlow := make(chan struct{})
	store := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			close(slowGotRequest)
			<-releaseSlow
			_, _ = w.Write([]byte(versioned(4)))
			return
		}
		_, _ = w.Write([]byte(versioned(7)))
	})

	slowDone := make(chan error, 1)
	go func() { slowDone <- store.Refresh(context.Background()) }()
	<-slowGotRequest
	mustRefresh(t, store)
	newer := storedText(t, store)
	close(releaseSlow)
	if err := <-slowDone; err != nil {
		t.Fatalf("slow Refresh: %v", err)
	}
	if storedText(t, store) != newer {
		t.Errorf("the slow older download overwrote the newer one")
	}
	assertVersion(t, store, 7)
}

func TestConcurrentRefreshesKeepHighestVersion(t *testing.T) {
	var requests atomic.Int32
	store := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(versioned(3 + int(requests.Add(1))%10)))
	})
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if err := store.Refresh(context.Background()); err != nil {
				t.Errorf("Refresh: %v", err)
			}
			_ = store.Current()
		})
	}
	wg.Wait()
	assertVersion(t, store, 12)
}

func TestCurrentFollowsReplacedFile(t *testing.T) {
	store := serve(t, (&body{text: versioned(5)}).handler)
	mustRefresh(t, store)
	assertVersion(t, store, 5)

	// Another writer replaces the file: Current reads it again. A different length, so a coarse file system clock
	// cannot hide the replacement from the (modification time, size) stamp.
	if err := writeAtomically(store.Path(), []byte(versioned(10))); err != nil {
		t.Fatal(err)
	}
	assertVersion(t, store, 10)

	// A damaged replacement leaves the bundled copy in effect, not the cached one.
	if err := os.WriteFile(store.Path(), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	assertVersion(t, store, Bundled().Version)
}

func TestCurrentReturnsCopies(t *testing.T) {
	store := serve(t, (&body{text: versioned(5)}).handler)
	mustRefresh(t, store)
	store.Current().TimeHosts[0] = "changed.example"
	if got := store.Current().TimeHosts[0]; got != "ya.ru" {
		t.Errorf("Current() shares its lists: %q", got)
	}
}

// recordingDialer stands for the default outbound of the running box.
type recordingDialer struct {
	destinations []string
}

func (d *recordingDialer) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	d.destinations = append(d.destinations, network+" "+destination.String())
	return (&net.Dialer{}).DialContext(ctx, network, destination.String())
}

func (d *recordingDialer) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) {
	return nil, fmt.Errorf("not used")
}

var _ N.Dialer = (*recordingDialer)(nil)

func TestRefreshDialsThroughDialerWhenGiven(t *testing.T) {
	store := serve(t, (&body{text: versioned(5)}).handler)
	outbound := &recordingDialer{}
	var running atomic.Bool
	store.Dialer = func() DialFunc {
		if running.Load() {
			return ThroughDialer(outbound)
		}
		return nil
	}

	// No box: directly.
	mustRefresh(t, store)
	if len(outbound.destinations) != 0 {
		t.Errorf("dialed through the outbound without a box: %q", outbound.destinations)
	}

	running.Store(true)
	mustRefresh(t, store)
	host := strings.TrimPrefix(store.URL, "http://")
	host, _, _ = strings.Cut(host, "/")
	if want := []string{"tcp " + host}; len(outbound.destinations) != 1 || outbound.destinations[0] != want[0] {
		t.Errorf("outbound dials = %q, want %q", outbound.destinations, want)
	}
}

func TestRunRefreshesAtStartAndLogsFailure(t *testing.T) {
	var requests atomic.Int32
	store := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.NotFound(w, nil)
	})
	logged := make(chan string, 1)
	store.Log = func(format string, args ...any) {
		select {
		case logged <- fmt.Sprintf(format, args...):
		default:
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		store.Run(ctx)
		close(done)
	}()
	select {
	case line := <-logged:
		if !strings.Contains(line, "404") {
			t.Errorf("logged %q, want the 404", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not refresh at start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop with its context")
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("Run made %d requests before the interval, want 1", got)
	}
	assertVersion(t, store, Bundled().Version)
}

// A store in memory takes a newer download, keeps no file, and refuses an older one as the file store does.
func TestMemoryStore(t *testing.T) {
	b := &body{text: versioned(5)}
	server := httptest.NewServer(http.HandlerFunc(b.handler))
	t.Cleanup(server.Close)
	store := NewMemoryStore()
	store.URL = server.URL + "/config.json"
	if store.Path() != "" {
		t.Fatalf("path %q", store.Path())
	}
	assertVersion(t, store, Bundled().Version)
	mustRefresh(t, store)
	assertVersion(t, store, 5)
	b.set(versioned(4))
	mustRefresh(t, store)
	assertVersion(t, store, 5)
	b.set("{")
	if err := store.Refresh(context.Background()); err == nil {
		t.Fatal("a damaged download was taken")
	}
	assertVersion(t, store, 5)
}
