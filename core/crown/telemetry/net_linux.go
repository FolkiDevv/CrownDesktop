package telemetry

import (
	"os"
	"path/filepath"
	"strings"
)

// interfaceKind reads /sys/class/net/<name>: a wireless directory is Wi-Fi, ARPHRD_ETHER (type 1) otherwise Ethernet.
func interfaceKind(_ int, name string) string {
	if name == "" || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return NetOther
	}
	dir := filepath.Join("/sys/class/net", name)
	for _, wireless := range []string{"wireless", "phy80211"} {
		if _, err := os.Stat(filepath.Join(dir, wireless)); err == nil {
			return NetWifi
		}
	}
	if kind, err := os.ReadFile(filepath.Join(dir, "type")); err == nil && strings.TrimSpace(string(kind)) == "1" {
		return NetEthernet
	}
	return NetOther
}
