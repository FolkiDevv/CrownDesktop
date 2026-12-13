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

// swapNames exchanges what is at a and at b in one call: renamex_np(2) with RENAME_SWAP (APFS and HFS+, macOS 10.12
// and later).
func swapNames(a, b string) error {
	if err := unix.RenamexNp(a, b, unix.RENAME_SWAP); err != nil {
		return &os.LinkError{Op: "renamex_np", Old: a, New: b, Err: err}
	}
	return nil
}
