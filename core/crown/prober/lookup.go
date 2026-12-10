package prober

import (
	"context"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ThroneCore/crown/regime"

	"github.com/miekg/dns"
	"github.com/sagernet/sing/common/control"
)

// families are the record types a lookup asks for, A first. The network gives no addresses to choose by, so both,
// like DnsMessage.families of Kotlin when the link is not known.
var families = []uint16{dns.TypeA, dns.TypeAAAA}

// resolver looks names up through one network: its own DNS servers, then the plain whitelisted servers.
type resolver struct {
	network Network
	servers []netip.AddrPort
	s       settings
}

// lookupError is a name not found. It is no timeout, even when every server stayed silent; it carries the failure
// of the network when a server failed because the network went away.
type lookupError struct {
	host string
	gone error
}

func (e *lookupError) Error() string {
	if e.gone != nil {
		return "no address for " + e.host + ": " + e.gone.Error()
	}
	return "no address for " + e.host
}

func (e *lookupError) Unwrap() error { return e.gone }

// lookup finds the addresses of host within the lookup budget, A records first. An IP address is its own answer.
func (r *resolver) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, r.s.lookupBudget)
	defer cancel()
	if found := r.askNetwork(ctx, host); len(found) > 0 {
		return found, nil
	}
	deadline, _ := ctx.Deadline()
	left := func() time.Duration {
		if ctx.Err() != nil {
			return 0
		}
		return time.Until(deadline)
	}
	var gone error
	for _, server := range r.servers {
		found := askFamilies(families, left, func(qtype uint16, left time.Duration) ([]netip.Addr, error) {
			return exchange(ctx, r.network.Control(), server, host, qtype, min(left, r.s.fallbackDNSWait))
		}, func(err error) {
			if regime.IsNetworkGone(err) {
				gone = err
			}
		})
		if len(found) > 0 {
			return found, nil
		}
		if left() <= 0 {
			break
		}
	}
	return nil, &lookupError{host: host, gone: gone}
}

// askNetwork asks the network's own DNS servers at once, both families of each, and waits for them at most
// networkDNSWait. The first server that knows host wins, with what it answered in time (an A answer is kept when the
// AAAA question stays silent); nil when none answers.
func (r *resolver) askNetwork(ctx context.Context, host string) []netip.Addr {
	servers := r.network.DNSServers()
	if len(servers) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, r.s.networkDNSWait)
	defer cancel()
	answers := make(chan []netip.Addr, len(servers))
	for _, server := range servers {
		go func() {
			target := netip.AddrPortFrom(server, r.s.dnsPort)
			replies := make(chan []netip.Addr, len(families))
			for _, qtype := range families {
				go func() {
					found, _ := exchange(ctx, r.network.Control(), target, host, qtype, r.s.networkDNSWait)
					replies <- found
				}()
			}
			byType := map[uint16][]netip.Addr{}
			for range families {
				for _, ip := range <-replies {
					if ip.Is4() {
						byType[dns.TypeA] = append(byType[dns.TypeA], ip)
					} else {
						byType[dns.TypeAAAA] = append(byType[dns.TypeAAAA], ip)
					}
				}
			}
			answers <- append(byType[dns.TypeA], byType[dns.TypeAAAA]...)
		}()
	}
	// Every question ends by the deadline of ctx (exchange stops waiting when ctx is done), so every server reports.
	for range servers {
		if found := <-answers; len(found) > 0 {
			return found
		}
	}
	return nil
}

// askFamilies asks one server for types in order, each with the time left gives (0 or less: stop). A question that
// timed out says nothing about the other family, so the next one is still asked; any other failure (the server or
// the network refuses) ends the server and goes to failed. DnsMessage.askFamilies of Kotlin.
func askFamilies[T any](
	types []uint16,
	left func() time.Duration,
	ask func(qtype uint16, left time.Duration) ([]T, error),
	failed func(error),
) []T {
	var found []T
	for _, qtype := range types {
		wait := left()
		if wait <= 0 {
			break
		}
		answer, err := ask(qtype, wait)
		if err != nil {
			if isTimeout(err) {
				continue
			}
			failed(err)
			break
		}
		found = append(found, answer...)
	}
	return found
}

// exchange asks server one question over UDP through the network, waiting at most wait. An error, truncated,
// malformed or foreign answer gives no addresses and no error; no answer in time is a timeout.
func exchange(
	ctx context.Context,
	bind control.Func,
	server netip.AddrPort,
	host string,
	qtype uint16,
	wait time.Duration,
) ([]netip.Addr, error) {
	dialer := net.Dialer{Control: bind}
	conn, err := dialer.DialContext(ctx, "udp", server.String())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(wait)); err != nil {
		return nil, err
	}
	// A cancelled check stops waiting at once. Set after the deadline above, which would undo it.
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()) })
	defer stop()
	query := new(dns.Msg)
	query.SetQuestion(dns.Fqdn(host), qtype)
	packed, err := query.Pack()
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(packed); err != nil {
		return nil, err
	}
	buffer := make([]byte, 1500)
	n, err := conn.Read(buffer)
	if err != nil {
		return nil, err
	}
	var answer dns.Msg
	if answer.Unpack(buffer[:n]) != nil || answer.Id != query.Id || !answer.Response || answer.Truncated ||
		answer.Rcode != dns.RcodeSuccess {
		return nil, nil
	}
	var found []netip.Addr
	for _, record := range answer.Answer {
		if record.Header().Class != dns.ClassINET {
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
	return found, nil
}

// fallbackServers are the plain servers of whitelistDns, at most MaxFallbackServers of them.
func fallbackServers(entries []string) []netip.AddrPort {
	var servers []netip.AddrPort
	for _, entry := range entries {
		if server, ok := plainServer(entry); ok && len(servers) < MaxFallbackServers {
			servers = append(servers, server)
		}
	}
	return servers
}

var ipv4Text = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,3}){3}$`)

// plainServer is a whitelistDns entry the fallback lookup speaks to: an IP address, optionally with udp:// and a port.
// The other kinds (DoH, DoT, a host name) are not. DnsMessage.plainServer of Kotlin.
func plainServer(entry string) (netip.AddrPort, bool) {
	rest := strings.TrimSpace(entry)
	if strings.Contains(rest, "://") {
		if len(rest) < 6 || !strings.EqualFold(rest[:6], "udp://") {
			return netip.AddrPort{}, false
		}
		rest = rest[6:]
	}
	rest = strings.TrimRight(rest, "/")
	host, port := rest, "53"
	switch {
	case strings.HasPrefix(rest, "["):
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			return netip.AddrPort{}, false
		}
		host = rest[1:end]
		if tail := rest[end+1:]; tail != "" {
			port = strings.TrimPrefix(tail, ":")
		}
	case strings.Count(rest, ":") == 1:
		host, port, _ = strings.Cut(rest, ":")
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return netip.AddrPort{}, false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" || ip.Is4() != ipv4Text.MatchString(host) {
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(ip, uint16(number)), true
}
