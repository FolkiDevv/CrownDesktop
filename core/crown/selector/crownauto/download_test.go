package crownauto

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"ThroneCore/crown/selector"

	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	E "github.com/sagernet/sing/common/exceptions"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// webServer is a server with a web site behind it: a connection through it brings what the site sends, up to lets bytes.
type webServer struct {
	*server
	listener *pipeListener
	lets     int64            // 0: everything
	refuses  map[string]bool  // hosts a connection to fails
	silent   map[string]bool  // hosts that take a connection and never answer
	slow     time.Duration    // before every read
	dials    map[string]int32 // under server.access
}

func (s *webServer) DialContext(ctx context.Context, _ string, to M.Socksaddr) (net.Conn, error) {
	host := to.AddrString()
	s.access.Lock()
	s.dials[host]++
	s.access.Unlock()
	if s.refuses[host] {
		return nil, E.New("refused")
	}
	local, remote := net.Pipe()
	if s.silent[host] {
		go io.Copy(io.Discard, remote)
		return local, nil
	}
	s.listener.conns <- remote
	return &limitedConn{Conn: local, left: s.lets, unlimited: s.lets == 0, slow: s.slow, done: make(chan struct{})}, nil
}

// limitedConn stops for good after left bytes from the server.
type limitedConn struct {
	net.Conn
	left      int64
	unlimited bool
	slow      time.Duration
	closed    atomic.Bool
	done      chan struct{}
}

func (c *limitedConn) Read(b []byte) (int, error) {
	select {
	case <-time.After(c.slow):
	case <-c.done:
		return 0, net.ErrClosed
	}
	if !c.unlimited {
		if c.left == 0 {
			<-c.done
			return 0, net.ErrClosed
		}
		b = b[:min(int64(len(b)), c.left)]
	}
	n, err := c.Conn.Read(b)
	c.left -= int64(n)
	return n, err
}

func (c *limitedConn) Close() error {
	if !c.closed.Swap(true) {
		close(c.done)
	}
	return c.Conn.Close()
}

type pipeListener struct {
	conns chan net.Conn
	done  chan struct{}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l *pipeListener) Close() error   { close(l.done); return nil }
func (l *pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

func TestDownloadCheck(t *testing.T) {
	links := downloadLinks
	downloadLinks = []string{"http://one.test/file", "http://two.test/file"}
	t.Cleanup(func() { downloadLinks = links })
	for name, c := range map[string]struct {
		server webServer
		status int
		host   string
		again  bool // the last one froze
		want   selector.Download
		within time.Duration
		two    bool // the second source is asked too
	}{
		"comes":                       {want: selector.DownloadCame, within: time.Second},
		"freezes after 16 KB":         {server: webServer{lets: 16 << 10}, want: selector.DownloadFroze, within: 5 * time.Second},
		"freezes after 42 KB":         {server: webServer{lets: 42000}, want: selector.DownloadFroze, within: 5 * time.Second},
		"the second source first":     {server: webServer{silent: map[string]bool{"one.test": true}}, again: true, want: selector.DownloadCame, within: time.Second, two: true},
		"the sources lead elsewhere":  {status: http.StatusFound, want: selector.DownloadUnknown, within: time.Second, two: true},
		"nothing at all comes":        {server: webServer{silent: map[string]bool{"one.test": true, "two.test": true}}, want: selector.DownloadFroze, within: 9 * time.Second, two: true},
		"the first source is silent":  {server: webServer{silent: map[string]bool{"one.test": true}}, want: selector.DownloadCame, within: 5 * time.Second, two: true},
		"the first source is refused": {server: webServer{refuses: map[string]bool{"one.test": true}}, want: selector.DownloadCame, within: time.Second, two: true},
		"every source is refused":     {server: webServer{refuses: map[string]bool{"one.test": true, "two.test": true}}, want: selector.DownloadUnknown, within: time.Second, two: true},
		"the sources have no file":    {status: http.StatusNotFound, want: selector.DownloadUnknown, within: time.Second, two: true},
		"slow, but it comes":          {server: webServer{slow: 3 * time.Second}, want: selector.DownloadCame, within: 16 * time.Second},
		"the host never answers":      {server: webServer{silent: map[string]bool{"site.test": true}}, host: "site.test", want: selector.DownloadMute, within: 5 * time.Second},
		"the host answers":            {host: "site.test", want: selector.DownloadCame, within: time.Second},
		"the host refuses":            {server: webServer{refuses: map[string]bool{"site.test": true}}, host: "site.test", want: selector.DownloadUnknown, within: time.Second},
		"an address answers":          {host: "192.0.2.1", want: selector.DownloadCame, within: time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := c.server
				s.server, s.dials = newServer("a"), map[string]int32{}
				s.listener = &pipeListener{conns: make(chan net.Conn), done: make(chan struct{})}
				site := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if c.status != 0 {
						w.WriteHeader(c.status)
						return
					}
					if r.Header.Get("Range") != "bytes=0-65535" {
						t.Errorf("asked for %q", r.Header.Get("Range"))
					}
					w.WriteHeader(http.StatusPartialContent)
					w.Write(make([]byte, downloadSize))
				})}
				go site.Serve(s.listener)
				defer site.Close()
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				start := time.Now()
				if got := downloadCheck(ctx, &s, selector.CheckDownload{Host: c.host, Again: c.again}); got != c.want {
					t.Errorf("found %v, want %v", got, c.want)
				}
				if took := time.Since(start); took > c.within {
					t.Errorf("took %v", took)
				}
				s.access.Lock()
				defer s.access.Unlock()
				if two := s.dials["two.test"] > 0; two != c.two {
					t.Errorf("the second source asked: %v", two)
				}
			})
		})
	}
}

// quicServer is a server QUIC may pass through: the target answers a version nobody speaks with those it does.
type quicServer struct {
	*server
	passes map[string]bool // by the host of the target
	sent   chan int
}

type quicConn struct {
	*fakePacket
	server *quicServer
	host   string
	answer chan []byte
}

func (s *quicServer) ListenPacket(_ context.Context, to M.Socksaddr) (net.PacketConn, error) {
	p := &fakePacket{server: s.server, in: make(chan []byte, 64), done: make(chan struct{})}
	return &quicConn{fakePacket: p, server: s, host: to.AddrString(), answer: make(chan []byte, 8)}, nil
}

func (c *quicConn) WriteTo(b []byte, to net.Addr) (int, error) {
	c.server.sent <- len(b)
	if c.server.passes[c.host] {
		dcid := b[6 : 6+b[5]]
		scid := b[7+len(dcid) : 7+len(dcid)+int(b[6+len(dcid)])]
		answer := append([]byte{0x80, 0, 0, 0, 0, byte(len(scid))}, scid...)
		answer = append(append(answer, byte(len(dcid))), dcid...)
		c.answer <- append(answer, 0, 0, 0, 1)
	}
	return len(b), nil
}

func (c *quicConn) ReadFrom(b []byte) (int, net.Addr, error) {
	select {
	case d := <-c.answer:
		return copy(b, d), destination.UDPAddr(), nil
	case <-c.done:
		return 0, nil, net.ErrClosed
	}
}

func TestQUICCheck(t *testing.T) {
	for name, c := range map[string]struct {
		passes map[string]bool
		want   bool
	}{
		"both answer":        {map[string]bool{"www.google.com": true, "1.1.1.1": true}, true},
		"one answers":        {map[string]bool{"1.1.1.1": true}, true},
		"QUIC does not pass": {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := &quicServer{server: newServer("a"), passes: c.passes, sent: make(chan int, 64)}
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
				defer cancel()
				if err := quicCheck(ctx, s); (err == nil) != c.want {
					t.Errorf("%v", err)
				}
				if n := <-s.sent; n != 1200 { // a shorter one is dropped without an answer
					t.Errorf("a query of %d bytes", n)
				}
			})
		})
	}
}

// Where QUIC does not pass, a flow to its port is refused at once: no server is blamed or changed for it, other UDP
// goes on, and the router does not take it for a failure. Where it passes, it opens.
func TestQUICRefusedWhereItDoesNotPass(t *testing.T) {
	b := newTestBox(t, "a", "b")
	b.servers["a"].noQUIC = true
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority"})
	b.start()
	ready(t, auto)
	eventually(t, "QUIC found not to pass", func() bool { return b.logged("QUIC through a: does not pass") })

	quic := M.ParseSocksaddrHostPort("142.250.0.1", quicPort)
	for range 3 {
		flow, err := auto.ListenPacket(context.Background(), quic)
		if err != nil {
			t.Fatalf("a QUIC flow through a: %v", err)
		}
		if _, err := flow.WriteTo([]byte("hello"), quic.UDPAddr()); !E.IsClosedOrCanceled(err) {
			t.Fatalf("a QUIC flow through a is open: %v", err)
		}
		conn, err := auto.DialContext(context.Background(), N.NetworkUDP, quic)
		if err != nil {
			t.Fatalf("a QUIC connection through a: %v", err)
		}
		if _, err := conn.Read(make([]byte, 1)); !E.IsClosedOrCanceled(err) {
			t.Fatalf("a QUIC connection through a is open: %v", err)
		}
	}
	if len(b.servers["a"].flows())+len(b.servers["b"].flows()) != 0 {
		t.Error("a refused flow was opened")
	}
	if status := auto.Status(); status.Selected != "a" || auto.runner.machine.State("a") != selector.Working || udpOf(auto, "a") != selector.UDPWorks {
		t.Errorf("a is blamed: %+v", status)
	}
	flow, err := auto.ListenPacket(context.Background(), M.ParseSocksaddrHostPort("142.250.0.1", 3478))
	if err != nil {
		t.Fatalf("another UDP flow: %v", err)
	}
	flow.Close()
	auto.runner.traffic.setQUIC("a", true, time.Now())
	flow, err = auto.ListenPacket(context.Background(), quic)
	if err != nil {
		t.Fatalf("a QUIC flow where it passes: %v", err)
	}
	flow.Close()
}

// A check of QUIC from the network before, or an older one, does not overrule a newer one; a verdict does not last; and what
// the router knows not to be QUIC is let through.
func TestQUICVerdictIsOfThisNetwork(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	tr := newTraffic(func() time.Time { return now })
	before := now
	tr.setQUIC("a", false, now)
	now = now.Add(time.Second)
	tr.forgetQUIC(now)
	if tr.withoutQUIC("a") || tr.setQUIC("a", false, before) || tr.withoutQUIC("a") {
		t.Error("the network before still counts")
	}
	older := now
	now = now.Add(time.Second)
	tr.setQUIC("a", true, now)
	if tr.setQUIC("a", false, older) || tr.withoutQUIC("a") {
		t.Error("an older check overruled a newer one")
	}
	if !tr.setQUIC("a", false, now) || !tr.withoutQUIC("a") {
		t.Error("the last check does not count")
	}
	now = now.Add(quicLasts)
	if tr.withoutQUIC("a") {
		t.Error("the verdict lasts for ever")
	}

	b := newTestBox(t, "a")
	auto := b.add("Авто", Options{Outbounds: []string{"a"}, Strategy: "priority"})
	b.start()
	ready(t, auto)
	auto.runner.traffic.setQUIC("a", false, time.Now().Add(time.Hour))
	quic := M.ParseSocksaddrHostPort("142.250.0.1", quicPort)
	for protocol, refused := range map[string]bool{"": true, C.ProtocolQUIC: true, C.ProtocolDTLS: false} {
		ctx := adapter.WithContext(context.Background(), &adapter.InboundContext{Protocol: protocol})
		if got := auto.refusesQUIC(ctx, quic); got != refused {
			t.Errorf("%q refused: %v", protocol, got)
		}
		if refused {
			continue
		}
		conn, err := auto.ListenPacket(ctx, quic) // its silence counts as of any other UDP
		if err != nil {
			t.Fatal(err)
		}
		if conn.(*udpFlow).track.quic {
			t.Errorf("%q is taken for QUIC", protocol)
		}
		conn.Close()
	}
	unknown := adapter.WithContext(context.Background(), &adapter.InboundContext{SniffError: E.New("no protocol")})
	if auto.refusesQUIC(unknown, quic) {
		t.Error("what the router looked at and did not take for QUIC is refused")
	}
}

// The site of a connection is the name its application asked for, or showed. What a DNS server is asked for is no name of the
// connection to it: that server is asked by its own address.
func TestSiteOfAConnection(t *testing.T) {
	address, named := M.ParseSocksaddr("192.0.2.1:443"), M.ParseSocksaddr("site.test:443")
	for name, c := range map[string]struct {
		metadata *adapter.InboundContext
		to       M.Socksaddr
		host     string
		own      bool
	}{
		"a name":                   {&adapter.InboundContext{Destination: named}, named, "site.test", false},
		"a resolved name":          {&adapter.InboundContext{Destination: named, Domain: "site.test"}, address, "site.test", false},
		"a sniffed name":           {&adapter.InboundContext{Destination: address, Domain: "site.test"}, address, "site.test", false},
		"an address":               {&adapter.InboundContext{Destination: address}, address, "", false},
		"another port":             {&adapter.InboundContext{Destination: M.ParseSocksaddr("site.test:80"), Domain: "site.test"}, M.ParseSocksaddr("site.test:80"), "", false},
		"a DNS server":             {&adapter.InboundContext{Domain: "asked.test"}, address, "192.0.2.1", true},
		"a DNS server by its name": {&adapter.InboundContext{Domain: "asked.test"}, named, "site.test", true},
		"another hop":              {&adapter.InboundContext{Destination: M.ParseSocksaddr("198.51.100.1:443"), Domain: "asked.test"}, address, "", false},
		"another hop by its name":  {&adapter.InboundContext{Destination: M.ParseSocksaddr("198.51.100.1:443"), Domain: "asked.test"}, named, "", false},
	} {
		if _, host, own := site(adapter.WithContext(context.Background(), c.metadata), c.to); host != c.host || own != c.own {
			t.Errorf("%s: %q, not %q, own %v", name, host, c.host, own)
		}
	}
}

// clientHello is the first message of a TLS client that asks for name, hidden (ECH) behind cover.test or shown.
func clientHello(t *testing.T, name string, hidden bool) []byte {
	config := &tls.Config{ServerName: name, MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}
	if hidden {
		key, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		contents := append([]byte{1, 0, 0x20, 0, 32}, key.PublicKey().Bytes()...)
		contents = append(contents, 0, 4, 0, 1, 0, 1, 0, byte(len("cover.test")))
		contents = append(append(contents, "cover.test"...), 0, 0)
		list := append([]byte{0xfe, 0x0d, 0, byte(len(contents))}, contents...)
		config.EncryptedClientHelloConfigList = append([]byte{0, byte(len(list))}, list...)
	}
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()
	go tls.Client(client, config).Handshake()
	hello := make([]byte, helloMax)
	n, err := peer.Read(hello)
	if err != nil {
		t.Fatal(err)
	}
	return hello[:n]
}

// A check shows the name of a site to everyone on the way, so it asks only for one the application showed itself in its
// first message, wherever the router has the name from.
func TestOnlyAShownNameIsAsked(t *testing.T) {
	b := newTestBox(t, "a")
	auto := b.add("Авто", Options{Outbounds: []string{"a"}})
	b.start()
	ready(t, auto)
	address, named := M.ParseSocksaddr("192.0.2.1:443"), M.ParseSocksaddr("site.test:443")
	shown, other := clientHello(t, "Site.test", false), clientHello(t, "other.test", false)
	unnamed, hidden := clientHello(t, "192.0.2.1", false), clientHello(t, "site.test", true)
	if !bytes.Contains(hidden, []byte("cover.test")) || bytes.Contains(hidden, []byte("site.test")) {
		t.Fatal("the name is not hidden")
	}
	for name, c := range map[string]struct {
		to     M.Socksaddr
		domain string
		first  []byte
		piece  int
		host   string
	}{
		"sniffed":                     {address, "site.test", shown, 0, "site.test"},
		"FakeIP or a proxy":           {named, "", shown, 0, "site.test"},
		"in pieces":                   {named, "", shown, 100, "site.test"},
		"another name":                {named, "", other, 0, ""},
		"no name, reverse mapping":    {address, "site.test", unnamed, 0, ""},
		"no name, FakeIP":             {named, "", unnamed, 0, ""},
		"hidden, reverse mapping":     {address, "site.test", hidden, 0, ""},
		"hidden, FakeIP or a proxy":   {named, "", hidden, 0, ""},
		"hidden, in pieces":           {named, "", hidden, 100, ""},
		"no TLS":                      {named, "", []byte("GET / HTTP/1.1\r\nHost: site.test\r\n\r\n"), 0, ""},
		"a message that does not end": {named, "", append([]byte{22, 3, 1, 0x40, 0, 1, 0, 0xff, 0xff}, make([]byte, 3*helloMax)...), 1000, ""},
	} {
		ctx := adapter.WithContext(context.Background(), &adapter.InboundContext{Destination: c.to, Domain: c.domain})
		conn, err := auto.DialContext(ctx, N.NetworkTCP, c.to)
		if err != nil {
			t.Fatal(err)
		}
		s := b.servers["a"]
		s.access.Lock()
		remote := s.conns[len(s.conns)-1]
		s.access.Unlock()
		came := make(chan []byte)
		go func() { all, _ := io.ReadAll(remote); came <- all }()
		for rest := c.first; len(rest) > 0; {
			n := len(rest)
			if c.piece > 0 {
				n = min(n, c.piece)
			}
			if _, err := conn.Write(rest[:n]); err != nil {
				t.Fatal(err)
			}
			rest = rest[n:]
		}
		tr := auto.runner.traffic
		tr.access.Lock()
		for x := range tr.servers["a"].conns {
			if x.host != c.host {
				t.Errorf("%s: %q, not %q", name, x.host, c.host)
			}
		}
		tr.access.Unlock()
		conn.Close()
		if all := <-came; !bytes.Equal(all, c.first) {
			t.Errorf("%s: the server got something else", name)
		}
	}
}

// The connections of a server the user pinned stay: new ones would only go there again.
func TestPinnedServerKeepsItsConnections(t *testing.T) {
	b := newTestBox(t, "a", "b")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority", Pinned: "b"})
	b.servers["b"].freeze(true)
	b.start()
	ready(t, auto)
	eventually(t, "b works", func() bool { return stateOf(t, auto, "b") == memberOK })
	conn := dial(t, auto)
	auto.runner.handle(selector.ConnRetried{Server: "b"})
	eventually(t, "the download froze", func() bool { return b.logged("a download through b: froze") })
	time.Sleep(50 * time.Millisecond)
	if closed(conn) {
		t.Error("the connection was closed")
	}
}

// A silent QUIC flow, opened before the check found that QUIC does not pass, says nothing of the server's other UDP.
func TestSilentQUICIsNotSilentUDP(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	tr := newTraffic(func() time.Time { return now })
	tr.watch(&track{udp: true, quic: true}, "a").wrote()
	tr.setQUIC("a", false, now)
	now = now.Add(stallAfter)
	if stalls, _ := tr.scanStalls(); len(stalls) != 0 {
		t.Errorf("reported: %+v", stalls)
	}
	tr.setQUIC("a", true, now)
	if stalls, _ := tr.scanStalls(); len(stalls) != 1 {
		t.Errorf("not reported where QUIC passes: %+v", stalls)
	}
}

// The whole way with the real driver: a connection of a frozen server goes silent, two downloads through it freeze,
// one through the other server comes, and the connections move. With a healthy server they stay.
func TestSilentTrafficAsksForADownload(t *testing.T) {
	for _, freezes := range []bool{true, false} {
		b := newTestBox(t, "a", "b")
		b.servers["a"].freeze(freezes)
		auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority"})
		b.start()
		ready(t, auto)
		conn, err := auto.DialContext(context.Background(), N.NetworkTCP, M.ParseSocksaddrHostPort("site.test", 443))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		auto.runner.handle(selector.ConnStalled{Server: "a", Since: time.Now().Add(-6 * time.Second)})
		if freezes {
			eventually(t, "moved to b", func() bool { return auto.Status().Selected == "b" })
		} else {
			eventually(t, "the download came", func() bool { return b.logged("a download through a: came through") })
			if auto.Status().Selected != "a" {
				t.Error("a healthy server was left")
			}
		}
		a := b.servers["a"]
		a.access.Lock()
		if want := map[bool]int{true: 2, false: 1}[freezes]; len(a.asked) != want {
			t.Errorf("freezes %v: asked a for %q", freezes, a.asked)
		}
		a.access.Unlock()
	}
}

// The same for one site: its connection gets nothing while another one through the same server is answered.
func TestSilentSiteWithTheRealDriver(t *testing.T) {
	b := newTestBox(t, "a", "b")
	b.servers["a"].mute = "site.test"
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}, Strategy: "priority"})
	auto.runner.traffic.after, auto.runner.traffic.every = 150*time.Millisecond, 20*time.Millisecond
	b.start()
	ready(t, auto)
	open := func(host string) (conn, remote net.Conn) {
		conn, err := auto.DialContext(context.Background(), N.NetworkTCP, M.ParseSocksaddrHostPort(host, 443))
		if err != nil {
			t.Fatal(err)
		}
		a := b.servers["a"]
		a.access.Lock()
		defer a.access.Unlock()
		return conn, a.conns[len(a.conns)-1]
	}
	other, answers := open("other.test")
	defer other.Close()
	go io.Copy(answers, answers)
	go func() {
		for buffer := make([]byte, 5); ; time.Sleep(10 * time.Millisecond) {
			if _, err := other.Write(buffer); err != nil {
				return
			}
			if _, err := io.ReadFull(other, buffer); err != nil {
				return
			}
		}
	}()
	conn, remote := open("site.test")
	defer conn.Close()
	go io.Copy(io.Discard, remote)
	if _, err := conn.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "moved to b", func() bool { return auto.Status().Selected == "b" })
	eventually(t, "closed the connection", func() bool { return closed(conn) })
	if b.logged("site.test") {
		t.Error("the log names the site")
	}
}
