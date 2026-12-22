package sender

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/telemetry"
)

const (
	ownURL     = "https://example.org/AAAA1111"
	foreignURL = "https://foreign.net/BBBB2222"
	testHWID   = "TESTHWID00000001"
	// testKeys is the public key t1 of contract/vectors/signatures.json.
	testKeys = "t1:Fa6iJsMWIvAlDibVT3nBVH8jUMf1faCZAWdHDh8RPGs"
)

var t0 = time.UnixMilli(1796212800000)

type clock struct {
	access sync.Mutex
	now    time.Time
}

func (c *clock) Now() time.Time {
	c.access.Lock()
	defer c.access.Unlock()
	return c.now
}

func (c *clock) Add(d time.Duration) {
	c.access.Lock()
	c.now = c.now.Add(d)
	c.access.Unlock()
}

// fixture is a body of the contract's HTTP fixtures (the copy of #96 in ../testdata/contract).
func fixture(t testing.TB, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "contract", "fixtures", "http", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// reply is one scripted answer of the fake backend.
type reply struct {
	code       int
	body       string
	retryAfter string
}

// got is one request the fake backend took, its body ungzipped.
type got struct {
	path   string
	header http.Header
	body   []byte
}

func (g got) json(t testing.TB) map[string]any {
	t.Helper()
	var object map[string]any
	if err := json.Unmarshal(g.body, &object); err != nil {
		t.Fatalf("%s: %v: %s", g.path, err, g.body)
	}
	return object
}

// backend is a fake crown-telemetry over TLS: each path answers its script in order, then its fixture 200.
type backend struct {
	t   testing.TB
	srv *httptest.Server

	access   sync.Mutex
	requests []got
	script   map[string][]reply
	// proxy, when set, is asked before the script: a reply of it is one the backend never saw.
	proxy func(got) *reply
}

func newBackend(t testing.TB) *backend {
	b := &backend{t: t, script: map[string][]reply{}}
	b.srv = httptest.NewTLSServer(http.HandlerFunc(b.serve))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *backend) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	body := raw
	if r.Header.Get("Content-Encoding") == "gzip" {
		reader, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			http.Error(w, "bad gzip", 400)
			return
		}
		body, _ = io.ReadAll(reader)
	}
	b.access.Lock()
	b.requests = append(b.requests, got{path: r.URL.Path, header: r.Header.Clone(), body: body})
	answer := reply{code: 200}
	var blocked *reply
	if b.proxy != nil {
		blocked = b.proxy(b.requests[len(b.requests)-1])
	}
	if blocked != nil {
		answer = *blocked
	} else if queue := b.script[r.URL.Path]; len(queue) > 0 {
		answer, b.script[r.URL.Path] = queue[0], queue[1:]
	} else {
		switch r.URL.Path {
		case "/v1/sync":
			answer.body = fixture(b.t, "sync.200.empty.json")
		case "/v1/events":
			answer.body = fixture(b.t, "events.200.json")
		case "/v1/logs":
			answer.body = fixture(b.t, "logs.200.json")
		default:
			answer.code = 404
		}
	}
	b.access.Unlock()
	if answer.retryAfter != "" {
		w.Header().Set("Retry-After", answer.retryAfter)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(answer.code)
	io.WriteString(w, answer.body)
}

func (b *backend) answer(path string, replies ...reply) {
	b.access.Lock()
	b.script[path] = append(b.script[path], replies...)
	b.access.Unlock()
}

func (b *backend) took() []got {
	b.access.Lock()
	defer b.access.Unlock()
	return append([]got(nil), b.requests...)
}

func (b *backend) paths() string {
	var paths []string
	for _, r := range b.took() {
		paths = append(paths, r.path)
	}
	return strings.Join(paths, " ")
}

func (b *backend) reset() {
	b.access.Lock()
	b.requests = nil
	b.access.Unlock()
}

// addr is the backend's host:port, where the test dials of a route connect whatever the name.
func (b *backend) addr() string { return b.srv.Listener.Addr().String() }

// dialTo is a route's dial that reaches the backend and counts its calls; fail makes it refuse.
type dialTo struct {
	addr   string
	access sync.Mutex
	calls  int
	fail   bool
}

func (d *dialTo) dial(ctx context.Context, network, _ string) (net.Conn, error) {
	d.access.Lock()
	d.calls++
	fail := d.fail
	d.access.Unlock()
	if fail {
		return nil, &net.OpError{Op: "dial", Net: network, Err: os.ErrDeadlineExceeded}
	}
	var dialer net.Dialer
	return dialer.DialContext(ctx, network, d.addr)
}

func (d *dialTo) count() int {
	d.access.Lock()
	defer d.access.Unlock()
	return d.calls
}

type fixtureEnv struct {
	s  *Sender
	tm *telemetry.Telemetry
	c  *clock
	b  *backend
}

// newTelemetry is a configured telemetry of the test build values: example.org is the own domain, t1 the key.
func newTelemetry(t testing.TB, now func() time.Time) *telemetry.Telemetry {
	t.Helper()
	values, err := telemetry.ParseBuildValues("https://t.example.org", "example.org", testKeys)
	if err != nil {
		t.Fatal(err)
	}
	return telemetry.NewAt(telemetry.ParseConfig(values.URL, values.Domains, values.Keys), now,
		func() int64 { return 90_000_000 }, func() telemetry.NetContext { return telemetry.NetContext{Type: telemetry.NetEthernet} })
}

// newSenderOf is a sender of tm whose requests go to b; the test runs its attempts (no schedule).
func newSenderOf(t testing.TB, tm *telemetry.Telemetry, b *backend, now func() time.Time) *Sender {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(b.srv.Certificate())
	s := New(tm, Options{Now: now, RootCAs: pool, BaseURL: b.srv.URL})
	s.schedule.once.Do(func() {})
	// Crown's VPN off: the default path, to the backend whatever the name.
	s.SetRoutes(func() Routes { return Routes{} })
	return s
}

func setDevice(tm *telemetry.Telemetry, urls ...string) {
	var subs []telemetry.Subscription
	for _, u := range urls {
		subs = append(subs, telemetry.Subscription{URL: u, HWID: testHWID})
	}
	tm.SetDevice(subs, telemetry.Device{AppVersion: "1.0.0-pre.3", OSVersion: "10.0.26200", Model: "Example Laptop 1"})
}

// newEnv is a sender with telemetry on (an own subscription) and a fake backend.
func newEnv(t testing.TB) *fixtureEnv {
	t.Helper()
	c := &clock{now: t0}
	b := newBackend(t)
	tm := newTelemetry(t, c.Now)
	s := newSenderOf(t, tm, b, c.Now)
	setDevice(tm, ownURL)
	if !tm.Enabled() {
		t.Fatal("telemetry is off")
	}
	drainKicks(s)
	return &fixtureEnv{s: s, tm: tm, c: c, b: b}
}

func drainKicks(s *Sender) {
	for {
		select {
		case <-s.schedule.kicks:
		default:
			return
		}
	}
}

func (e *fixtureEnv) attempt(t testing.TB) report {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return e.s.attempt(ctx, "test")
}

// queued is the types of the queued events, oldest first.
func queued(tm *telemetry.Telemetry) []string {
	var types []string
	for _, e := range tm.Pending(1000, 1<<30) {
		var event struct{ Type string }
		json.Unmarshal(e.Body, &event)
		types = append(types, event.Type)
	}
	return types
}

// queuedEvent is the queued event of id, nil when none.
func queuedEvent(t testing.TB, tm *telemetry.Telemetry, id string) map[string]any {
	t.Helper()
	for _, e := range tm.Pending(1000, 1<<30) {
		if e.ID == id {
			var event map[string]any
			if err := json.Unmarshal(e.Body, &event); err != nil {
				t.Fatal(err)
			}
			return event
		}
	}
	return nil
}

// events is the events of the batches the backend took.
func events(t testing.TB, requests []got) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, r := range requests {
		if r.path != "/v1/events" {
			continue
		}
		for _, e := range r.json(t)["events"].([]any) {
			out = append(out, e.(map[string]any))
		}
	}
	return out
}

// blockingHandler answers nothing until hang closes or the request ends.
func blockingHandler(hang chan struct{}) http.Handler {
	return http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-hang:
		case <-r.Context().Done():
		}
	})
}

func subscriptionsOf(urls ...string) []telemetry.Subscription {
	var subs []telemetry.Subscription
	for _, u := range urls {
		subs = append(subs, telemetry.Subscription{URL: u, HWID: testHWID})
	}
	return subs
}
