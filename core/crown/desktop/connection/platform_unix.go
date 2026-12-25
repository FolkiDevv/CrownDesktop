//go:build !windows

package connection

import (
	"os/exec"
	"runtime"
)

// DefaultProxyBackend is the system proxy of this OS. Linux without gsettings (KDE alone, a bare WM) and any other
// OS refuse the mode instead of reporting a proxy that nothing reads.
func DefaultProxyBackend(runner Runner) ProxyBackend {
	switch runtime.GOOS {
	case "darwin":
		return &MacProxy{Runner: runner}
	case "linux":
		if path, err := exec.LookPath("gsettings"); err == nil {
			return &GnomeProxy{Runner: runner, Tool: path}
		}
	}
	return unsupportedProxy{}
}
