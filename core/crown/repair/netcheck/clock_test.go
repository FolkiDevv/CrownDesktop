package netcheck

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/checkconfig"
)

// timeServer answers HEAD requests with a Date header off from the clock by offset; none when noDate.
type timeServer struct {
	offset time.Duration
	noDate bool
	hits   atomic.Int32
}

func (ts *timeServer) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	ts.hits.Add(1)
	if ts.noDate {
		w.Header()["Date"] = nil
	} else {
		w.Header().Set("Date", time.Now().Add(ts.offset).UTC().Format(http.TimeFormat))
	}
}

// timeHosts points every time host at its own HTTPS and HTTP server.
func timeHosts(s *settings, servers map[string][2]string) {
	s.timeURLs = func(host string) (string, string) {
		urls := servers[host]
		return urls[0], urls[1]
	}
}

func near(t *testing.T, got, want int64) {
	t.Helper()
	if got < want-2 || got > want+2 {
		t.Fatalf("offset %d s, want about %d s", got, want)
	}
}

func TestClockAheadAndBehind(t *testing.T) {
	for _, c := range []struct {
		name   string
		offset time.Duration
		want   int64
	}{
		// The host's time is behind: the clock is ahead.
		{"ahead", -2 * time.Minute, 120},
		{"behind", 5 * time.Minute, -300},
		{"right", 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			server := httptest.NewTLSServer(&timeServer{offset: c.offset})
			defer server.Close()
			s := testSettings(server)
			timeHosts(&s, map[string][2]string{"time.test": {server.URL + "/", "http://127.0.0.1:1/"}})
			network := &testNetwork{}
			result := clock(context.Background(), network, checkconfig.Config{TimeHosts: []string{"time.test"}}, s)
			if !result.Found || result.Source != server.URL+"/" {
				t.Fatalf("result %+v, want the time from %s", result, server.URL)
			}
			near(t, result.OffsetSeconds, c.want)
			if len(network.boundSockets()) == 0 {
				t.Fatal("the request did not go through the network")
			}
		})
	}
}

func TestClockFallsBackToHTTPOnACertificateError(t *testing.T) {
	secure := &timeServer{}
	plain := &timeServer{offset: -10 * time.Minute}
	tlsServer := httptest.NewTLSServer(secure)
	defer tlsServer.Close()
	httpServer := httptest.NewServer(plain)
	defer httpServer.Close()
	// The system roots do not know the test certificate: as a clock far off, the HTTPS handshake fails.
	s := testSettings(nil)
	timeHosts(&s, map[string][2]string{"time.test": {tlsServer.URL + "/", httpServer.URL + "/"}})
	result := clock(context.Background(), &testNetwork{}, checkconfig.Config{TimeHosts: []string{"time.test"}}, s)
	if !result.Found || result.Source != httpServer.URL+"/" {
		t.Fatalf("result %+v, want the time over HTTP", result)
	}
	near(t, result.OffsetSeconds, 600)
	if secure.hits.Load() != 0 {
		t.Fatal("the HTTPS server answered despite the certificate error")
	}
}

func TestClockGoesToTheNextHostOnOtherErrors(t *testing.T) {
	plain := &timeServer{}
	httpServer := httptest.NewServer(plain)
	defer httpServer.Close()
	next := httptest.NewTLSServer(&timeServer{offset: -time.Hour})
	defer next.Close()
	refused := httptest.NewServer(http.NotFoundHandler())
	refusedURL := refused.URL
	refused.Close()
	s := testSettings(next)
	timeHosts(&s, map[string][2]string{
		// Refused over HTTPS: no certificate error, so its plain HTTP is not asked.
		"down.test": {"https" + refusedURL[len("http"):] + "/", httpServer.URL + "/"},
		"time.test": {next.URL + "/", "http://127.0.0.1:1/"},
	})
	cfg := checkconfig.Config{TimeHosts: []string{"down.test", "time.test"}}
	result := clock(context.Background(), &testNetwork{}, cfg, s)
	if !result.Found || result.Source != next.URL+"/" {
		t.Fatalf("result %+v, want the time from the next host", result)
	}
	near(t, result.OffsetSeconds, 3600)
	if plain.hits.Load() != 0 {
		t.Fatal("plain HTTP was asked without a certificate error")
	}
}

func TestNoTimeSource(t *testing.T) {
	noDate := httptest.NewTLSServer(&timeServer{noDate: true})
	defer noDate.Close()
	s := testSettings(noDate)
	timeHosts(&s, map[string][2]string{
		"nodate.test": {noDate.URL + "/", "http://127.0.0.1:1/"},
		"down.test":   {"https://127.0.0.1:1/", "http://127.0.0.1:1/"},
	})
	for _, hosts := range [][]string{{"nodate.test", "down.test"}, nil} {
		result := clock(context.Background(), &testNetwork{}, checkconfig.Config{TimeHosts: hosts}, s)
		if result.Found {
			t.Fatalf("hosts %v: result %+v, want no time source", hosts, result)
		}
	}
}

func TestClockStopsAtOnceWhenCancelled(t *testing.T) {
	release := make(chan struct{})
	hanging := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer hanging.Close()
	defer close(release)
	s := testSettings(hanging)
	timeHosts(&s, map[string][2]string{"time.test": {hanging.URL + "/", hanging.URL + "/"}})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	started := time.Now()
	result := clock(ctx, &testNetwork{}, checkconfig.Config{TimeHosts: []string{"time.test", "time.test"}}, s)
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("the cancelled check took %v", elapsed)
	}
	if result.Found {
		t.Fatalf("result %+v from a cancelled check", result)
	}
}

// certServer is an HTTPS server whose certificate, trusted by the roots it gives, is valid for 127.0.0.1 from an hour
// ago to an hour ahead, as change makes it.
func certServer(t *testing.T, handler http.Handler, change func(*x509.Certificate)) (*httptest.Server, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "time test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	change(template)
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server, pool
}

func TestClockFallsBackToHTTPWhenTheCertificateIsOutOfTime(t *testing.T) {
	// As a clock far behind or far ahead sees a valid certificate.
	for name, change := range map[string]func(*x509.Certificate){
		"not yet valid": func(c *x509.Certificate) {
			c.NotBefore, c.NotAfter = time.Now().Add(time.Hour), time.Now().Add(2*time.Hour)
		},
		"expired": func(c *x509.Certificate) {
			c.NotBefore, c.NotAfter = time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour)
		},
	} {
		t.Run(name, func(t *testing.T) {
			secure := &timeServer{}
			plain := &timeServer{offset: -10 * time.Minute}
			httpServer := httptest.NewServer(plain)
			defer httpServer.Close()
			tlsServer, pool := certServer(t, secure, change)
			s := testSettings(nil)
			s.rootCAs = pool
			timeHosts(&s, map[string][2]string{"time.test": {tlsServer.URL + "/", httpServer.URL + "/"}})
			result := clock(context.Background(), &testNetwork{}, checkconfig.Config{TimeHosts: []string{"time.test"}}, s)
			if !result.Found || result.Source != httpServer.URL+"/" || secure.hits.Load() != 0 {
				t.Fatalf("result %+v, want the time over HTTP", result)
			}
			near(t, result.OffsetSeconds, 600)
		})
	}
}

func TestClockDoesNotFallBackOnAnotherName(t *testing.T) {
	plain := &timeServer{offset: -10 * time.Minute}
	httpServer := httptest.NewServer(plain)
	defer httpServer.Close()
	// Another server answered for the time host: a clock far off does not make that, so its plain HTTP is not asked.
	other, pool := certServer(t, &timeServer{}, func(c *x509.Certificate) {
		c.IPAddresses, c.DNSNames = nil, []string{"other.test"}
	})
	s := testSettings(nil)
	s.rootCAs = pool
	timeHosts(&s, map[string][2]string{"time.test": {other.URL + "/", httpServer.URL + "/"}})
	result := clock(context.Background(), &testNetwork{}, checkconfig.Config{TimeHosts: []string{"time.test"}}, s)
	if result.Found || plain.hits.Load() != 0 {
		t.Fatalf("result %+v, plain asked %d times: want no time source", result, plain.hits.Load())
	}
}

func TestClockWithoutANetwork(t *testing.T) {
	if result := Clock(context.Background(), nil, checkconfig.Config{TimeHosts: []string{"time.test"}}); result.Found {
		t.Fatalf("result %+v without a network", result)
	}
}
