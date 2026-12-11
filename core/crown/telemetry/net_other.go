//go:build !windows && !linux

package telemetry

// interfaceKind: macOS tells Wi-Fi from Ethernet only through SystemConfiguration, which the core does not link.
func interfaceKind(int, string) string { return NetOther }
