package prober

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"ThroneCore/crown/checkconfig"

	"github.com/miekg/dns"
	"github.com/sagernet/sing/common/control"
)

// testHosts are the names the test certificate is for.
var testHosts = []string{
	"allowed0.test", "allowed1.test", "allowed2.test", "blocked0.test", "blocked1.test", "blocked2.test",
	"elsewhere.test", "twice.test",
}

var testCert = sync.OnceValues(func() (tls.Certificate, *x509.CertPool) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "prober test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              testHosts,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		panic(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		panic(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
})

// fakeDNS is a UDP DNS server on loopback: it answers the A and AAAA records it knows, NXDOMAIN for other names, or
// nothing at all when silent (silentAAAA: to AAAA questions only).
type fakeDNS struct {
	conn       net.PacketConn
	mu         sync.Mutex
	records    map[string][]netip.Addr
	silent     atomic.Bool
	silentAAAA atomic.Bool
	asked      atomic.Int32
}

func startDNS(t *testing.T) *fakeDNS {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d := &fakeDNS{conn: conn, records: map[string][]netip.Addr{}}
	t.Cleanup(func() { conn.Close() })
	go d.serve()
	return d
}

func (d *fakeDNS) add(host string, ips ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, ip := range ips {
		d.records[dns.Fqdn(host)] = append(d.records[dns.Fqdn(host)], netip.MustParseAddr(ip))
	}
}

// set replaces the records of host.
func (d *fakeDNS) set(host string, ips ...string) {
	d.mu.Lock()
	delete(d.records, dns.Fqdn(host))
	d.mu.Unlock()
	d.add(host, ips...)
}

func (d *fakeDNS) addr() netip.AddrPort { return d.conn.LocalAddr().(*net.UDPAddr).AddrPort() }

func (d *fakeDNS) serve() {
	buffer := make([]byte, 1500)
	for {
		n, from, err := d.conn.ReadFrom(buffer)
		if err != nil {
			return
		}
		d.asked.Add(1)
		var query dns.Msg
		if query.Unpack(buffer[:n]) != nil || len(query.Question) != 1 || d.silent.Load() ||
			query.Question[0].Qtype == dns.TypeAAAA && d.silentAAAA.Load() {
			continue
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
		d.conn.WriteTo(packed, from)
	}
}

// testNetwork is the physical network of a test: a loopback whose DNS server is a fakeDNS. Its Control records the
// sockets it binds and refuses the addresses in refused.
type testNetwork struct {
	dns   []netip.Addr
	gone  atomic.Bool
	mu    sync.Mutex
	bound []string
	// refused maps "ip:port" to the error its connection fails with.
	refused map[string]error
	// connectDelay stalls every TCP connection before it is made.
	connectDelay time.Duration
}

func (n *testNetwork) Control() control.Func {
	return func(network, address string, _ syscall.RawConn) error {
		n.mu.Lock()
		n.bound = append(n.bound, network+" "+address)
		err := n.refused[address]
		n.mu.Unlock()
		if strings.HasPrefix(network, "tcp") {
			time.Sleep(n.connectDelay)
		}
		return err
	}
}

func (n *testNetwork) DNSServers() []netip.Addr { return n.dns }

func (n *testNetwork) Alive() bool { return !n.gone.Load() }

func (n *testNetwork) refuse(address string, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.refused == nil {
		n.refused = map[string]error{}
	}
	n.refused[address] = err
}

func (n *testNetwork) boundSockets() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.bound...)
}

// env is one check under test: the network with its DNS, the whitelisted DNS server and the configuration.
type env struct {
	t        *testing.T
	network  *testNetwork
	dns      *fakeDNS
	fallback *fakeDNS
	cfg      checkconfig.Config
	s        settings
}

func newEnv(t *testing.T) *env {
	network, fallback := startDNS(t), startDNS(t)
	_, pool := testCert()
	s := defaults
	s.dnsPort = network.addr().Port()
	s.rootCAs = pool
	return &env{
		t:        t,
		network:  &testNetwork{dns: []netip.Addr{network.addr().Addr()}},
		dns:      network,
		fallback: fallback,
		cfg:      checkconfig.Config{Version: 1, WhitelistDNS: []string{fallback.addr().String()}},
		s:        s,
	}
}

// server starts an HTTPS server for host, known to the network's DNS, and returns its address.
func (e *env) server(host string, handler http.HandlerFunc) string {
	server := httptest.NewUnstartedServer(handler)
	cert, _ := testCert()
	server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	server.StartTLS()
	e.t.Cleanup(server.Close)
	e.dns.add(host, "127.0.0.1")
	return "https://" + host + ":" + strconv.Itoa(int(addrPort(server.Listener).Port())) + "/"
}

// answering is a server that answers 204.
func (e *env) answering(host string) string {
	return e.server(host, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
}

// dead is a server of host whose connections the network refuses, as a whitelisted network drops other addresses.
func (e *env) dead(host string) string {
	address := e.answering(host)
	e.network.refuse(hostPort(e.t, address), syscall.ECONNREFUSED)
	return address
}

func (e *env) probe(stopAtNormal bool) Result {
	return probe(e.t.Context(), e.network, e.cfg, stopAtNormal, e.s)
}

func addrPort(listener net.Listener) netip.AddrPort {
	return listener.Addr().(*net.TCPAddr).AddrPort()
}

// hostPort is the loopback ip:port an address of env connects to.
func hostPort(t *testing.T, address string) string {
	t.Helper()
	i := strings.LastIndexByte(address, ':')
	return "127.0.0.1:" + strings.TrimSuffix(address[i+1:], "/")
}
