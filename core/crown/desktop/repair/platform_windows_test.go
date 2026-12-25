//go:build windows

package repair

import (
	"os"
	"slices"
	"testing"
)

// Read-only probes of this machine: the struct layouts of iphlpapi and Toolhelp hold.
func TestWindowsProbesReadOnly(t *testing.T) {
	p := NewPlatform("")
	procs, err := p.Processes(t.Context())
	if err != nil || !slices.ContainsFunc(procs, func(x Process) bool { return x.PID == os.Getpid() }) {
		t.Fatalf("processes: %v", err)
	}
	if _, err := p.Listeners(t.Context(), []int{1}); err != nil {
		t.Fatalf("listeners: %v", err)
	}
	if _, err := p.DefaultRouteTunnels(t.Context()); err != nil {
		t.Fatalf("routes: %v", err)
	}
	if _, err := p.ProxySlots(t.Context()); err != nil {
		t.Fatalf("proxy: %v", err)
	}
	if got := ParseWinProxy("http=127.0.0.1:8080;socks=[::1]:1080"); len(got) != 2 || got[1].Host != "::1" || got[1].Port != 1080 || !got[1].Local() {
		t.Fatalf("parse = %+v", got)
	}
}
