package netwatch

import (
	"context"
	"net/netip"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/sagernet/sing/common/control"
	rib "golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

const errNetDown = syscall.ENETDOWN

// defaultRoutes reads the routing table as auto_detect_interface does on macOS (sing-tun's monitor_darwin.go), the
// scoped default routes of interfaces that are not the primary one included.
func defaultRoutes() ([]route, error) {
	table, err := rib.FetchRIB(unix.AF_UNSPEC, rib.RIBTypeRoute, 0)
	if err != nil {
		return nil, err
	}
	messages, err := rib.ParseRIB(rib.RIBTypeRoute, table)
	if err != nil {
		return nil, err
	}
	var routes []route
	for _, raw := range messages {
		message, ok := raw.(*rib.RouteMessage)
		if !ok || message.Flags&unix.RTF_UP == 0 || len(message.Addrs) <= unix.RTAX_NETMASK {
			continue
		}
		// A route that drops packets leads nowhere; a host route to 0.0.0.0 is not a default.
		if message.Flags&(unix.RTF_REJECT|unix.RTF_BLACKHOLE|unix.RTF_HOST) != 0 {
			continue
		}
		if !unspecifiedAddr(message.Addrs[unix.RTAX_DST]) {
			continue
		}
		if mask := message.Addrs[unix.RTAX_NETMASK]; mask != nil && !unspecifiedAddr(mask) {
			continue
		}
		var gateway netip.Addr
		switch addr := message.Addrs[unix.RTAX_GATEWAY].(type) {
		case *rib.Inet4Addr:
			gateway = netip.AddrFrom4(addr.IP)
		case *rib.Inet6Addr:
			gateway = netip.AddrFrom16(addr.IP)
		default:
			// A link address: the route is on-link.
			if _, isIPv6 := message.Addrs[unix.RTAX_DST].(*rib.Inet6Addr); isIPv6 {
				gateway = netip.IPv6Unspecified()
			} else {
				gateway = netip.IPv4Unspecified()
			}
		}
		routes = append(routes, route{index: message.Index, gateway: gateway})
	}
	return routes, nil
}

func unspecifiedAddr(addr rib.Addr) bool {
	switch addr := addr.(type) {
	case *rib.Inet4Addr:
		return addr.IP == [4]byte{}
	case *rib.Inet6Addr:
		return addr.IP == [16]byte{}
	}
	return false
}

// Crown's TUN and other VPNs are utun; IPsec, PPP (L2TP, PPTP) and the IPv6 transition tunnels are not a physical
// network either, nor are AirDrop's and the low-latency WLAN interfaces.
var virtualPrefixes = []string{"utun", "ipsec", "ppp", "gif", "stf", "awdl", "llw"}

func kindOf(ifc control.Interface) kind {
	for _, prefix := range virtualPrefixes {
		if strings.HasPrefix(ifc.Name, prefix) {
			return kind{virtual: true}
		}
	}
	// No WWAN interfaces on macOS: a phone's hotspot is Wi-Fi or USB Ethernet.
	return kind{}
}

// interfaceDNS is SystemConfiguration's DNS configuration for the interface, as `scutil --dns` prints it: the
// resolvers scoped to it, else the default ones bound to it.
func interfaceDNS(index int, _ string) []netip.Addr {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--dns").Output()
	if err != nil {
		return nil
	}
	return parseScutilDNS(string(output), index)
}
