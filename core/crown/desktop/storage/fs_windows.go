//go:build windows

package storage

import (
	"os"

	"golang.org/x/sys/windows"
)

const returnReadFlags = os.O_RDONLY

// fileAddFile is FILE_ADD_FILE: the right to create a file in a directory.
const fileAddFile = 0x0002

// dirWritable asks for write access to the directory itself; nothing is created.
func dirWritable(dir string) bool {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return false
	}
	h, err := windows.CreateFile(p, fileAddFile, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return false
	}
	windows.CloseHandle(h)
	return true
}

// FreeSpace is the space the current user may still write on the volume of dir.
func FreeSpace(dir string) (uint64, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var free, total, all uint64
	if err := windows.GetDiskFreeSpaceEx(p, &free, &total, &all); err != nil {
		return 0, &os.PathError{Op: "statfs", Path: dir, Err: err}
	}
	return free, nil
}

func syncDir(string) error { return nil }

func singleReturnFile(f *os.File) bool {
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) == nil &&
		info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 && info.NumberOfLinks == 1
}
