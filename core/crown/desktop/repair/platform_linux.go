//go:build linux

package repair

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// linuxPlatform reads /proc and /sys. TUN asks for the rights at connect (no service); the firewall and the desktop
// proxies of GNOME and KDE are not ported yet: they answer ErrUnsupported and say nothing.
type linuxPlatform struct{}

// NewPlatform returns the probes of this OS; taskName is for Windows only.
func NewPlatform(string) Platform { return linuxPlatform{} }

func (linuxPlatform) OS() string { return "linux" }

func (linuxPlatform) Service(context.Context) (ServiceState, error) {
	return ServiceUnknown, ErrUnsupported
}

func (linuxPlatform) FirewallBlocks(context.Context, []string) ([]string, error) {
	return nil, ErrUnsupported
}

func (linuxPlatform) EnableService(context.Context, bool) error { return ErrUnsupported }

func (linuxPlatform) ProxySlots(context.Context) ([]ProxySlot, error) { return nil, ErrUnsupported }

func (linuxPlatform) DisableProxySlot(context.Context, string) (func() error, func() (bool, error), error) {
	return nil, nil, ErrUnsupported
}

func (linuxPlatform) Processes(context.Context) ([]Process, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var out []Process
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		comm, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err != nil {
			continue
		}
		out = append(out, Process{PID: pid, Name: strings.TrimSpace(string(comm))})
	}
	return out, nil
}

func (linuxPlatform) DefaultRouteTunnels(context.Context) ([]Adapter, error) {
	v4, err4 := os.ReadFile("/proc/net/route")
	v6, err6 := os.ReadFile("/proc/net/ipv6_route")
	if err4 != nil && err6 != nil {
		return nil, errors.Join(err4, err6)
	}
	devs := ParseProcNetRoute(string(v4))
	for _, d := range ParseProcNetIPv6Route(string(v6)) {
		devs = appendUnique(devs, d)
	}
	var out, ppp []Adapter
	others := 0
	for _, d := range devs {
		state, _ := os.ReadFile(filepath.Join("/sys/class/net", d, "operstate"))
		if s := strings.TrimSpace(string(state)); s == "down" {
			continue
		}
		_, tunFlags := os.Stat(filepath.Join("/sys/class/net", d, "tun_flags"))
		tunnel, isPPP := TunnelName(d)
		switch {
		case isPPP:
			ppp = append(ppp, Adapter{Name: d})
		case tunnel || tunFlags == nil:
			out = append(out, Adapter{Name: d})
		default:
			others++
		}
	}
	if others > 0 || len(out) > 0 {
		out = append(out, ppp...)
	}
	return out, nil
}

func (linuxPlatform) Listeners(_ context.Context, ports []int) ([]Listener, error) {
	var rows [][2]uint64
	read := false
	for _, name := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		text, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		read = true
		rows = append(rows, ParseProcNetTCP(string(text))...)
	}
	if !read {
		return nil, errors.New("repair: socket table not read")
	}
	want := map[uint64]int{}
	for _, r := range rows {
		if slices.Contains(ports, int(r[0])) {
			want[r[1]] = int(r[0])
		}
	}
	owners := socketOwners(want)
	var out []Listener
	for inode, port := range want {
		l := Listener{Port: port}
		if o, ok := owners[inode]; ok {
			l.PID, l.Process = o.PID, o.Name
		}
		out = append(out, l)
	}
	return out, nil
}

// socketOwners finds the processes holding the inodes; another user's process stays unknown (PID 0).
func socketOwners(inodes map[uint64]int) map[uint64]Process {
	out := map[uint64]Process{}
	if len(inodes) == 0 {
		return out
	}
	procs, _ := os.ReadDir("/proc")
	for _, p := range procs {
		pid, err := strconv.Atoi(p.Name())
		if err != nil {
			continue
		}
		fds, err := os.ReadDir(filepath.Join("/proc", p.Name(), "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join("/proc", p.Name(), "fd", fd.Name()))
			if err != nil || !strings.HasPrefix(link, "socket:[") {
				continue
			}
			inode, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(link, "socket:["), "]"), 10, 64)
			if err != nil {
				continue
			}
			if _, ok := inodes[inode]; ok {
				comm, _ := os.ReadFile(filepath.Join("/proc", p.Name(), "comm"))
				out[inode] = Process{PID: pid, Name: strings.TrimSpace(string(comm))}
			}
		}
	}
	return out
}
