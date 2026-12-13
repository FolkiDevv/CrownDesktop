//go:build !linux && !darwin

package update

import (
	"io/fs"
	"os"
)

// openNoFollow: the installation step runs on Linux and macOS only (Windows has its installer).
func openNoFollow(name string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag, perm)
}

// lockStage: the installation step runs on Linux and macOS only.
func lockStage(string) (func(), error) { return func() {}, nil }

// ownedByUser and private: the installation step runs on Linux and macOS only.
func ownedByUser(fs.FileInfo) bool { return true }

func private(fs.FileInfo) bool { return true }
