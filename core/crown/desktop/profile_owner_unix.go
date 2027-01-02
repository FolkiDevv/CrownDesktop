//go:build darwin || linux

package desktop

import (
	"os"
	"syscall"
)

const libraryAddressInUse = syscall.EADDRINUSE

func libraryParent() (string, error) { return os.UserConfigDir() }

func privateLibraryEntry(_ string, st os.FileInfo) bool {
	info, ok := st.Sys().(*syscall.Stat_t)
	if !ok || int(info.Uid) != os.Geteuid() {
		return false
	}
	if st.IsDir() {
		return st.Mode().Perm() == 0700
	}
	return info.Nlink == 1 && st.Mode().Perm()&0077 == 0
}
