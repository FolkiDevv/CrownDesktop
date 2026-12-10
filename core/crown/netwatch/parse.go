package netwatch

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"strconv"
	"strings"
)

// The parsers of OS text formats live here, outside the per-OS files, so their tests run on any OS.

const (
	rtfUp     = 0x0001
	rtfReject = 0x0200
)

// parseProcRoute reads Linux's /proc/net/route (the main table, IPv4) for its default routes.
func parseProcRoute(text string) []route {
	var routes []route
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		// Iface Destination Gateway Flags RefCnt Use Metric Mask ...
		if len(fields) < 8 || fields[0] == "Iface" {
			continue
		}
		destination, err1 := strconv.ParseUint(fields[1], 16, 32)
		gateway, err2 := strconv.ParseUint(fields[2], 16, 32)
		flags, err3 := strconv.ParseUint(fields[3], 16, 32)
		mask, err4 := strconv.ParseUint(fields[7], 16, 32)
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
			continue
		}
		if destination != 0 || mask != 0 || flags&rtfUp == 0 || flags&rtfReject != 0 {
			continue
		}
		// The kernel prints the network-order address as a host-order number.
		var raw [4]byte
		binary.NativeEndian.PutUint32(raw[:], uint32(gateway))
		routes = append(routes, route{name: fields[0], gateway: netip.AddrFrom4(raw)})
	}
	return routes
}

// parseProcIPv6Route reads Linux's /proc/net/ipv6_route for its default routes.
func parseProcIPv6Route(text string) []route {
	var routes []route
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		// destination prefix-length source prefix-length next-hop metric refcnt use flags device
		fields := strings.Fields(scanner.Text())
		if len(fields) < 10 || fields[1] != "00" || strings.Trim(fields[0], "0") != "" {
			continue
		}
		flags, err := strconv.ParseUint(fields[8], 16, 32)
		if err != nil || flags&rtfUp == 0 || flags&rtfReject != 0 {
			continue
		}
		raw, err := hex.DecodeString(fields[4])
		if err != nil || len(raw) != 16 {
			continue
		}
		routes = append(routes, route{name: fields[9], gateway: netip.AddrFrom16([16]byte(raw))})
	}
	return routes
}

// parseResolvedLink reads the SERVERS= line of a systemd-resolved link state file (/run/systemd/resolve/netif/<index>).
// A server may carry a port, an interface and a name: "[fe80::1%2]:53#dns.example".
func parseResolvedLink(text string) []netip.Addr {
	var servers []netip.Addr
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		value, found := strings.CutPrefix(scanner.Text(), "SERVERS=")
		if !found {
			continue
		}
		for _, server := range strings.Fields(value) {
			server, _, _ = strings.Cut(server, "#")
			if addrPort, err := netip.ParseAddrPort(server); err == nil {
				servers = append(servers, addrPort.Addr())
			} else if addr, err := netip.ParseAddr(server); err == nil {
				servers = append(servers, addr)
			}
		}
	}
	return servers
}

// parseResolvConf reads the nameserver lines of resolv.conf.
func parseResolvConf(text string) []netip.Addr {
	var servers []netip.Addr
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 || fields[0] != "nameserver" {
			continue
		}
		if addr, err := netip.ParseAddr(fields[1]); err == nil {
			servers = append(servers, addr)
		}
	}
	return servers
}

// parseScutilDNS reads `scutil --dns` (macOS's SystemConfiguration DNS configuration) for the resolvers of the
// interface: its scoped resolvers, else the default resolvers bound to it.
func parseScutilDNS(text string, index int) []netip.Addr {
	type resolver struct {
		scoped     bool
		domain     bool
		index      int
		nameserver []netip.Addr
	}
	var (
		resolvers []*resolver
		current   *resolver
		scoped    bool
	)
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "DNS configuration"):
			scoped = strings.Contains(line, "scoped")
			current = nil
		case strings.HasPrefix(line, "resolver #"):
			current = &resolver{scoped: scoped}
			resolvers = append(resolvers, current)
		case current == nil:
		default:
			key, value, found := strings.Cut(line, ":")
			if !found {
				continue
			}
			key, value = strings.TrimSpace(key), strings.TrimSpace(value)
			switch {
			case strings.HasPrefix(key, "nameserver["):
				if addr, err := netip.ParseAddr(value); err == nil {
					current.nameserver = append(current.nameserver, addr)
				}
			case key == "domain":
				current.domain = true
			case key == "if_index":
				number, _, _ := strings.Cut(value, " ")
				current.index, _ = strconv.Atoi(number)
			}
		}
	}
	for _, scopedPass := range []bool{true, false} {
		var servers []netip.Addr
		for _, it := range resolvers {
			if it.scoped == scopedPass && !it.domain && it.index == index {
				servers = append(servers, it.nameserver...)
			}
		}
		if len(servers) > 0 {
			return servers
		}
	}
	return nil
}

// parseUevent reads DEVTYPE from a Linux /sys/class/net/<name>/uevent.
func parseUevent(text string) (devtype string) {
	scanner := bufio.NewScanner(strings.NewReader(text))
	for scanner.Scan() {
		if value, found := strings.CutPrefix(scanner.Text(), "DEVTYPE="); found {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
