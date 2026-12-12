//go:build linux || darwin

package update

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// openNoFollow opens name, failing when it is a link.
func openNoFollow(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag|syscall.O_NOFOLLOW, perm)
}

// lockStage takes the lock of stage without waiting: a step holds it from the moment its stage exists, a recovery
// while it works on one. The kernel releases it when the process ends, killed or not. unlock releases it.
func lockStage(stage string) (unlock func(), err error) {
	file, err := openNoFollow(filepath.Join(stage, stageLock), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errStageBusy
		}
		return nil, err
	}
	return func() { file.Close() }, nil
}
