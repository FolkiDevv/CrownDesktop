package update

import (
	"os"

	"golang.org/x/sys/unix"
)

// linkName gives what is at name a second name: linkat(2) without AT_SYMLINK_FOLLOW, so a link gets a second name
// itself, not its target.
func linkName(name, second string) error {
	if err := unix.Linkat(unix.AT_FDCWD, name, unix.AT_FDCWD, second, 0); err != nil {
		return &os.LinkError{Op: "link", Old: name, New: second, Err: err}
	}
	return nil
}

// swapNames exchanges what is at a and at b in one call: renameat2(2) with RENAME_EXCHANGE. Linux has no bundle to
// replace; the tests run the swap of macOS with it.
func swapNames(a, b string) error {
	if err := unix.Renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE); err != nil {
		return &os.LinkError{Op: "renameat2", Old: a, New: b, Err: err}
	}
	return nil
}
