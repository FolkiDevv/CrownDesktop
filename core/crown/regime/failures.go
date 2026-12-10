package regime

import (
	"runtime"
	"strings"
	"syscall"

	"ThroneCore/internal/scan"
)

// maxErrorDepth bounds the walk down an error chain, as in the Kotlin original.
const maxErrorDepth = 8

// networkGoneErrnos are the errno codes that mean the network or the interface is gone, by number for each OS whose
// numbering differs: the same numbers mean other things elsewhere (64 is EHOSTDOWN on macOS), so a set only applies
// on its own OS. The native syscall constants are checked on every OS.
var networkGoneErrnos = map[string]map[syscall.Errno]bool{
	"linux": {
		101: true, // ENETUNREACH
		100: true, // ENETDOWN
		103: true, // ECONNABORTED
		99:  true, // EADDRNOTAVAIL
		64:  true, // ENONET
	},
	"windows": {
		10051: true, // WSAENETUNREACH
		10050: true, // WSAENETDOWN
		10053: true, // WSAECONNABORTED
		10049: true, // WSAEADDRNOTAVAIL
	},
}

func init() { networkGoneErrnos["android"] = networkGoneErrnos["linux"] }

var nativeNetworkGone = []syscall.Errno{syscall.ENETUNREACH, syscall.ENETDOWN, syscall.ECONNABORTED, syscall.EADDRNOTAVAIL}

// networkGoneTexts is the fallback for errors that carry no errno: the texts of ProbeFailures.NETWORK_GONE in Kotlin,
// then the refusals of sing's control.BindToInterface when the interface to bind to has vanished.
var networkGoneTexts = []string{
	"ENETUNREACH", "Network is unreachable",
	"ENONET", "Machine is not on the network",
	"ENETDOWN", "Network is down",
	"ECONNABORTED", "Software caused connection abort",
	"EADDRNOTAVAIL", "Cannot assign requested address",
	"Binding socket to network",
	"interface not found", "no such network interface",
}

// IsNetworkGone tells a failure of the network itself (unreachable, down, aborted, the interface gone) from a
// failure of one address. It walks the error chain by hand, through Unwrap() error and Unwrap() []error, and stops
// 8 levels deep like the Kotlin original (errors.Is has no such bound).
func IsNetworkGone(err error) bool {
	return networkGone(err, 0, runtime.GOOS)
}

func networkGone(err error, depth int, goos string) bool {
	if err == nil || depth >= maxErrorDepth {
		return false
	}
	if err == scan.ErrNoEgress {
		return true
	}
	if errno, ok := err.(syscall.Errno); ok {
		if networkGoneErrnos[goos][errno] {
			return true
		}
		for _, target := range nativeNetworkGone {
			if errno == target {
				return true
			}
		}
	}
	message := strings.ToLower(err.Error())
	for _, text := range networkGoneTexts {
		if strings.Contains(message, strings.ToLower(text)) {
			return true
		}
	}
	switch e := err.(type) {
	case interface{ Unwrap() error }:
		return networkGone(e.Unwrap(), depth+1, goos)
	case interface{ Unwrap() []error }:
		for _, inner := range e.Unwrap() {
			if networkGone(inner, depth+1, goos) {
				return true
			}
		}
	}
	return false
}
