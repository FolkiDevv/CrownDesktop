package prober

import (
	"context"
	"crypto/x509"
	"net/http"
	"net/netip"

	"ThroneCore/crown/checkconfig"
)

// Client sends the requests of a check other than the probes (the time and DNS-over-HTTPS of «Починка») the way the
// probes go: through the network, its names looked up with the network's own DNS and then the whitelisted DNS of the
// configuration, never through a proxy, with no cookies, no redirects followed and the neutral User-Agent.
// NetworkProber.client of Kotlin. Close it when the check is done.
type Client struct{ p *prober }

// NewClient is a Client of network. rootCAs replaces the system roots when not nil (tests).
func NewClient(network Network, cfg checkconfig.Config, rootCAs *x509.CertPool) *Client {
	s := defaults
	s.rootCAs = rootCAs
	return &Client{p: newProber(network, fallbackServers(cfg.WhitelistDNS), s)}
}

// Do sends request with the neutral User-Agent. The context of request bounds it; the transport's own connect and
// read timeouts apply too.
func (c *Client) Do(request *http.Request) (*http.Response, error) {
	request.Header.Set("User-Agent", UserAgent)
	return c.p.client.Do(request)
}

// Lookup finds the addresses of host as the requests do, A records first, within LookupBudget. An IP address is its
// own answer.
func (c *Client) Lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	return c.p.resolver.lookup(ctx, host)
}

// Close drops what the client keeps open.
func (c *Client) Close() { c.p.close() }
