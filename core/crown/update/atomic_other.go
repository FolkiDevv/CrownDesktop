//go:build !linux && !darwin

package update

import "errors"

// linkName and swapNames: the installation step runs on Linux and macOS only (Windows has its installer). Without
// them the step moves the old name aside and renames twice.
func linkName(string, string) error { return errors.ErrUnsupported }

func swapNames(string, string) error { return errors.ErrUnsupported }
