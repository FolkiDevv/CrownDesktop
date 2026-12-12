package netcheck

import (
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/sagernet/sing/common/control"
)

// testNetwork is the physical network of a test: loopback, with the DNS servers given. Its Control records the
// sockets it binds.
type testNetwork struct {
	dns   []netip.Addr
	mu    sync.Mutex
	bound []string
}

func (n *testNetwork) Control() control.Func {
	return func(network, address string, _ syscall.RawConn) error {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.bound = append(n.bound, network+" "+address)
		return nil
	}
}

func (n *testNetwork) DNSServers() []netip.Addr { return n.dns }
func (n *testNetwork) Alive() bool              { return true }

func (n *testNetwork) boundSockets() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.bound...)
}

// fakeDNS is a DNS server on 127.0.0.1 over UDP and TCP on the same port: it answers the records it knows, NXDOMAIN
// for other names, or nothing at all when silent.
type fakeDNS struct {
	udp     net.PacketConn
	tcp     net.Listener
	mu      sync.Mutex
	records map[string][]netip.Addr
	silent  atomic.Bool
	asked   atomic.Int32
}

func startDNS(t *testing.T) *fakeDNS { return startDNSAt(t, "127.0.0.1:0") }

// startDNSAt starts a fakeDNS on address; port 0 picks a free one.
func startDNSAt(t *testing.T, address string) *fakeDNS {
	t.Helper()
	var d *fakeDNS
	// The UDP and TCP ports must match; a port taken over TCP is tried again.
	for range 20 {
		udp, err := net.ListenPacket("udp", address)
		if err != nil {
			t.Fatal(err)
		}
		tcp, err := net.Listen("tcp", udp.LocalAddr().String())
		if err != nil {
			udp.Close()
			continue
		}
		d = &fakeDNS{udp: udp, tcp: tcp, records: map[string][]netip.Addr{}}
		break
	}
	if d == nil {
		t.Fatal("no free port for UDP and TCP")
	}
	t.Cleanup(func() {
		d.udp.Close()
		d.tcp.Close()
	})
	go d.serveUDP()
	go d.serveTCP()
	return d
}

func (d *fakeDNS) add(host string, ips ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, ip := range ips {
		d.records[dns.Fqdn(host)] = append(d.records[dns.Fqdn(host)], netip.MustParseAddr(ip))
	}
}

func (d *fakeDNS) addr() netip.AddrPort { return d.udp.LocalAddr().(*net.UDPAddr).AddrPort() }

func (d *fakeDNS) reply(packet []byte) []byte {
	d.asked.Add(1)
	var query dns.Msg
	if query.Unpack(packet) != nil || len(query.Question) != 1 || d.silent.Load() {
		return nil
	}
	reply := new(dns.Msg)
	reply.SetReply(&query)
	question := query.Question[0]
	d.mu.Lock()
	ips, known := d.records[strings.ToLower(question.Name)]
	d.mu.Unlock()
	if !known {
		reply.Rcode = dns.RcodeNameError
	}
	header := dns.RR_Header{Name: question.Name, Rrtype: question.Qtype, Class: dns.ClassINET, Ttl: 60}
	for _, ip := range ips {
		switch {
		case question.Qtype == dns.TypeA && ip.Is4():
			reply.Answer = append(reply.Answer, &dns.A{Hdr: header, A: ip.AsSlice()})
		case question.Qtype == dns.TypeAAAA && ip.Is6():
			reply.Answer = append(reply.Answer, &dns.AAAA{Hdr: header, AAAA: ip.AsSlice()})
		}
	}
	packed, _ := reply.Pack()
	return packed
}

func (d *fakeDNS) serveUDP() {
	buffer := make([]byte, 1500)
	for {
		n, from, err := d.udp.ReadFrom(buffer)
		if err != nil {
			return
		}
		if packed := d.reply(buffer[:n]); packed != nil {
			d.udp.WriteTo(packed, from)
		}
	}
}

func (d *fakeDNS) serveTCP() {
	for {
		conn, err := d.tcp.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			c := &dns.Conn{Conn: conn}
			for {
				query, err := c.ReadMsg()
				if err != nil {
					return
				}
				packed, _ := query.Pack()
				answer := d.reply(packed)
				if answer == nil {
					// Silent: hold the connection until the client gives up.
					buffer := make([]byte, 1)
					conn.Read(buffer)
					return
				}
				var reply dns.Msg
				reply.Unpack(answer)
				c.WriteMsg(&reply)
			}
		}()
	}
}

// dohHandler answers DNS-over-HTTPS POST requests with d.
func dohHandler(d *fakeDNS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != dnsMessage || r.URL.Path != "/dns-query" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		body := make([]byte, 4096)
		n, _ := r.Body.Read(body)
		answer := d.reply(body[:n])
		if answer == nil {
			http.Error(w, "silent", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", dnsMessage)
		w.Write(answer)
	}
}

// testSettings are the defaults with short times and the roots of server.
func testSettings(server *httptest.Server) settings {
	s := defaults
	s.recheckDelay = 10 * time.Millisecond
	s.secondLookPause = 10 * time.Millisecond
	s.secondLookQuick = 500 * time.Millisecond
	s.dnsWait = 500 * time.Millisecond
	if server != nil {
		s.rootCAs = x509.NewCertPool()
		s.rootCAs.AddCert(server.Certificate())
	}
	return s
}
