package netwatch

import (
	"testing"

	"ThroneCore/internal/winipcfg"
)

func TestKindOfRow(t *testing.T) {
	tests := []struct {
		name        string
		ifType      winipcfg.IfType
		description string
		alias       string
		want        kind
	}{
		{"wired", winipcfg.IfTypeEthernetCSMACD, "Intel(R) Ethernet Connection (17) I219-LM", "Ethernet", kind{}},
		{"wi-fi", winipcfg.IfTypeIEEE80211, "Intel(R) Wi-Fi 6E AX211 160MHz", "Wi-Fi", kind{}},
		{"hyper-v guest", winipcfg.IfTypeEthernetCSMACD, "Microsoft Hyper-V Network Adapter", "Ethernet", kind{}},
		// #218: measured in a test VM, IfType 6 with a default route through 26.0.0.1.
		{"radmin vpn", winipcfg.IfTypeEthernetCSMACD, "Famatech Radmin VPN Ethernet Adapter", "Radmin VPN", kind{virtual: true}},
		{"tap-windows", winipcfg.IfTypeEthernetCSMACD, "TAP-Windows Adapter V9", "OpenVPN TAP-Windows6", kind{virtual: true}},
		{"wintun", winipcfg.IfTypePropVirtual, "Wintun Userspace Tunnel", "throne-tun", kind{virtual: true}},
		{"teredo", winipcfg.IfTypeTunnel, "Microsoft Teredo Tunneling Adapter", "Teredo Tunneling Pseudo-Interface", kind{virtual: true}},
		{"loopback", winipcfg.IfTypeSoftwareLoopback, "Software Loopback Interface 1", "Loopback Pseudo-Interface 1", kind{virtual: true}},
		{"wwan", winipcfg.IfTypeWwanpp, "Generic Mobile Broadband Adapter", "Cellular", kind{cellular: true}},
	}
	for _, test := range tests {
		if got := kindOfRow(test.ifType, test.description, test.alias); got != test.want {
			t.Errorf("%s: kindOfRow = %+v, want %+v", test.name, got, test.want)
		}
	}
}
