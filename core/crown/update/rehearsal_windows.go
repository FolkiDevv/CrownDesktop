package update

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func rehearsalSupported() error { return nil }

// rehearsalPrivileged: an elevated token. A rehearsal never asks for elevation and refuses to run with it. Tests
// replace it.
var rehearsalPrivileged = func() bool { return windows.GetCurrentProcessToken().IsElevated() }

// openNoReparse opens name itself, a link or a junction too, for access; a folder takes backup semantics.
func openNoReparse(name string, access, disposition, flags uint32) (windows.Handle, error) {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return windows.InvalidHandle, err
	}
	handle, err := windows.CreateFile(path, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, disposition,
		flags|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return windows.InvalidHandle, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return handle, nil
}

// lockRoot takes the lock of a rehearsal's folder without waiting: LockFileEx on its lock file. Windows releases it
// when the handle closes, also when the process is killed.
func lockRoot(root string) (func(), error) {
	name := filepath.Join(root, stageLock)
	handle, err := openNoReparse(name, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		windows.CloseHandle(handle)
		return nil, err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		windows.CloseHandle(handle)
		return nil, fmt.Errorf("%w: %s is not a file", ErrRehearsalRoot, name)
	}
	overlapped := new(windows.Overlapped)
	err = windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, overlapped)
	if err != nil {
		windows.CloseHandle(handle)
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, ErrRehearsalBusy
		}
		return nil, err
	}
	return func() { windows.CloseHandle(handle) }, nil
}

// fileIdentity names what is at name, not following a link or a junction: its volume and file index, which a rename
// keeps.
func fileIdentity(name string) (string, error) {
	handle, err := openNoReparse(name, 0, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return "", err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return "", fmt.Errorf("%s is a link", name)
	}
	return fmt.Sprintf("%x:%x:%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow), nil
}
