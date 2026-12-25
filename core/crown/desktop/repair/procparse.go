package repair

import (
	"bufio"
	"strconv"
	"strings"
)

// The parsers of Linux's /proc tables: pure, so the tests run on every OS.

// ParseProcNetTCP returns {port, socket inode} of the listeners (state 0A) of /proc/net/tcp or tcp6.
func ParseProcNetTCP(text string) [][2]uint64 {
	var out [][2]uint64
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 || f[3] != "0A" {
			continue
		}
		_, portHex, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseUint(portHex, 16, 16)
		if err != nil {
			continue
		}
		inode, err := strconv.ParseUint(f[9], 10, 64)
		if err != nil {
			continue
		}
		out = append(out, [2]uint64{port, inode})
	}
	return out
}

// ParseProcNetRoute returns the interfaces with a default route (0/0, 0/1, 128/1) in /proc/net/route.
func ParseProcNetRoute(text string) []string {
	var out []string
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 8 || f[0] == "Iface" {
			continue
		}
		dest, err1 := strconv.ParseUint(f[1], 16, 32)
		mask, err2 := strconv.ParseUint(f[7], 16, 32)
		if err1 != nil || err2 != nil {
			continue
		}
		// Little-endian: the first octet is the low byte. Mask 0 = /0, 0x80 = /1.
		if mask == 0 || (mask == 0x80 && (dest == 0 || dest == 0x80)) {
			out = appendUnique(out, f[0])
		}
	}
	return out
}

// ParseProcNetIPv6Route returns the interfaces with a default route (::/0, ::/1, 8000::/1) in /proc/net/ipv6_route.
func ParseProcNetIPv6Route(text string) []string {
	var out []string
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 || len(f[0]) != 32 {
			continue
		}
		plen, err := strconv.ParseUint(f[1], 16, 8)
		if err != nil {
			continue
		}
		dev := f[len(f)-1]
		if dev == "lo" {
			continue
		}
		if plen == 0 || (plen == 1 && (strings.HasPrefix(f[0], "0") || strings.HasPrefix(f[0], "8"))) {
			out = appendUnique(out, dev)
		}
	}
	return out
}

// TunnelName reports whether a Linux interface name is a tunnel kind: tun, tap, WireGuard, PPP.
func TunnelName(name string) (tunnel, ppp bool) {
	for _, p := range []string{"tun", "tap", "wg", "utun", "ipsec"} {
		if strings.HasPrefix(name, p) {
			return true, false
		}
	}
	return strings.HasPrefix(name, "ppp"), strings.HasPrefix(name, "ppp")
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}
