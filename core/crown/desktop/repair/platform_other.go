//go:build !windows && !linux

package repair

import (
	"bufio"
	"context"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// otherPlatform (macOS and the rest): the processes from ps; everything else is not ported yet and answers
// ErrUnsupported, which says nothing for or against the connection.
type otherPlatform struct{}

// NewPlatform returns the probes of this OS; taskName is for Windows only.
func NewPlatform(string) Platform { return otherPlatform{} }

func (otherPlatform) OS() string { return runtime.GOOS }

func (otherPlatform) Service(context.Context) (ServiceState, error) {
	return ServiceUnknown, ErrUnsupported
}

func (otherPlatform) FirewallBlocks(context.Context, []string) ([]string, error) {
	return nil, ErrUnsupported
}

func (otherPlatform) DefaultRouteTunnels(context.Context) ([]Adapter, error) {
	return nil, ErrUnsupported
}

func (otherPlatform) Listeners(context.Context, []int) ([]Listener, error) {
	return nil, ErrUnsupported
}

func (otherPlatform) ProxySlots(context.Context) ([]ProxySlot, error) { return nil, ErrUnsupported }

func (otherPlatform) EnableService(context.Context, bool) error { return ErrUnsupported }

func (otherPlatform) DisableProxySlot(context.Context, string) (func() error, func() (bool, error), error) {
	return nil, nil, ErrUnsupported
}

func (otherPlatform) Processes(ctx context.Context) ([]Process, error) {
	out, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,comm=").Output()
	if err != nil {
		return nil, err
	}
	var procs []Process
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		pidText, name, ok := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		pid, err := strconv.Atoi(pidText)
		if !ok || err != nil {
			continue
		}
		procs = append(procs, Process{PID: pid, Name: strings.TrimSpace(name)})
	}
	return procs, nil
}
