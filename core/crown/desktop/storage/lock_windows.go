//go:build windows

package storage

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// lockFile opens the lock as DataDirLock does on Windows: share-read only, so a second owner gets a sharing
// violation while ReadOwner can still open it.
func lockFile(path string) (*os.File, error) {
	return openLockFile(path, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL)
}

func lockExisting(path string) (*os.File, error) {
	return openLockFile(path, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT)
}

func openLockFile(path string, disposition, flags uint32) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil,
		disposition, flags, 0)
	if err != nil {
		if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return nil, ErrBusy
		}
		return nil, &os.PathError{Op: "lock", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

func unlockFile(*os.File) error { return nil }

// readOwnerBytes needs FILE_SHARE_WRITE: the owner's handle already holds write access.
func readOwnerBytes(path string) ([]byte, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxOwnerRecord))
}
