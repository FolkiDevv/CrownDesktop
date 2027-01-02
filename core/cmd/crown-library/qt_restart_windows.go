package main

import (
	"context"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

func waitQtOwner(pid int, timeout time.Duration) error {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err == windows.ERROR_INVALID_PARAMETER {
		// The positive PID was already gone when we tried to open it.
		return nil
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	state, err := windows.WaitForSingleObject(h, uint32(timeout.Milliseconds()))
	if err != nil {
		return err
	}
	switch state {
	case windows.WAIT_OBJECT_0:
		return nil
	case uint32(windows.WAIT_TIMEOUT):
		return context.DeadlineExceeded
	default:
		return os.ErrInvalid
	}
}
