//go:build darwin || linux

package desktop

import (
	"os/exec"
	"runtime"
)

func openCardLink(page string) bool {
	path := "/usr/bin/xdg-open"
	if runtime.GOOS == "darwin" {
		path = "/usr/bin/open"
	}
	cmd := exec.Command(path, page)
	if cmd.Start() != nil {
		return false
	}
	go func() { _ = cmd.Wait() }()
	return true
}
