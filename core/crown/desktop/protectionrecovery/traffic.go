package protectionrecovery

import (
	"context"
	"crypto/rand"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// Only the independently qualified endpoint may answer. It must check
// selected relay egress and issue a one-use challenge bound to this request.
// Its authoritative DNS zone returns that challenge via the approved resolver.
// No system proxy, ambient proxy variables, redirects or bootstrap DNS.
type witness struct {
	IPv4, IPv6   netip.Addr
	Server, Zone string
}

func (w witness) prove(ctx context.Context, ipv6 bool) error {
	if w.Server == "" || w.Zone == "" || !w.IPv4.Is4() || ipv6 && !w.IPv6.Is6() {
		return errUnsafe
	}
	addresses := []netip.Addr{w.IPv4}
	if ipv6 {
		addresses = append(addresses, w.IPv6)
	}
	for _, ip := range addresses {
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is4In6() {
			return errUnsafe
		}
		nonce := strings.ToLower(rand.Text())
		req, err := http.NewRequestWithContext(ctx, "GET", "https://"+w.Server+"/tunnel/"+nonce, nil)
		if err != nil {
			return errUnsafe
		}
		dial := &net.Dialer{Timeout: 2 * time.Second}
		tr := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 4096,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dial.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), "443"))
			}}
		resp, err := tr.RoundTrip(req)
		if err != nil {
			return errUnsafe
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 129))
		resp.Body.Close()
		token, ok := strings.CutPrefix(string(body), nonce+".")
		if err != nil || resp.StatusCode != 200 || !ok || len(token) != 64 {
			return errUnsafe
		}
		// Ask resolved's local stub, exercising the actual per-link DNS policy.
		resolver := &net.Resolver{PreferGo: true, StrictErrors: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dial.DialContext(ctx, network, "127.0.0.53:53")
		}}
		txt, err := resolver.LookupTXT(ctx, nonce+"."+w.Zone+".")
		if err != nil || len(txt) != 1 || txt[0] != token {
			return errUnsafe
		}
	}
	return nil
}
