//go:build unix

package main

import (
	"context"
	"time"

	"golang.org/x/sys/unix"
)

func waitQtOwner(pid int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		// Signal zero only probes existence. Permission errors cannot prove exit.
		switch err := unix.Kill(pid, 0); err {
		case unix.ESRCH:
			return nil
		case nil:
		default:
			return err
		}
		time.Sleep(min(100*time.Millisecond, time.Until(deadline)))
	}
	return context.DeadlineExceeded
}
