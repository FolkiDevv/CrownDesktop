package crownauto

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"time"

	"github.com/sagernet/sing-box/adapter"
	E "github.com/sagernet/sing/common/exceptions"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/common/ntp"
)

// defaultLink is the check of a crown-auto-selector without url, as auto-selector's.
const defaultLink = "https://www.gstatic.com/generate_204"

// firstByteURLTest is the check of crown-auto-selector (#206): one request to link through detour, timed from the moment
// the request is written to its first byte of answer. With an https link (the default) the handshakes with the server
// and with link come before that and stay out of the latency, as auto-selector keeps them out with a second request on
// the same connection, at half the requests. With an http link the server's connect to link is in it.
func firstByteURLTest(ctx context.Context, link string, detour adapter.Outbound) (time.Duration, error) {
	if link == "" {
		link = defaultLink
	}
	client := probeClient(ctx, detour)
	defer client.CloseIdleConnections()
	// The transport calls the hooks from its own goroutines, and WroteRequest may even come after Do returned.
	var wrote, first atomic.Int64
	trace := &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				wrote.Store(time.Now().UnixNano())
			}
		},
		GotFirstResponseByte: func() { first.CompareAndSwap(0, time.Now().UnixNano()) },
	}
	request, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, link, nil)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	response.Body.Close()
	if response.StatusCode >= http.StatusBadRequest {
		return 0, E.New("unexpected status: ", response.Status)
	}
	// A hook that did not come in time (WroteRequest late, a transport that does not trace): from the start of Do.
	from, to := wrote.Load(), first.Load()
	if to == 0 {
		to = time.Now().UnixNano()
	}
	if from == 0 || to < from {
		from = start.UnixNano()
	}
	return max(time.Duration(to-from), time.Microsecond), nil
}

// probeClient is the HTTP client of a check through detour.
func probeClient(ctx context.Context, detour adapter.Outbound) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return detour.DialContext(ctx, N.NetworkTCP, M.ParseSocksaddr(addr))
			},
			TLSClientConfig: &tls.Config{
				Time:    ntp.TimeFuncFromContext(ctx),
				RootCAs: adapter.RootPoolFromContext(ctx),
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
