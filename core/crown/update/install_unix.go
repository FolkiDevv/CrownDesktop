//go:build unix

package update

import (
	"bufio"
	"errors"
	"os"
	"runtime"
	"strings"
	"syscall"
)

// privileged: root, a setuid or setgid core, or (Linux) a core with file capabilities. The installation step must
// write only what the user who runs Crown can.
func privileged() bool {
	if os.Geteuid() == 0 || os.Geteuid() != os.Getuid() || os.Getegid() != os.Getgid() {
		return true
	}
	return runtime.GOOS == "linux" && hasEffectiveCapabilities()
}

// hasEffectiveCapabilities reads CapEff of /proc/self/status; unreadable counts as privileged.
func hasEffectiveCapabilities() bool {
	status, err := os.Open("/proc/self/status")
	if err != nil {
		return true
	}
	defer status.Close()
	scanner := bufio.NewScanner(status)
	for scanner.Scan() {
		if value, ok := strings.CutPrefix(scanner.Text(), "CapEff:"); ok {
			return strings.Trim(strings.TrimSpace(value), "0") != ""
		}
	}
	return true
}

func isReadOnlyFS(err error) bool {
	return errors.Is(err, syscall.EROFS)
}
