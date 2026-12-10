//go:build !windows

package api

import "os"

// privileged reports whether the core runs as root: it must not then write under a directory the user can change.
func privileged() bool {
	return os.Geteuid() == 0
}
