package desktop

import (
	"errors"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

// Run starts the isolated probe or forwards an activation to its owner.
func Run(action, mode string, once bool) error {
	if !validAction(action) {
		return errors.New("invalid activation")
	}
	switch mode {
	case "normal", "version", "partial", "stall":
	default:
		return errors.New("invalid probe mode")
	}
	dir, err := privateDir()
	if err != nil {
		return err
	}
	o, err := claim(dir, action)
	if err != nil || o == nil {
		return err
	}
	defer o.close()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	binaries := filepath.Dir(exe)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	c, err := startCore(binaries, dir)
	if err != nil {
		return err
	}
	defer c.close()
	actions := make(chan activation)
	go o.accept(actions)
	s := state{ready: true, revision: 1}
	s.activate(action)
	launch := func() (*ui, error) { return startUI(binaries, mode, &s) }
	return serve(launch, once, &s, c.done, actions, stop)
}
