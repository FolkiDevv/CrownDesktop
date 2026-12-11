package netcheck

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/prober"

	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing/common/control"
	"github.com/sagernet/sing/service"
	"golang.org/x/net/idna"
)

// RemoteDNSTag is the remote DNS server of the configs the client builds (tags::dnsRemote of src/configs): the one
// the user's own queries go to through the proxy.
const RemoteDNSTag = "dns-remote"

// MaxWhitelistServers is how many whitelistDns servers «DNS напрямую» asks at most.
const MaxWhitelistServers = 4

// maxDoHAnswer bounds the body of a DNS-over-HTTPS answer.
const maxDoHAnswer = 64 << 10

// maxTargets is how many addresses of one DNS server (or DNS servers of the network) are asked at once.
const maxTargets = 8

var (
	// ErrNoName: the configuration has no name to look up.
	ErrNoName = errors.New("no name to look up")
	// ErrNoServers: the network names no DNS servers of its own.
	ErrNoServers = errors.New("the network names no DNS servers")
	// ErrNoNetwork: there is no physical network to ask through.
	ErrNoNetwork = errors.New("no physical network")
)

// DNSResult is what one DNS check found.
type DNSResult struct {
	// Server is the server asked: the entry of the settings, the whitelistDns entry or the core's DNS server.
	Server string
	// Name is the name looked up.
	Name string
	// Unsupported: Server has a scheme this check does not speak; nothing was asked.
	Unsupported bool
	// VPNOff: no core runs to ask through.
	VPNOff bool
	// Addresses are the A and AAAA records of the answer, A first.
	Addresses []netip.Addr
	// Err is why there are no addresses, for the note.
	Err     error
	Elapsed time.Duration
}

// Answered reports that the server gave addresses.
func (r DNSResult) Answered() bool { return len(r.Addresses) > 0 }

// Failed reports that the server was asked and gave no addresses: the one result worth a second look (SecondLook).
func (r DNSResult) Failed() bool { return !r.Unsupported && !r.VPNOff && !r.Answered() }

// DirectDNS looks a trusted name (the first time host of cfg) up with the direct DNS server of the client's settings
// through network: the first entry of server, a list as the settings keep it. «local» (and an empty list) asks the
// network's own DNS servers; UDP, TCP and DNS-over-HTTPS servers are asked themselves; any other scheme is
// Unsupported.
func DirectDNS(ctx context.Context, network prober.Network, server string, cfg checkconfig.Config) DNSResult {
	return directDNS(ctx, network, server, cfg, defaults)
}

func directDNS(ctx context.Context, network prober.Network, server string, cfg checkconfig.Config, s settings) DNSResult {
	entry := firstEntry(server)
	if entry == "" {
		entry = "local"
	}
	name := firstOf(cfg.TimeHosts)
	if network == nil {
		return DNSResult{Server: entry, Name: name, Err: ErrNoNetwork}
	}
	q := newQuery(network, cfg, s)
	defer q.close()
	return q.ask(ctx, entry, name)
}

// WhitelistDNS looks the same trusted name up with the whitelistDns servers of cfg through network, in turn until one
// answers, at most MaxWhitelistServers of them: a whitelist server that answers is what the fix direct_dns_whitelisted
// of a failed «DNS напрямую» switches to. Server is the one that answered, else the last one asked; Unsupported when
// cfg has none this check speaks.
func WhitelistDNS(ctx context.Context, network prober.Network, cfg checkconfig.Config) DNSResult {
	return whitelistDNS(ctx, network, cfg, defaults)
}

func whitelistDNS(ctx context.Context, network prober.Network, cfg checkconfig.Config, s settings) DNSResult {
	name := firstOf(cfg.TimeHosts)
	if network == nil {
		return DNSResult{Name: name, Err: ErrNoNetwork}
	}
	q := newQuery(network, cfg, s)
	defer q.close()
	result := DNSResult{Name: name, Unsupported: true}
	asked := 0
	for _, entry := range cfg.WhitelistDNS {
		if asked == MaxWhitelistServers || ctx.Err() != nil {
			break
		}
		if _, ok := parseServer(entry); !ok || isLocal(entry) {
			continue
		}
		asked++
		result = q.ask(ctx, entry, name)
		if result.Answered() {
			break
		}
	}
	return result
}

// Box is the running core as «DNS через VPN» asks it.
type Box interface {
	// LookupRemote looks name up with the remote DNS server of the core's config, through the proxy as the user's own
	// queries go, bypassing the cache.
	LookupRemote(ctx context.Context, name string) ([]netip.Addr, error)
}

// RunningBox is the core whose box context is boxCtx; nil when boxCtx is nil (no core runs).
func RunningBox(boxCtx context.Context) Box {
	if boxCtx == nil {
		return nil
	}
	return runningBox{boxCtx}
}

type runningBox struct{ ctx context.Context }

func (b runningBox) LookupRemote(ctx context.Context, name string) ([]netip.Addr, error) {
	router := service.FromContext[adapter.DNSRouter](b.ctx)
	transports := service.FromContext[adapter.DNSTransportManager](b.ctx)
	if router == nil || transports == nil {
		return nil, errors.New("the core has no DNS router")
	}
	transport, ok := transports.Transport(RemoteDNSTag)
	if !ok {
		return nil, fmt.Errorf("the core's config has no %s server", RemoteDNSTag)
	}
	// Pinned to the remote server: a rule could send the name to the fake-IP server, which always answers.
	return router.Lookup(ctx, name, adapter.DNSQueryOptions{
		Transport:    transport,
		Strategy:     C.DomainStrategyAsIS,
		DisableCache: true,
		Timeout:      DNSWait,
	})
}

// VPNDNS looks a name of the blocked addresses of cfg up through the running core, with the remote DNS server of its
// config; server is that server as the client's settings name it, for the note. Without a core (box nil) it is VPNOff.
func VPNDNS(ctx context.Context, box Box, server string, cfg checkconfig.Config) DNSResult {
	result := DNSResult{Server: server, Name: blockedName(cfg)}
	if box == nil {
		result.VPNOff = true
		return result
	}
	if result.Name == "" {
		result.Err = ErrNoName
		return result
	}
	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, DNSWait)
	defer cancel()
	result.Addresses, result.Err = box.LookupRemote(ctx, result.Name)
	result.Elapsed = time.Since(started)
	if !result.Answered() && result.Err == nil {
		result.Err = errors.New("no addresses")
	}
	return result
}

// blockedName is the host of the first blocked address of cfg, as Kotlin's hostOf.
func blockedName(cfg checkconfig.Config) string {
	for _, address := range cfg.ProbesBlocked {
		if u, err := url.Parse(address); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	return ""
}

// query asks DNS servers through one network.
type query struct {
	network prober.Network
	client  *prober.Client
	s       settings
}

func newQuery(network prober.Network, cfg checkconfig.Config, s settings) query {
	return query{network: network, client: prober.NewClient(network, cfg, s.rootCAs), s: s}
}

func (q query) close() { q.client.Close() }

// ask looks name up with the server of entry, within dnsWait for a plain server and prober.Deadline for DoH.
func (q query) ask(ctx context.Context, entry, name string) DNSResult {
	result := DNSResult{Server: entry, Name: name}
	server, ok := parseServer(entry)
	if !ok {
		result.Unsupported = true
		return result
	}
	if name == "" {
		result.Err = ErrNoName
		return result
	}
	started := time.Now()
	wait := q.s.dnsWait
	if server.scheme == "https" {
		wait = prober.Deadline
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	result.Addresses, result.Err = q.lookup(ctx, server, name)
	result.Elapsed = time.Since(started)
	if !result.Answered() && result.Err == nil {
		result.Err = errors.New("no addresses")
	}
	return result
}

// lookup asks server for the A records of name and, when there are none, for the AAAA records. «local» is the
// network's own DNS servers over UDP, as the system's resolver would ask them on this network.
func (q query) lookup(ctx context.Context, server dnsServer, name string) ([]netip.Addr, error) {
	protocol := server.scheme
	var targets []netip.AddrPort
	switch server.scheme {
	case "local":
		protocol = "udp"
		servers := q.network.DNSServers()
		for _, address := range servers[:min(len(servers), maxTargets)] {
			targets = append(targets, netip.AddrPortFrom(address, q.s.dnsPort))
		}
		if len(targets) == 0 {
			return nil, ErrNoServers
		}
	case "udp", "tcp":
		addresses, err := q.client.Lookup(ctx, server.host)
		if err != nil {
			return nil, err
		}
		// The answer of the network's DNS decides how many: a few are enough.
		for _, address := range addresses[:min(len(addresses), maxTargets)] {
			targets = append(targets, netip.AddrPortFrom(address, server.port))
		}
	}
	var last error
	for _, qtype := range []uint16{dns.TypeA, dns.TypeAAAA} {
		var found []netip.Addr
		var err error
		if server.scheme == "https" {
			found, err = q.doh(ctx, server, name, qtype)
		} else {
			found, err = q.plainTargets(ctx, protocol, targets, name, qtype)
		}
		if len(found) > 0 {
			return found, nil
		}
		if err != nil {
			last = err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, last
}

// plainTargets asks all the addresses of a server at once, so one that stays silent does not use up the time of the
// others; the first that gives addresses wins.
func (q query) plainTargets(ctx context.Context, protocol string, targets []netip.AddrPort, name string, qtype uint16) ([]netip.Addr, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type reply struct {
		found []netip.Addr
		err   error
	}
	// Buffered: the questions still in flight end on cancel and never block.
	replies := make(chan reply, len(targets))
	for _, target := range targets {
		go func() {
			found, err := exchange(ctx, q.network.Control(), protocol, target, name, qtype)
			replies <- reply{found, err}
		}()
	}
	var last error
	for range targets {
		r := <-replies
		if len(r.found) > 0 {
			return r.found, nil
		}
		if r.err != nil {
			last = r.err
		}
	}
	return nil, last
}

// doh asks one question over DNS-over-HTTPS (RFC 8484, POST) through the network.
func (q query) doh(ctx context.Context, server dnsServer, name string, qtype uint16) ([]netip.Addr, error) {
	message := new(dns.Msg)
	message.SetQuestion(dns.Fqdn(name), qtype)
	// RFC 8484 4.1: the ID is 0, so the answer caches.
	message.Id = 0
	packed, err := message.Pack()
	if err != nil {
		return nil, err
	}
	// The path as written, a query string included.
	address := "https://" + net.JoinHostPort(server.host, strconv.Itoa(int(server.port))) + server.path
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", dnsMessage)
	request.Header.Set("Content-Type", dnsMessage)
	response, err := q.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		// The code only: the reason phrase is the server's own text.
		return nil, fmt.Errorf("DNS-over-HTTPS answered HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxDoHAnswer))
	if err != nil {
		return nil, err
	}
	var answer dns.Msg
	if err := answer.Unpack(body); err != nil {
		return nil, err
	}
	return addresses(&answer, qtype), nil
}

const dnsMessage = "application/dns-message"

// exchange asks target one question over UDP or TCP through the network. Cancelling ctx stops the wait at once.
func exchange(ctx context.Context, bind control.Func, protocol string, target netip.AddrPort, name string, qtype uint16) ([]netip.Addr, error) {
	dialer := net.Dialer{Control: bind}
	conn, err := dialer.DialContext(ctx, protocol, target.String())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return nil, err
		}
	}
	// Set after the deadline above, which would undo it.
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()) })
	defer stop()
	message := new(dns.Msg)
	message.SetQuestion(dns.Fqdn(name), qtype)
	c := &dns.Conn{Conn: conn, UDPSize: dns.DefaultMsgSize}
	if err := c.WriteMsg(message); err != nil {
		return nil, err
	}
	for {
		answer, err := c.ReadMsg()
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		// A stray datagram of another question is not the answer.
		if answer.Id != message.Id || !answer.Response {
			if protocol == "udp" {
				continue
			}
			return nil, errors.New("a foreign answer")
		}
		return addresses(answer, qtype), nil
	}
}

// addresses are the A and AAAA records of answer of type qtype; none for a failed or truncated answer.
func addresses(answer *dns.Msg, qtype uint16) []netip.Addr {
	if !answer.Response || answer.Truncated || answer.Rcode != dns.RcodeSuccess {
		return nil
	}
	var found []netip.Addr
	for _, record := range answer.Answer {
		if record.Header().Class != dns.ClassINET || record.Header().Rrtype != qtype {
			continue
		}
		var ip net.IP
		switch rr := record.(type) {
		case *dns.A:
			ip = rr.A.To4()
		case *dns.AAAA:
			ip = rr.AAAA.To16()
		}
		if addr, ok := netip.AddrFromSlice(ip); ok {
			found = append(found, addr)
		}
	}
	return found
}

// dnsServer is a DNS address of the settings this check speaks.
type dnsServer struct {
	// scheme is local, udp, tcp or https.
	scheme string
	host   string
	port   uint16
	path   string
}

// parseServer reads a DNS address as the client's settings write it (Configs::ParseDnsAddress): «local…», an address
// with no scheme (UDP), udp://, tcp://, https:// with an optional path; ok is false for the other schemes (tls, quic,
// h3, dhcp) and for an address the settings would refuse.
func parseServer(entry string) (dnsServer, bool) {
	text := strings.TrimSpace(entry)
	if isLocal(text) {
		return dnsServer{scheme: "local"}, true
	}
	scheme, rest := "udp", text
	if before, after, found := strings.Cut(text, "://"); found {
		scheme, rest = strings.ToLower(before), after
	}
	var server dnsServer
	switch scheme {
	case "udp", "tcp":
		server = dnsServer{scheme: scheme, port: 53}
	case "https":
		server = dnsServer{scheme: scheme, port: 443, path: "/dns-query"}
	default:
		return dnsServer{}, false
	}
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		if scheme != "https" {
			return dnsServer{}, false
		}
		// As written: the core asks this very path.
		server.path = rest[slash:]
		rest = rest[:slash]
	}
	host, port, hasPort := rest, "", false
	switch {
	case strings.HasPrefix(rest, "["):
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			return dnsServer{}, false
		}
		host = rest[1:end]
		if tail := rest[end+1:]; tail != "" {
			if !strings.HasPrefix(tail, ":") {
				return dnsServer{}, false
			}
			port, hasPort = tail[1:], true
		}
		if ip, err := netip.ParseAddr(host); err != nil || !ip.Is6() {
			return dnsServer{}, false
		}
	case strings.Count(rest, ":") > 1:
		// A bare IPv6 address carries no port.
		if ip, err := netip.ParseAddr(rest); err != nil || !ip.Is6() {
			return dnsServer{}, false
		}
	default:
		host, port, hasPort = strings.Cut(rest, ":")
		if host == "" || strings.ContainsAny(host, " \t\r\n") {
			return dnsServer{}, false
		}
		// Digits and dots only: an IPv4 address, else no address at all.
		if strings.Trim(host, "0123456789.") == "" {
			if ip, err := netip.ParseAddr(host); err != nil || !ip.Is4() {
				return dnsServer{}, false
			}
			break
		}
		// A host name as the core gets it (toAceHost): ASCII as written, else mapped (UTS #46, as QUrl::toAce) and in
		// ASCII; by the same rule.
		ace := host
		if strings.ContainsFunc(host, func(r rune) bool { return r > 0x7F }) {
			var err error
			if ace, err = aceProfile.ToASCII(host); err != nil {
				return dnsServer{}, false
			}
		}
		if len(strings.TrimSuffix(ace, ".")) > 253 || !hostName.MatchString(ace) {
			return dnsServer{}, false
		}
		host = ace
	}
	if hasPort {
		if len(port) < 1 || len(port) > 5 || strings.Trim(port, "0123456789") != "" {
			return dnsServer{}, false
		}
		number, _ := strconv.Atoi(port)
		if number < 1 || number > 65535 {
			return dnsServer{}, false
		}
		server.port = uint16(number)
	}
	server.host = host
	return server, true
}

// hostName is hostnameRe of Configs::ParseDnsAddress, its length check aside.
var hostName = regexp.MustCompile(`^[A-Za-z0-9_](?:[A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?(?:\.[A-Za-z0-9_](?:[A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?)*\.?$`)

// aceProfile maps a host name before it encodes it, as QUrl::toAce does; StrictDomainName after MapForLookup lets
// '_' through, as hostnameRe does.
var aceProfile = idna.New(idna.MapForLookup(), idna.StrictDomainName(false))

// isLocal reports the system resolver of the settings: an address that starts with «local», as Throne reads it.
func isLocal(entry string) bool {
	text := strings.TrimSpace(entry)
	return len(text) >= 5 && strings.EqualFold(text[:5], "local")
}

// firstEntry is the first address of a list of DNS addresses as the settings keep it (comma, semicolon or line
// separated).
func firstEntry(list string) string {
	for _, entry := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' }) {
		if entry = strings.TrimSpace(entry); entry != "" {
			return entry
		}
	}
	return ""
}

func firstOf(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}
