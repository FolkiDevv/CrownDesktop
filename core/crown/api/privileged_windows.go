package api

import "golang.org/x/sys/windows"

// privileged reports whether the core runs elevated: it must not then write under a directory the user can change.
func privileged() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}
