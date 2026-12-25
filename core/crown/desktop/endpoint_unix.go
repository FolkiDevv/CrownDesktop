//go:build darwin || linux

package desktop

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

func privateDir() (string, error) {
	return privateDirFor("crown-ipc-297")
}

func privateDirFor(name string) (string, error) {
	// Keep AF_UNIX names short even with a long TMPDIR on macOS.
	dir := fmt.Sprintf("/tmp/%s-%d", name, os.Geteuid())
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return "", os.ErrPermission
	}
	return dir, nil
}

func tryLock(f *os.File) (bool, error) {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if err == unix.EWOULDBLOCK {
		return false, nil
	}
	return err == nil, err
}

func address(dir, token string) string         { return filepath.Join(dir, token) }
func listen(name string) (net.Listener, error) { return net.Listen("unix", name) }

func peerPID(c net.Conn) (int, error) {
	raw, err := c.(*net.UnixConn).SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid int
	var check error
	if err := raw.Control(func(fd uintptr) { pid, check = socketPID(int(fd)) }); err != nil {
		return 0, err
	}
	return pid, check
}
