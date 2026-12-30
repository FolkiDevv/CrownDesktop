package crownauto

import (
	"bytes"
	"context"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/selector"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	E "github.com/sagernet/sing/common/exceptions"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"
)

// server is a fake member: its checks and its dials answer or fail as the test sets.
type server struct {
	tag     string
	tcpOnly bool // set before the box starts

	access  sync.Mutex
	checkOK bool
	dialOK  bool
	checks  int
	conns   []net.Conn
	// udpOK: its UDP checks pass and its UDP flows echo what they get; packets are the flows opened through it.
	udpOK   bool
	packets []*fakePacket
	// noQUIC: QUIC does not pass through it. freezes: a download through it freezes; asked are the hosts of the downloads,
	// and mute is a site that does not answer through it.
	noQUIC, freezes bool
	asked           []string
	mute            string
	// listenDelay: opening a UDP flow through it takes that long.
	listenDelay time.Duration
}

func newServer(tag string) *server {
	return &server{tag: tag, checkOK: true, dialOK: true, udpOK: true}
}

func (s *server) setUDP(ok bool) {
	s.access.Lock()
	s.udpOK = ok
	s.access.Unlock()
}

func (s *server) freeze(on bool) {
	s.access.Lock()
	s.freezes = on
	s.access.Unlock()
}

func (s *server) flows() []*fakePacket {
	s.access.Lock()
	defer s.access.Unlock()
	return append([]*fakePacket(nil), s.packets...)
}

func (s *server) set(checkOK, dialOK bool) {
	s.access.Lock()
	s.checkOK, s.dialOK = checkOK, dialOK
	s.access.Unlock()
}

func (s *server) checked() int {
	s.access.Lock()
	defer s.access.Unlock()
	return s.checks
}

func (s *server) Type() string { return "fake" }
func (s *server) Tag() string  { return s.tag }
func (s *server) Network() []string {
	if s.tcpOnly {
		return []string{N.NetworkTCP}
	}
	return []string{N.NetworkTCP, N.NetworkUDP}
}

func (s *server) Dependencies() []string { return nil }

func (s *server) DialContext(context.Context, string, M.Socksaddr) (net.Conn, error) {
	s.access.Lock()
	defer s.access.Unlock()
	if !s.dialOK {
		return nil, E.New(s.tag, " refused")
	}
	local, remote := net.Pipe()
	s.conns = append(s.conns, remote)
	return local, nil
}

func (s *server) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) {
	s.access.Lock()
	delay := s.listenDelay
	s.access.Unlock()
	time.Sleep(delay)
	s.access.Lock()
	defer s.access.Unlock()
	if !s.dialOK {
		return nil, E.New(s.tag, " refused")
	}
	p := &fakePacket{server: s, in: make(chan []byte, 64), done: make(chan struct{})}
	s.packets = append(s.packets, p)
	return p, nil
}

// udpCheck is the runner's UDP check over fake servers.
func udpCheck(_ context.Context, detour adapter.Outbound) error {
	s := detour.(*server)
	s.access.Lock()
	defer s.access.Unlock()
	if !s.udpOK {
		return E.New(s.tag, " no UDP")
	}
	return nil
}

// quicPasses is the runner's QUIC check over fake servers.
func quicPasses(_ context.Context, detour adapter.Outbound) error {
	s := detour.(*server)
	s.access.Lock()
	defer s.access.Unlock()
	if s.noQUIC {
		return E.New(s.tag, " no QUIC")
	}
	return nil
}

// download is the runner's download check over fake servers, at once.
func download(_ context.Context, detour adapter.Outbound, check selector.CheckDownload) selector.Download {
	s := detour.(*server)
	s.access.Lock()
	defer s.access.Unlock()
	s.asked = append(s.asked, check.Host)
	switch {
	case s.freezes:
		return selector.DownloadFroze
	case check.Host != "" && check.Host == s.mute:
		return selector.DownloadMute
	}
	return selector.DownloadCame
}

// asksSite is the runner's check of a site over fake servers, at once.
func asksSite(_ context.Context, detour adapter.Outbound, host string) selector.Download {
	s := detour.(*server)
	s.access.Lock()
	defer s.access.Unlock()
	if host == s.mute {
		return selector.DownloadFroze
	}
	return selector.DownloadCame
}

// fakePacket is a UDP flow through a fake server: it echoes every datagram while its server's UDP works.
type fakePacket struct {
	server *server
	in     chan []byte
	done   chan struct{}
	once   sync.Once

	access   sync.Mutex
	written  int
	deadline time.Time
}

func (p *fakePacket) ReadFrom(b []byte) (int, net.Addr, error) {
	p.access.Lock()
	deadline := p.deadline
	p.access.Unlock()
	var timeout <-chan time.Time
	if !deadline.IsZero() {
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		timeout = timer.C
	}
	select {
	case d := <-p.in:
		return copy(b, d), destination.UDPAddr(), nil
	case <-p.done:
		return 0, nil, net.ErrClosed
	case <-timeout:
		return 0, nil, os.ErrDeadlineExceeded
	}
}

func (p *fakePacket) WriteTo(b []byte, _ net.Addr) (int, error) {
	select {
	case <-p.done:
		return 0, net.ErrClosed
	default:
	}
	p.access.Lock()
	p.written++
	p.access.Unlock()
	p.server.access.Lock()
	echo := p.server.udpOK
	p.server.access.Unlock()
	if echo {
		select {
		case p.in <- append([]byte(p.server.tag+" "), b...):
		default:
		}
	}
	return len(b), nil
}

func (p *fakePacket) wrote() int {
	p.access.Lock()
	defer p.access.Unlock()
	return p.written
}

func (p *fakePacket) isClosed() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *fakePacket) Close() error {
	p.once.Do(func() { close(p.done) })
	return nil
}
func (p *fakePacket) LocalAddr() net.Addr { return &net.UDPAddr{} }
func (p *fakePacket) SetDeadline(t time.Time) error {
	return p.SetReadDeadline(t)
}
func (p *fakePacket) SetReadDeadline(t time.Time) error {
	p.access.Lock()
	p.deadline = t
	p.access.Unlock()
	return nil
}
func (p *fakePacket) SetWriteDeadline(time.Time) error { return nil }

// probe is the runner's check over fake servers: at once, 50 ms for every server that answers.
func probe(_ context.Context, _ string, detour adapter.Outbound) (time.Duration, error) {
	s := detour.(*server)
	s.access.Lock()
	defer s.access.Unlock()
	s.checks++
	if !s.checkOK {
		return 0, E.New(s.tag, " silent")
	}
	return 50 * time.Millisecond, nil
}

// manager is the outbound manager of a fake box.
type manager struct{ outbounds map[string]adapter.Outbound }

func (m *manager) Start(adapter.StartStage, *adapter.Scope) error { return nil }
func (m *manager) Outbounds() []adapter.Outbound {
	var list []adapter.Outbound
	for _, o := range m.outbounds {
		list = append(list, o)
	}
	return list
}
func (m *manager) Outbound(tag string) (adapter.Outbound, bool) {
	o, ok := m.outbounds[tag]
	return o, ok
}
func (m *manager) Default() adapter.Outbound { return nil }
func (m *manager) Create(context.Context, adapter.Router, log.ContextLogger, string, string, any) error {
	return E.New("not in the fake")
}

// testBox is a box of fake servers and crown-auto-selectors over them.
type testBox struct {
	t       *testing.T
	ctx     context.Context
	manager *manager
	servers map[string]*server
	groups  []*Outbound
	logs    *logBuffer
	factory log.ObservableFactory
}

// logBuffer keeps what the selectors of a test box log, as the app's log would show it.
type logBuffer struct {
	access sync.Mutex
	buffer bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.access.Lock()
	defer l.access.Unlock()
	return l.buffer.Write(p)
}

func (l *logBuffer) String() string {
	l.access.Lock()
	defer l.access.Unlock()
	return l.buffer.String()
}

// logged tells whether the selectors logged a line with text.
func (b *testBox) logged(text string) bool { return strings.Contains(b.logs.String(), text) }

func newTestBox(t *testing.T, servers ...string) *testBox {
	b := &testBox{t: t, manager: &manager{outbounds: map[string]adapter.Outbound{}}, servers: map[string]*server{}, logs: &logBuffer{}}
	b.ctx = service.ContextWithDefaultRegistry(context.Background())
	// A real logger, not a NOP one: it formats every line, as the app's does.
	b.factory = log.NewDefaultFactory(b.ctx, log.Formatter{BaseTime: time.Now(), DisableColors: true}, b.logs, "", nil, false)
	if err := b.factory.Start(); err != nil { // until Start it keeps the lines back
		t.Fatal(err)
	}
	service.MustRegister[adapter.OutboundManager](b.ctx, b.manager)
	for _, tag := range servers {
		s := newServer(tag)
		b.servers[tag] = s
		b.manager.outbounds[tag] = s
	}
	return b
}

// add builds a crown-auto-selector over options; its runner checks with probe.
func (b *testBox) add(tag string, options Options) *Outbound {
	b.t.Helper()
	created, err := New(b.ctx, nil, b.factory.NewLogger("outbound/"+Type+"["+tag+"]"), tag, options)
	if err != nil {
		b.t.Fatal(err)
	}
	o := created.(*Outbound)
	o.runner.probe = probe
	o.runner.udpCheck = udpCheck
	o.runner.quicCheck = quicPasses
	o.runner.download = download
	o.runner.site = asksSite
	b.manager.outbounds[tag] = o
	b.groups = append(b.groups, o)
	return o
}

// start runs the start stages of every crown-auto-selector, as the box does, and closes them at the end of the test.
func (b *testBox) start() {
	b.t.Helper()
	for _, stage := range []adapter.StartStage{adapter.StartStateStart, adapter.StartStateStarted} {
		for _, o := range b.groups {
			if err := o.Start(stage, nil); err != nil {
				b.t.Fatal(err)
			}
		}
	}
	b.t.Cleanup(func() {
		for _, o := range b.groups {
			o.Close()
		}
	})
}

// eventually waits up to two seconds for ok: the checks of the fake servers answer at once, but in goroutines.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("not within 2 s: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func stateOf(t *testing.T, o *Outbound, tag string) string {
	t.Helper()
	for _, m := range o.Status().Members {
		if m.Tag == tag {
			return m.State
		}
	}
	t.Fatalf("no member %s", tag)
	return ""
}

// closed reports whether conn was closed: a read of a closed pipe fails at once.
func closed(conn net.Conn) bool {
	conn.SetReadDeadline(time.Now().Add(time.Millisecond))
	_, err := conn.Read(make([]byte, 1))
	return err != nil && !isTimeout(err)
}

func isTimeout(err error) bool {
	netErr, ok := err.(net.Error)
	return ok && netErr.Timeout()
}
