package crownauto

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"ThroneCore/crown/selector"

	"github.com/sagernet/sing-box/adapter"
	E "github.com/sagernet/sing/common/exceptions"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// downloadFunc checks a server with a download through detour (selector.CheckDownload): whether the data, and an answer
// of the host unless it is "", came or stopped on the way. It must return by the deadline of ctx.
type downloadFunc func(ctx context.Context, detour adapter.Outbound, check selector.CheckDownload) selector.Download

// downloadSize is more than the filters that freeze a connection after its first bytes let through (about 16-20 KB, the
// handshake included).
const downloadSize = 64 << 10

// downloadIdle is how long a download may stand still before it counts as frozen: a slow network still brings something.
const downloadIdle = 4 * time.Second

// downloadLinks are the sources, the next one tried when one refuses or does not answer at all: static files of a fixed
// version, larger than downloadSize. The first one is on the host of defaultLink, so where the checks pass it is there.
var downloadLinks = []string{
	"https://www.gstatic.com/firebasejs/10.12.0/firebase-firestore.js",
	"https://cdn.jsdelivr.net/npm/three@0.160.0/build/three.min.js",
}

// downloadCheck is the check of crown-auto-selector for a server whose traffic went silent.
func downloadCheck(ctx context.Context, detour adapter.Outbound, check selector.CheckDownload) selector.Download {
	answered := make(chan selector.Download, 1)
	if check.Host == "" {
		answered <- selector.DownloadCame
	} else {
		go func() { answered <- handshakeCheck(ctx, detour, check.Host) }()
	}
	links := slices.Clone(downloadLinks)
	if check.Again {
		slices.Reverse(links)
	}
	found := selector.DownloadUnknown
	for _, link := range links {
		var started bool
		if found, started = fetch(ctx, detour, link); started || ctx.Err() != nil {
			break
		}
	}
	answer := <-answered
	if found != selector.DownloadCame {
		return found
	}
	// A server that lets the data through but not the host's answer freezes too, for the one who waits for that host. One
	// through which the host refuses has not shown that it answers there.
	if answer == selector.DownloadFroze {
		return selector.DownloadMute
	}
	return answer
}

// fetch loads downloadSize bytes of link through detour. started: something came from the source, so another one would
// say no more, unless this one refused.
func fetch(ctx context.Context, detour adapter.Outbound, link string) (found selector.Download, started bool) {
	p, ctx := newPulse(ctx)
	defer p.stop()
	client := probeClient(ctx, &pulsedOutbound{Outbound: detour, pulse: p})
	client.Transport.(*http.Transport).DisableCompression = true
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return selector.DownloadUnknown, false
	}
	request.Header.Set("Range", "bytes=0-65535")
	response, err := client.Do(request)
	if err != nil {
		found = p.verdict(err)
		return found, found != selector.DownloadUnknown && p.beats.Load() > 0
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusPartialContent && response.StatusCode != http.StatusOK {
		return selector.DownloadUnknown, false
	}
	if n, err := io.CopyN(io.Discard, response.Body, downloadSize); err != nil && (p.frozen.Load() || n < downloadSize/2) {
		return p.verdict(err), true
	}
	return selector.DownloadCame, true
}

// siteFunc asks host through detour (selector.CheckSite): DownloadFroze when nothing came back. It must return by the
// deadline of ctx.
type siteFunc func(ctx context.Context, detour adapter.Outbound, host string) selector.Download

// handshakeCheck starts a TLS handshake with host through detour: any answer will do.
func handshakeCheck(ctx context.Context, detour adapter.Outbound, host string) selector.Download {
	p, ctx := newPulse(ctx)
	defer p.stop()
	conn, err := (&pulsedOutbound{Outbound: detour, pulse: p}).DialContext(ctx, N.NetworkTCP, M.ParseSocksaddrHostPort(host, 443))
	if err != nil {
		return p.verdict(err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	// Nothing is sent over the connection, so who answers does not matter.
	err = tls.Client(conn, &tls.Config{ServerName: host, InsecureSkipVerify: true}).HandshakeContext(ctx)
	if p.beats.Load() > 0 {
		return selector.DownloadCame
	}
	return p.verdict(err)
}

// pulse notices when the connections of a check bring nothing for downloadIdle, and ends the check then.
type pulse struct {
	timer  *time.Timer
	cancel context.CancelFunc
	beats  atomic.Int64
	frozen atomic.Bool
	parent context.Context
}

func newPulse(ctx context.Context) (*pulse, context.Context) {
	p := &pulse{parent: ctx}
	ctx, p.cancel = context.WithCancel(ctx)
	p.timer = time.AfterFunc(downloadIdle, func() {
		p.frozen.Store(true)
		p.cancel()
	})
	return p, ctx
}

func (p *pulse) beat() {
	p.beats.Add(1)
	p.timer.Reset(downloadIdle)
}

func (p *pulse) stop() {
	p.timer.Stop()
	p.cancel()
}

// verdict is what a check that ended with err found.
func (p *pulse) verdict(err error) selector.Download {
	switch {
	case p.frozen.Load():
		return selector.DownloadFroze
	case E.IsMulti(p.parent.Err(), context.DeadlineExceeded) && p.beats.Load() > 0:
		return selector.DownloadCame // out of time, and still coming
	default:
		return selector.DownloadUnknown
	}
}

// pulsedOutbound tells pulse of every byte that comes through Outbound.
type pulsedOutbound struct {
	adapter.Outbound
	pulse *pulse
}

func (o *pulsedOutbound) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	conn, err := o.Outbound.DialContext(ctx, network, destination)
	if err != nil {
		return nil, err
	}
	return &pulsedConn{Conn: conn, pulse: o.pulse}, nil
}

type pulsedConn struct {
	net.Conn
	pulse *pulse
}

func (c *pulsedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.pulse.beat()
	}
	return n, err
}
