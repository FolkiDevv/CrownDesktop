// Package prober runs the requests of a network check (design.md D6, traffic-modes «Проверка в обход туннеля»):
// HTTPS HEAD to every address of the configuration, all at once, through the physical network, past the VPN. Only
// the fixed address, a neutral User-Agent and the standard headers go out: no cookies, no cache, no identifiers
// (traffic-modes «Приватность проверок»). Any HTTP answer means reachable; redirects are not followed, so nothing but
// the configured address is asked.
//
// Names are looked up with the network's own DNS servers; when they give no answer quickly, with the whitelisted DNS
// servers of the configuration (whitelistDns, plain ones only) over the same network, so a network whose own DNS is
// broken is not taken for one without internet. The resolver of the OS is never asked: with the Tun up its queries
// would go into the tunnel.
//
// It ports S/regime/NetworkProber.kt and the fallback DNS of S/regime/BoundNetwork.kt of FolkiDevv/Crown (ADR 0003).
package prober

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"time"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/regime"

	"github.com/sagernet/sing/common/control"
)

const (
	// Timeout is the connect and read timeout of one request (design.md D6).
	Timeout = 4 * time.Second
	// Deadline ends one request, the name lookup included, at the latest.
	Deadline = 8 * time.Second
	// LookupBudget bounds the name lookup of one request, so the connection keeps time within Deadline.
	LookupBudget = 4 * time.Second
	// NetworkDNSWait is how long the network's own DNS servers may take before the whitelisted servers are asked.
	NetworkDNSWait = 1500 * time.Millisecond
	// FallbackDNSWait is how long one question to a whitelisted DNS server waits for its answer.
	FallbackDNSWait = 1500 * time.Millisecond
	// MaxFallbackServers is how many plain whitelistDns servers one lookup asks at most.
	MaxFallbackServers = 4
	// UserAgent is neutral: Go's default names the library.
	UserAgent = "Mozilla/5.0"
)

// Network is the physical network a check runs on; Physical gives the real one.
type Network interface {
	// Control binds a socket to the network, past the Tun. Once the network is gone it fails with an error that
	// regime.IsNetworkGone recognizes.
	Control() control.Func
	// DNSServers are the network's own DNS servers (port 53); none when unknown.
	DNSServers() []netip.Addr
	// Alive reports whether the network is still there.
	Alive() bool
}

// Physical is the physical network h of netwatch. mark is the output mark of the TUN under auto_redirect on Linux
// (0: none; no other OS uses it): without it nftables still sends the bound sockets into the TUN.
func Physical(h netwatch.Handle, mark uint32) Network { return physical{handle: h, mark: mark} }

type physical struct {
	handle netwatch.Handle
	mark   uint32
}

func (p physical) Control() control.Func {
	bind := netwatch.Control(p.handle)
	if p.mark == 0 {
		return bind
	}
	// As internal/rpc's scanEgress.
	return control.Append(bind, control.RoutingMark(p.mark))
}

func (p physical) DNSServers() []netip.Addr { return netwatch.DNSServers(p.handle) }
func (p physical) Alive() bool              { return netwatch.Alive(p.handle) }

// String names the network for the log: its interface, index and gateways (netwatch.Describe).
func (p physical) String() string { return netwatch.Describe(p.handle) }

// Result is what one check found.
type Result struct {
	Allowed, Blocked []regime.ProbeOutcome
	Elapsed          time.Duration
	// LinkLost: the network was gone by the end of the check.
	LinkLost bool
}

// Regime classifies the answers.
func (r Result) Regime() regime.Regime { return regime.Classify(r.Allowed, r.Blocked) }

// Inconclusive reports whether the network went away during the check: the answers are partial and prove nothing.
func (r Result) Inconclusive() bool { return r.LinkLost || regime.Inconclusive(r.Allowed, r.Blocked) }

// Partial reports whitelists found while some allowed address did not answer either: worth a second look before
// applying.
func (r Result) Partial() bool {
	return r.Regime() == regime.Whitelist && slices.ContainsFunc(r.Allowed, func(o regime.ProbeOutcome) bool {
		return !o.Reachable()
	})
}

// Summary is the line of the check for the log.
func (r Result) Summary() string {
	all := slices.Concat(r.Allowed, r.Blocked)
	counts := fmt.Sprintf("allowed %d/%d, blocked %d/%d reachable",
		count(r.Allowed, regime.Reachable), len(r.Allowed), count(r.Blocked, regime.Reachable), len(r.Blocked))
	if skipped := count(all, regime.Skipped); skipped > 0 {
		counts += fmt.Sprintf(", %d not awaited", skipped)
	}
	switch gone := count(all, regime.NetworkGone); {
	case gone > 0:
		return fmt.Sprintf("%s, %d failed as the network went away", counts, gone)
	case r.LinkLost:
		return counts + ", the network was gone at the end"
	default:
		return counts
	}
}

func count(outcomes []regime.ProbeOutcome, outcome regime.ProbeOutcome) int {
	n := 0
	for _, o := range outcomes {
		if o == outcome {
			n++
		}
	}
	return n
}

// Probe checks network with the addresses of cfg; cancelling ctx aborts the requests. With stopAtNormal (the watcher)
// the first blocked address that answers ends the check as Normal and the other requests are not awaited
// (regime.RunRound); without it («Починка», which counts the answers) every request is awaited.
func Probe(ctx context.Context, network Network, cfg checkconfig.Config, stopAtNormal bool) Result {
	return probe(ctx, network, cfg, stopAtNormal, defaults)
}

// settings are the times of a check; the tests shorten them.
type settings struct {
	connectTimeout, readTimeout, deadline, lookupBudget, networkDNSWait, fallbackDNSWait time.Duration
	// dnsPort is the port of the network's own DNS servers.
	dnsPort uint16
	// rootCAs replaces the system roots when set (tests).
	rootCAs *x509.CertPool
}

var defaults = settings{
	connectTimeout:  Timeout,
	readTimeout:     Timeout,
	deadline:        Deadline,
	lookupBudget:    LookupBudget,
	networkDNSWait:  NetworkDNSWait,
	fallbackDNSWait: FallbackDNSWait,
	dnsPort:         53,
}

func probe(ctx context.Context, network Network, cfg checkconfig.Config, stopAtNormal bool, s settings) Result {
	p := newProber(network, fallbackServers(cfg.WhitelistDNS), s)
	defer p.close()
	start := time.Now()
	allowed, blocked := regime.RunRound(ctx, cfg.ProbesAllowed, cfg.ProbesBlocked, stopAtNormal, p.request)
	return Result{Allowed: allowed, Blocked: blocked, Elapsed: time.Since(start), LinkLost: !network.Alive()}
}

// prober is the HTTP client of one check, bound to its network.
type prober struct {
	network   Network
	resolver  *resolver
	transport *http.Transport
	client    *http.Client
	s         settings
}

func newProber(network Network, servers []netip.AddrPort, s settings) *prober {
	p := &prober{network: network, resolver: &resolver{network: network, servers: servers, s: s}, s: s}
	p.transport = &http.Transport{
		// Straight over the network: never a proxy, HTTP(S)_PROXY included.
		Proxy:                 nil,
		DialContext:           p.dial,
		TLSClientConfig:       &tls.Config{RootCAs: s.rootCAs},
		TLSHandshakeTimeout:   s.readTimeout,
		ResponseHeaderTimeout: s.readTimeout,
		ForceAttemptHTTP2:     true,
		// Every address is asked once; nothing outlives the check.
		DisableKeepAlives: true,
	}
	p.client = &http.Client{
		Transport: p.transport,
		// No Jar: no cookies. Go keeps no HTTP cache.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return p
}

func (p *prober) close() { p.transport.CloseIdleConnections() }

// request asks one address and tells what came of it.
func (p *prober) request(ctx context.Context, address string) regime.ProbeOutcome {
	ctx, cancel := context.WithTimeout(ctx, p.s.deadline)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, address, nil)
	if err != nil {
		return regime.Unreachable
	}
	request.Header.Set("User-Agent", UserAgent)
	response, err := p.client.Do(request)
	if err == nil {
		response.Body.Close()
		return regime.Reachable
	}
	switch {
	case regime.IsNetworkGone(err):
		return regime.NetworkGone
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || isTimeout(err):
		return regime.Timeout
	default:
		return regime.Unreachable
	}
}

// dial connects to the addresses of the name in turn, through the network, until one accepts. The error of the first
// address is the one returned, as OkHttp does: A records come first, and an IPv6 address on a network without IPv6
// fails as unreachable, which is no news about the network.
func (p *prober) dial(ctx context.Context, _, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addresses, err := p.resolver.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	var first error
	for _, ip := range addresses {
		dialer := net.Dialer{Timeout: p.s.connectTimeout, Control: p.network.Control()}
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		if first == nil {
			first = err
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, first
}

func isTimeout(err error) bool {
	var netErr net.Error
	return errors.Is(err, os.ErrDeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout()
}
