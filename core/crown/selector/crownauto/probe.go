package crownauto

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/sagernet/sing-box/adapter"
	E "github.com/sagernet/sing/common/exceptions"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/common/ntp"
)

// defaultLink is the check of a crown-auto-selector without url, as auto-selector's.
const defaultLink = "https://www.gstatic.com/generate_204"

// probeDrainLimit caps what a check reads of an answer, so the connection can carry the second request.
const probeDrainLimit = 64 * 1024

// warmURLTest is the check of auto-selector, as it is today (ADR 0013): two requests to link through detour on one
// connection, timed on the second, so the handshake with the server stays out of the latency.
func warmURLTest(ctx context.Context, link string, detour adapter.Outbound) (time.Duration, error) {
	if link == "" {
		link = defaultLink
	}
	client := http.Client{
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
	defer client.CloseIdleConnections()
	if _, err := timeRequest(ctx, &client, link); err != nil {
		return 0, err
	}
	return timeRequest(ctx, &client, link)
}

func timeRequest(ctx context.Context, client *http.Client, link string) (time.Duration, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	delay := time.Since(start)
	// The transport reuses a connection only once its body was read to the end.
	_, _ = io.CopyN(io.Discard, response.Body, probeDrainLimit)
	response.Body.Close()
	if response.StatusCode >= http.StatusBadRequest {
		return 0, E.New("unexpected status: ", response.Status)
	}
	return delay, nil
}
