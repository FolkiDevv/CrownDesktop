package netwatch

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestVPNAdapter(t *testing.T) {
	tests := []struct {
		description, name string
		vpn               bool
	}{
		// #218: Radmin VPN's adapter reports IF_TYPE_ETHERNET_CSMACD.
		{"Famatech Radmin VPN Ethernet Adapter", "Radmin VPN", true},
		{"TAP-Windows Adapter V9", "Ethernet 3", true},
		{"TAP-Win32 Adapter OAS", "Local Area Connection", true},
		{"OpenVPN Data Channel Offload", "OpenVPN Connect DCO Adapter", true},
		{"WireGuard Tunnel", "wg0", true},
		{"Some Adapter", "Corporate VPN", true},
		{"Intel(R) Ethernet Connection (17) I219-LM", "Ethernet", false},
		{"Intel(R) Wi-Fi 6E AX211 160MHz", "Wi-Fi", false},
		{"Realtek USB GbE Family Controller", "Ethernet 2", false},
		// The host's network behind a Hyper-V external switch, even when the switch is named after a VPN.
		{"Hyper-V Virtual Ethernet Adapter", "vEthernet (VPN Switch)", false},
		{"Microsoft Hyper-V Network Adapter", "Ethernet", false},
		{"Microsoft Teredo Tunneling Adapter", "Teredo Tunneling Pseudo-Interface", false},
	}
	for _, test := range tests {
		if got := vpnAdapter(test.description, test.name); got != test.vpn {
			t.Errorf("vpnAdapter(%q, %q) = %v, want %v", test.description, test.name, got, test.vpn)
		}
	}
}

// TestVPNWordsMatchRepair: netwatch and «Починка» tell a VPN's adapter by the same words (#218).
func TestVPNWordsMatchRepair(t *testing.T) {
	source, err := os.ReadFile("../../../src/crown/repair/os/OsPlatform_win.cpp")
	if err != nil {
		t.Fatal(err)
	}
	lists := map[string][]string{}
	// for (const auto *system : {"teredo", ...}) and for (const auto *word : {"wintun", ...}) in winTunnelKind.
	for _, match := range regexp.MustCompile(`for \(const auto \*(\w+) : \{([^}]*)\}\)`).FindAllStringSubmatch(string(source), -1) {
		var words []string
		for _, quoted := range strings.Split(match[2], ",") {
			words = append(words, strings.Trim(strings.TrimSpace(quoted), `"`))
		}
		lists[match[1]] = words
	}
	if lists["system"] == nil || lists["word"] == nil {
		t.Fatalf("winTunnelKind's word lists not found in OsPlatform_win.cpp: update this test with its loops")
	}
	if got := lists["system"]; !slices.Equal(got, systemAdapterWords) {
		t.Errorf("winTunnelKind's system adapters %q, netwatch's %q", got, systemAdapterWords)
	}
	if got := lists["word"]; !slices.Equal(got, vpnAdapterWords) {
		t.Errorf("winTunnelKind's VPN words %q, netwatch's %q", got, vpnAdapterWords)
	}
}
