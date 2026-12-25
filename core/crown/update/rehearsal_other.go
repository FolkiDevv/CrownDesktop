//go:build !linux && !darwin && !windows

package update

import "errors"

// A rehearsal runs on the platforms of Crown only.
func rehearsalSupported() error { return errors.ErrUnsupported }

var rehearsalPrivileged = func() bool { return true }

func lockRoot(string) (func(), error) { return nil, errors.ErrUnsupported }

func fileIdentity(string) (string, error) { return "", errors.ErrUnsupported }
