package main

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"ThroneCore/crown/desktop"
)

const qtRestartTimeout = 60 * time.Second

var (
	errQtRestart = errors.New("Invalid Crown restart arguments.")
	errQtOwner   = errors.New("Crown Simple could not confirm that the previous instance exited.")
)

// Qt drops payloads before restarting. Only -tray may accompany its PID.
// Waiting grants no ownership. RunLibrary still validates the action and claims it.
func prepareLaunch(args []string, headless string, wait func(int, time.Duration) error) ([]string, error) {
	if err := desktop.CheckLaunch(args, headless); err != nil {
		return nil, err
	}
	for i, arg := range args {
		value, ok := strings.CutPrefix(arg, "-wait_pid=")
		if !ok {
			if arg == "-wait_pid" || arg == "--wait_pid" || strings.HasPrefix(arg, "--wait_pid=") {
				return nil, errQtRestart
			}
			continue
		}
		if len(args) > 2 || (len(args) == 2 && args[1-i] != "-tray") {
			return nil, errQtRestart
		}
		pid, err := strconv.ParseInt(value, 10, 32)
		if err != nil || pid <= 0 || int(pid) == os.Getpid() || strconv.FormatInt(pid, 10) != value {
			return nil, errQtRestart
		}
		if err := wait(int(pid), qtRestartTimeout); err != nil {
			return nil, errQtOwner
		}
		if len(args) == 2 {
			return []string{"-tray"}, nil
		}
		return nil, nil
	}
	return args, nil
}
