//go:build !windows

package desktop

import "errors"

// QuitLibraryOwner is only available to the Windows installer.
func QuitLibraryOwner(pidText string, vm bool) error {
	return errors.ErrUnsupported
}
