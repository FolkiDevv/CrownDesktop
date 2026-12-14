package crownauto

import (
	"bytes"
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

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
}

func newServer(tag string) *server { return &server{tag: tag, checkOK: true, dialOK: true} }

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
	return nil, E.New("no udp in the fake")
}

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
