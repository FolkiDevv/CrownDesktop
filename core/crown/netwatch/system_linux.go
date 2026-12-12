package netwatch

import (
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/sagernet/sing/common/control"
)

const errNetDown = syscall.ENETDOWN

// defaultRoutes reads the main table, as auto_detect_interface does on Linux; IPv6 is optional (disabled IPv6 has no file).
func defaultRoutes() ([]route, error) {
	ipv4, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return nil, err
	}
	routes := parseProcRoute(string(ipv4))
	if ipv6, err := os.ReadFile("/proc/net/ipv6_route"); err == nil {
		routes = append(routes, parseProcIPv6Route(string(ipv6))...)
	}
	return routes, nil
}

// ARPHRD_* of interfaces that only carry tunnels: none (TUN, WireGuard), IPIP, IPv6-in-IPv6, SIT, GRE, IPv6 GRE.
var tunnelTypes = []string{"65534", "768", "769", "776", "778", "823"}

func kindOf(ifc control.Interface) kind {
	dir := "/sys/class/net/" + ifc.Name + "/"
	uevent, _ := os.ReadFile(dir + "uevent")
	switch parseUevent(string(uevent)) {
	case "wwan":
		// Before the ARPHRD check: a raw-IP modem is ARPHRD_NONE too.
		return kind{cellular: true}
	case "wireguard", "vxlan", "geneve":
		return kind{virtual: true}
	}
	if _, err := os.Stat(dir + "tun_flags"); err == nil {
		return kind{virtual: true}
	}
	if arphrd, err := os.ReadFile(dir + "type"); err == nil && slices.Contains(tunnelTypes, strings.TrimSpace(string(arphrd))) {
		return kind{virtual: true}
	}
	return kind{}
}

// interfaceDNS is systemd-resolved's list for the link, else resolv.conf (not per interface, the best there is).
func interfaceDNS(index int, _ string) []netip.Addr {
	if link, err := os.ReadFile("/run/systemd/resolve/netif/" + strconv.Itoa(index)); err == nil {
		if servers := parseResolvedLink(string(link)); len(servers) > 0 {
			return servers
		}
	}
	for _, path := range []string{"/etc/resolv.conf", "/run/systemd/resolve/resolv.conf"} {
		conf, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		// resolv.conf pointing at resolved's stub (127.0.0.53) names no server of the interface.
		if servers := slices.DeleteFunc(parseResolvConf(string(conf)), netip.Addr.IsLoopback); len(servers) > 0 {
			return servers
		}
	}
	return nil
}
