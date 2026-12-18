package netwatch

import "strings"

// The adapter words of «Починка»'s winTunnelKind (src/crown/repair/os/OsPlatform_win.cpp), one rule for both: an adapter
// «Починка» counts as another VPN is never the physical network. TestVPNWordsMatchRepair keeps the lists equal.
var (
	// systemAdapterWords are the OS's own adapters, never a VPN by name: Teredo, 6to4, ISATAP and IP-HTTPS are tunnels by
	// their type, and Hyper-V's switches carry the host's real network.
	systemAdapterWords = []string{"teredo", "6to4", "isatap", "ip-https", "hyper-v", "loopback"}
	// vpnAdapterWords name the adapters VPNs install that report themselves as Ethernet: Radmin VPN («Famatech Radmin VPN
	// Ethernet Adapter»), TAP-Windows, OpenVPN's, WireGuard's.
	vpnAdapterWords = []string{"wintun", "wireguard", "tap-windows", "tap-win32", "openvpn", "vpn", "tunnel"}
)

// vpnAdapter reports whether a Windows adapter, by its description and friendly name, is one a VPN installed.
func vpnAdapter(description, name string) bool {
	description, name = strings.ToLower(description), strings.ToLower(name)
	for _, word := range systemAdapterWords {
		if strings.Contains(description, word) {
			return false
		}
	}
	for _, word := range vpnAdapterWords {
		if strings.Contains(description, word) || strings.Contains(name, word) {
			return true
		}
	}
	return false
}
