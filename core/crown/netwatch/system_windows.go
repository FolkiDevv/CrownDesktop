package netwatch

import (
	"net/netip"
	"syscall"

	"ThroneCore/internal/winipcfg"

	"github.com/sagernet/sing/common/control"
	"golang.org/x/sys/windows"
)

// WSAENETDOWN.
const errNetDown = syscall.Errno(10050)

func defaultRoutes() ([]route, error) {
	rows, err := winipcfg.GetIPForwardTable2(windows.AF_UNSPEC)
	if err != nil {
		return nil, err
	}
	var routes []route
	for _, row := range rows {
		if row.DestinationPrefix.PrefixLength != 0 || row.Loopback {
			continue
		}
		routes = append(routes, route{index: int(row.InterfaceIndex), gateway: row.NextHop.Addr()})
	}
	return routes, nil
}

// kindOf follows auto_detect_interface on Windows (sing-tun's monitor_windows.go): proprietary virtual adapters (Wintun,
// Crown's TUN and WireGuard among them) and loopback are never the physical network; neither are tunnel interfaces
// (Teredo, IP-HTTPS, 6to4). Nor, unlike auto_detect_interface, is a VPN's adapter that reports itself as Ethernet
// (vpnAdapter): Radmin VPN keeps a default route through it, and once the physical network loses its own, that route
// is the only one left (#218).
func kindOf(ifc control.Interface) kind {
	luid, err := winipcfg.LUIDFromIndex(uint32(ifc.Index))
	if err != nil {
		return kind{}
	}
	row, err := luid.Interface()
	if err != nil {
		return kind{}
	}
	return kindOfRow(row.Type, row.Description(), row.Alias())
}

func kindOfRow(ifType winipcfg.IfType, description, alias string) kind {
	switch ifType {
	case winipcfg.IfTypePropVirtual, winipcfg.IfTypeTunnel, winipcfg.IfTypeSoftwareLoopback:
		return kind{virtual: true}
	case winipcfg.IfTypeWwanpp, winipcfg.IfTypeWwanpp2:
		return kind{cellular: true}
	}
	if vpnAdapter(description, alias) {
		return kind{virtual: true}
	}
	return kind{}
}

// interfaceDNS is GetAdaptersAddresses' list for the interface.
func interfaceDNS(index int, _ string) []netip.Addr {
	luid, err := winipcfg.LUIDFromIndex(uint32(index))
	if err != nil {
		return nil
	}
	servers, err := luid.DNS()
	if err != nil {
		return nil
	}
	return servers
}
