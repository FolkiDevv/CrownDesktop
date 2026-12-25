//go:build linux || darwin

package update

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

func rehearsalSupported() error { return nil }

// rehearsalPrivileged: root, setuid or setgid, or file capabilities (privileged). Tests replace it.
var rehearsalPrivileged = privileged

// lockRoot takes the lock of a rehearsal's folder without waiting, as lockStage does for a stage.
func lockRoot(root string) (func(), error) {
	unlock, err := lockStage(root)
	if errors.Is(err, errStageBusy) {
		return nil, ErrRehearsalBusy
	}
	return unlock, err
}

// fileIdentity names what is at name, not following a link: its device and inode, which a rename keeps.
func fileIdentity(name string) (string, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return "", err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return "", fmt.Errorf("%s is a link", name)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("%s has no inode", name)
	}
	return fmt.Sprintf("%x:%x", uint64(st.Dev), uint64(st.Ino)), nil
}
