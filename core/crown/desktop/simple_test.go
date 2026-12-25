package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const standURL = "http://127.0.0.1:18080/sub"

func fixture() StandServer {
	return StandServer{Host: "127.0.0.1", Method: "aes-128-gcm", Password: "synthetic-pass", Name: "🇩🇪 Germany 1", Group: "Тест", Port: 18400}
}

func testSimple(t *testing.T) *simple {
	t.Helper()
	s, err := newSimple("", t.TempDir(), StandServices{
		Preview: func(string) (string, error) { return "127.0.0.1", nil },
		Fetch:   func(context.Context, string) (StandServer, error) { return fixture(), nil },
		Config:  func(p StandServer, port uint16) ([]byte, error) { return []byte("{}"), nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.shutdown)
	return s
}

func complete(t *testing.T, s *simple) {
	t.Helper()
	select {
	case r := <-s.finished:
		s.finish(r)
	case <-time.After(2 * time.Second):
		t.Fatal("missing operation result")
	}
}

func TestConfirmedStandImport(t *testing.T) {
	s := testSimple(t)
	var calls atomic.Int32
	s.services.Fetch = func(_ context.Context, raw string) (StandServer, error) {
		calls.Add(1)
		if raw != standURL {
			return StandServer{}, errors.New("wrong URL")
		}
		return fixture(), nil
	}
	for _, raw := range []string{"http://127.0.0.1:18080/sub?token=secret", "https://example.com/", "file:///tmp/config"} {
		s.preview(raw)
		s.handle(command{Action: "confirm"})
		if s.finished != nil || s.pending != "" {
			t.Fatal("untrusted request reached importer")
		}
	}
	const link = "crown://addsub?url=http%3A%2F%2F127.0.0.1%3A18080%2Fsub"
	s.activate(link)
	if s.state.Pending != "127.0.0.1" || calls.Load() != 0 || s.finished != nil {
		t.Fatal("request before confirmation")
	}
	s.handle(command{Action: "cancel"})
	s.handle(command{Action: "confirm"})
	if s.finished != nil {
		t.Fatal("confirmed after cancellation")
	}
	s.activate(link)
	s.handle(command{Action: "confirm"})
	s.handle(command{Action: "confirm"})
	complete(t, s)
	if calls.Load() != 1 || s.state.Phase != "ready" || s.selected != fixture() {
		t.Fatal("not imported once")
	}
	b, _ := json.Marshal(s.state)
	for _, secret := range []string{standURL, "synthetic-pass", "127.0.0.1", "aes-128-gcm"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("sensitive value in snapshot: %s", secret)
		}
	}
	s.services.Fetch = func(context.Context, string) (StandServer, error) {
		return StandServer{}, errors.New("sensitive secret")
	}
	s.preview(standURL)
	s.handle(command{Action: "confirm"})
	complete(t, s)
	if s.state.Phase != "failed" || s.selected != fixture() || strings.Contains(s.state.Error, "secret") {
		t.Fatal("bad error handling")
	}
	reopened, err := newSimple("", s.dir, s.services)
	if err != nil || reopened.selected != fixture() || reopened.state.Phase != "ready" || reopened.finished != nil || reopened.pending != "" {
		t.Fatal("lost selection or unexpected activity after restart")
	}
}

func TestDiscardLateSubscription(t *testing.T) {
	s := testSimple(t)
	s.services.Fetch = func(ctx context.Context, _ string) (StandServer, error) { <-ctx.Done(); return fixture(), nil }
	s.preview(standURL)
	s.handle(command{Action: "confirm"})
	s.handle(command{Action: "cancel"})
	complete(t, s)
	if _, err := os.Stat(filepath.Join(s.dir, profileFile)); !errors.Is(err, os.ErrNotExist) || s.state.Phase != "empty" {
		t.Fatal("canceled import wrote selection")
	}
}

func TestStandRejectsCorruptAndUntrustedRecord(t *testing.T) {
	s := testSimple(t)
	p := fixture()
	p.Host = "203.0.113.1"
	if s.save(p) == nil {
		t.Fatal("accepted remote server")
	}
	p = fixture()
	p.Port = 80
	if s.save(p) == nil {
		t.Fatal("accepted unrelated service")
	}
	p = fixture()
	p.Name = "forged\nline"
	if s.save(p) == nil {
		t.Fatal("accepted control characters")
	}
	path := filepath.Join(s.dir, profileFile)
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := newSimple("", s.dir, s.services); err == nil {
		t.Fatal("corrupt selection lost")
	}
	b, _ := os.ReadFile(path)
	if string(b) != "{" {
		t.Fatal("corrupt record overwritten")
	}
}

func TestSingleConnectionGeneration(t *testing.T) {
	s := testSimple(t)
	s.selected = fixture()
	var calls atomic.Int32
	s.tunnel = func(ctx context.Context, _, _ string, _ []byte, updates chan<- sample) error {
		calls.Add(1)
		updates <- sample{4, 70, 80}
		<-ctx.Done()
		return ctx.Err()
	}
	connect := command{Action: "connect"}
	stop := command{Action: "disconnect"}
	s.handle(connect)
	s.handle(connect)
	if s.state.Phase != "connecting" {
		t.Fatal("premature success")
	}
	first := s.updates
	s.handle(stop)
	s.handle(connect)
	s.progress(<-first)
	if s.state.Phase != "stopping" || s.state.Seconds != 0 {
		t.Fatal("stale connection accepted")
	}
	complete(t, s)
	if calls.Load() != 1 || s.state.Phase != "ready" {
		t.Fatal("duplicate startup")
	}
	s.handle(connect)
	if first == s.updates {
		t.Fatal("generation reused")
	}
	s.progress(<-s.updates)
	s.handle(command{Action: "hide"})
	if s.state.Phase != "connected" || s.state.Rx != 70 || s.state.Visible {
		t.Fatal("hide affected tunnel")
	}
	s.activate("SHOW")
	if s.state.Seconds != 4 || !s.state.Visible || s.state.Tx != 80 {
		t.Fatal("lost UI state")
	}
	s.handle(stop)
	complete(t, s)
	s.tunnel = func(context.Context, string, string, []byte, chan<- sample) error {
		return errors.New("private-address")
	}
	s.handle(connect)
	complete(t, s)
	if s.state.Phase != "failed" || s.state.Rx != 0 || strings.Contains(s.state.Error, "private-address") {
		t.Fatal("failure shown as success or leaked details")
	}
}

func TestJSONHandshakeAndReplay(t *testing.T) {
	if _, err := parseCommand(`{"id":1,"action":"hello","version":1}`, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := parseCommand(`{"id":2,"action":"connect"}`, 1); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		line string
		last uint64
	}{
		{`{"id":1,"action":"quit"}`, 0},
		{`{"id":1,"action":"hello","version":2}`, 0},
		{`{"id":2,"action":"disconnect"}`, 2},
		{`{"id":3,"action":"open_file"}`, 2},
		{`{"id":3,"action":"connect","url":"file:///x"}`, 2},
		{`{"id":3,"action":"connect","extra":1}`, 2},
		{`{"id":3,"action":"connect"}{}`, 2},
		{strings.Repeat(" ", jsonLimit) + `{"id":3,"action":"connect"}`, 2},
	} {
		if _, err := parseCommand(tc.line, tc.last); err == nil {
			t.Fatal("unsafe command accepted")
		}
	}
	for _, bad := range []string{"truncated", strings.Repeat("x", jsonLimit) + "\n", "\n"} {
		if _, err := readJSON(bufio.NewReaderSize(strings.NewReader(bad), jsonLimit)); err == nil {
			t.Fatal("unframed command accepted")
		}
	}
}

func TestStandPathRequiresForwarding(t *testing.T) {
	var hits atomic.Int32
	var forward atomic.Bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if !r.URL.IsAbs() || r.URL.Hostname() != "127.0.0.1" || r.URL.Path != "/crown-stand-check" {
			t.Error("wrong proxy request")
			return
		}
		if !forward.Load() {
			w.WriteHeader(200)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), "GET", r.URL.String(), nil)
		if err != nil {
			t.Error(err)
			return
		}
		res, err := (&http.Transport{DisableKeepAlives: true}).RoundTrip(req)
		if err != nil {
			t.Error(err)
			return
		}
		defer res.Body.Close()
		_, _ = io.Copy(w, res.Body)
	}))
	defer proxy.Close()
	port := uint16(proxy.Listener.Addr().(*net.TCPAddr).Port)
	if err := verifyPath(t.Context(), port); err == nil {
		t.Fatal("empty 200 accepted")
	}
	forward.Store(true)
	if err := verifyPath(t.Context(), port); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatal("proxy bypassed")
	}
	proxy.Close()
	if err := verifyPath(t.Context(), port); err == nil {
		t.Fatal("dead proxy accepted")
	}
}
