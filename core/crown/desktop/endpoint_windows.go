package desktop

import (
	"net"
	"os"
	"path/filepath"

	"github.com/tailscale/go-winio"
	"golang.org/x/sys/windows"
)

func privateDir() (string, error) {
	return privateDirFor("crown-ipc-297")
}

func privateDirFor(name string) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir = filepath.Join(dir, name)
	return dir, os.MkdirAll(dir, 0700)
}

func tryLock(f *os.File) (bool, error) {
	// Leave the owner record readable by the second instance.
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{Offset: 4096})
	if err == windows.ERROR_LOCK_VIOLATION {
		return false, nil
	}
	return err == nil, err
}

func address(_, token string) string { return `\\.\pipe\crown-ipc-297-` + token }

func listen(name string) (net.Listener, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return winio.ListenPipe(name, &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;" + user.User.Sid.String() + ")",
	})
}

func peerPID(c net.Conn) (int, error) {
	f, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return 0, os.ErrInvalid
	}
	var pid uint32
	err := windows.GetNamedPipeClientProcessId(windows.Handle(f.Fd()), &pid)
	return int(pid), err
}
