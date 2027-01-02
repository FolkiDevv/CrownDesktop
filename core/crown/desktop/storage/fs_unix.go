//go:build !windows

package storage

import (
	"os"

	"golang.org/x/sys/unix"
)

// Do not block on a FIFO swapped in after checking the regular file.
const returnReadFlags = os.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW

func dirWritable(dir string) bool { return unix.Access(dir, unix.W_OK) == nil }

// FreeSpace is the space the current user may still write on the volume of dir.
func FreeSpace(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, &os.PathError{Op: "statfs", Path: dir, Err: err}
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

// syncDir makes a rename durable.
func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func singleReturnFile(f *os.File) bool {
	var st unix.Stat_t
	return unix.Fstat(int(f.Fd()), &st) == nil && st.Nlink == 1
}
