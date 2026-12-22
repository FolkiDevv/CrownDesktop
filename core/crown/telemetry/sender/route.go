package sender

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"
)

// The way a request reaches the backend (telemetry D6, spec «Маршрут отправки», TelemetryHttp.kt and TelemetryPaths of
// FolkiDevv/Crown) and the HTTP of the sender.

// Path is one way to the backend.
type Path int

const (
	// PathCore goes through the running core: its default outbound, as the check configuration downloads.
	PathCore Path = iota
	// PathDirect goes past the tunnel, its socket bound to the physical network (as the probes of «Авто»).
	PathDirect
	// PathDefault is the ordinary way of the OS, unbound: Crown's VPN is off, or another VPN holds the device.
	PathDefault
)

// Key is the path's name in the log.
func (p Path) Key() string { return [...]string{"core", "direct", "default"}[p] }

// Wire is the route the request carries (contract SendRoute): core through the core, direct otherwise.
func (p Path) Wire() string {
	if p == PathCore {
		return "core"
	}
	return "direct"
}

// Dial opens a TCP connection.
type Dial func(ctx context.Context, network, address string) (net.Conn, error)

// Routes is how the device can reach the backend now; the core's API gives it (core/crown/api).
type Routes struct {
	// Core dials through the running core's default outbound; nil while Crown's VPN is off.
	Core Dial
	// Direct dials past the tunnel through the physical network; nil when there is none.
	Direct Dial
	// ForeignVPN: another VPN than Crown's holds the device; a socket bound around it would fail only after its
	// timeout (FolkiDevv/Crown#75), so nothing is bound then.
	ForeignVPN bool
	// NoNetwork: no physical network at all; a failed attempt then says no_network.
	NoNetwork bool
}

// plan is the paths an attempt tries, in order: Crown's VPN on — through the core, then past the tunnel unless another
// VPN holds the device; off — the ordinary way only, never bound.
func plan(routes Routes) []Path {
	switch {
	case routes.Core == nil:
		return []Path{PathDefault}
	case routes.Direct != nil && !routes.ForeignVPN:
		return []Path{PathCore, PathDirect}
	}
	return []Path{PathCore}
}

const (
	// ConnectTimeout, CallTimeout and LogTimeout: 10 s to connect, 30 s a request, 60 s the log bundle.
	ConnectTimeout = 10 * time.Second
	CallTimeout    = 30 * time.Second
	LogTimeout     = 60 * time.Second
	// idleGap: a route idle longer drops its idle connections before the next request. A body is never sent twice, and
	// the server may have closed a kept connection by its keep-alive (5-10 s) meanwhile.
	idleGap = 2 * time.Second
	// UserAgent of every request.
	UserAgent = "Crown-Telemetry"
)

// route is one path opened for one attempt, with a connection pool of its own, emptied when it closes.
type route struct {
	path      Path
	base      string
	transport *http.Transport
	client    *http.Client
	now       func() time.Time

	access  sync.Mutex
	lastEnd time.Time
}

// open is a route on path, nil when that path does not exist now.
func open(path Path, routes Routes, base string, rootCAs *x509.CertPool, now func() time.Time) *route {
	var dial Dial
	switch path {
	case PathCore:
		dial = routes.Core
	case PathDirect:
		// Planned again here: another VPN may have taken over since the plan was read.
		if !slices.Contains(plan(routes), PathDirect) {
			return nil
		}
		dial = routes.Direct
	case PathDefault:
		dial = (&net.Dialer{Timeout: ConnectTimeout}).DialContext
	}
	if dial == nil {
		return nil
	}
	transport := &http.Transport{
		// Never a proxy of the environment: the path decides.
		Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			ctx, cancel := context.WithTimeout(ctx, ConnectTimeout)
			defer cancel()
			return dial(ctx, network, address)
		},
		TLSClientConfig:       &tls.Config{RootCAs: rootCAs, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   ConnectTimeout,
		ResponseHeaderTimeout: LogTimeout,
		ForceAttemptHTTP2:     true,
		IdleConnTimeout:       30 * time.Second,
	}
	return &route{
		path:      path,
		base:      base,
		transport: transport,
		client: &http.Client{
			Transport: transport,
			// No redirects: only the backend is asked.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now: now,
	}
}

func (r *route) close() { r.transport.CloseIdleConnections() }

// request is one POST.
type request struct {
	endpoint    string
	body        []byte
	gzipped     bool
	contentType string
	headers     map[string]string
	maxBody     int
	timeout     time.Duration
}

var errNoAnswer = errors.New("sender: no answer")

// post sends req on the route and reads at most req.maxBody of the answer. An error is no whole HTTP answer
// (connection, DNS, TLS, a timeout, a reset while the answer is read): the caller treats it as a 503 without
// Retry-After. Never logs a body or a header value.
func (r *route) post(ctx context.Context, req request) (Answer, error) {
	r.access.Lock()
	if !r.lastEnd.IsZero() && r.now().Sub(r.lastEnd) > idleGap {
		r.transport.CloseIdleConnections()
	}
	r.access.Unlock()
	defer func() {
		r.access.Lock()
		r.lastEnd = r.now()
		r.access.Unlock()
	}()
	timeout := req.timeout
	if timeout == 0 {
		timeout = CallTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, r.base+req.endpoint, bytes.NewReader(req.body))
	if err != nil {
		return Answer{}, err
	}
	httpRequest.Header.Set("User-Agent", UserAgent)
	contentType := req.contentType
	if contentType == "" {
		contentType = "application/json"
	}
	httpRequest.Header.Set("Content-Type", contentType)
	if req.gzipped {
		httpRequest.Header.Set("Content-Encoding", "gzip")
	}
	for name, value := range req.headers {
		httpRequest.Header.Set(name, value)
	}
	// Route selection may have blocked since the attempt began. In particular,
	// Runner's context expires when consent or the identity pairs change.
	if err := ctx.Err(); err != nil {
		return Answer{}, err
	}
	response, err := r.client.Do(httpRequest)
	if err != nil {
		return Answer{}, errNoAnswer
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, int64(req.maxBody)))
	if err != nil {
		return Answer{}, errNoAnswer
	}
	return Answer{Code: response.StatusCode, Body: body, RetryAfter: response.Header.Get("Retry-After")}, nil
}
