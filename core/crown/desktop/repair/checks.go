package repair

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strings"

	shared "ThroneCore/crown/repair"
)

// Method is the connection method the client actually uses now (the contract's connection_method).
type Method string

const (
	MethodTUN         Method = "tun"
	MethodSystemProxy Method = "system_proxy"
	// MethodProxyOnly is «Только прокси» (#165): neither TUN nor the system proxy.
	MethodProxyOnly Method = "proxy_only"
)

// ErrUnsupported: the probe does not exist on this platform.
var ErrUnsupported = errors.New("repair: not supported on this platform")

// ServiceState is what the OS says about the TUN service (the Windows scheduled task of the elevation grant).
type ServiceState int

const (
	// ServiceUnknown: the probe failed; neither a finding nor a pass.
	ServiceUnknown ServiceState = iota
	ServiceMissing
	ServiceStopped
	ServiceRunning
)

// Adapter is an up tunnel interface carrying a default route.
type Adapter struct{ Name, Description string }

// Process is one running process.
type Process struct {
	PID  int
	Name string
}

// Listener is a TCP listener; PID 0 when the OS does not say (another user's process).
type Listener struct {
	Port    int
	PID     int
	Process string
}

// Endpoint is one server of a system proxy.
type Endpoint struct {
	Scheme string
	Host   string
	Port   int
}

// Local reports whether the endpoint is this machine.
func (e Endpoint) Local() bool {
	h := strings.ToLower(strings.Trim(e.Host, "[]"))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// ProxySlot is one place the OS keeps a system proxy (Windows "lan", GNOME "gnome", macOS "<service>|web"...).
type ProxySlot struct {
	ID        string
	Enabled   bool
	Endpoints []Endpoint
}

// Platform is the OS behind the client's checks. Every probe is read-only; the two actions (EnableService,
// DisableProxySlot) are used by fixes only, through the journal. A probe this OS does not have returns
// ErrUnsupported; any other error is no answer, never a pass.
type Platform interface {
	OS() string
	// Service: the state of the TUN service; ErrUnsupported where TUN asks for the rights at connect.
	Service(ctx context.Context) (ServiceState, error)
	// FirewallBlocks: the names of enabled outbound block rules for programs in an active firewall profile.
	FirewallBlocks(ctx context.Context, programs []string) ([]string, error)
	// DefaultRouteTunnels: up tunnel interfaces carrying a default route.
	DefaultRouteTunnels(ctx context.Context) ([]Adapter, error)
	Processes(ctx context.Context) ([]Process, error)
	// Listeners on ports; an error means the table could not be read, and an empty answer then means nothing.
	Listeners(ctx context.Context, ports []int) ([]Listener, error)
	ProxySlots(ctx context.Context) ([]ProxySlot, error)
	// EnableService enables the TUN service (fix service_started); DisableProxySlot switches one slot off and returns
	// what to put back (fix stale_proxy_cleared). Both ErrUnsupported where there is no such action.
	EnableService(ctx context.Context, enabled bool) error
	DisableProxySlot(ctx context.Context, id string) (restore func() error, stillOff func() (bool, error), err error)
}

func notChecked(reason shared.Skip, note string) shared.StepResult {
	r := shared.NotChecked(reason)
	r.Note = note
	return r
}

// DecideService is «Служба TUN». corePrivileged: the core has the rights already (an elevated Crown, a setuid core),
// so TUN connects without the service.
func DecideService(method Method, corePrivileged bool, state ServiceState, err error) shared.StepResult {
	switch {
	case method != MethodTUN:
		return notChecked(shared.SkipNotApplicable, "")
	case corePrivileged:
		r := shared.Ok()
		r.Note = "core_privileged"
		return r
	case errors.Is(err, ErrUnsupported):
		return notChecked(shared.SkipUnsupportedOS, "")
	case err != nil:
		r := shared.Warning()
		r.Note = "service probe failed"
		return r
	}
	switch state {
	case ServiceMissing:
		return shared.Failed(shared.FindingServiceMissing)
	case ServiceStopped:
		return shared.Failed(shared.FindingServiceStopped)
	case ServiceRunning:
		return shared.Ok()
	}
	r := shared.Warning()
	r.Note = "service state unknown"
	return r
}

// DecideFirewall is «Брандмауэр».
func DecideFirewall(rules []string, err error) shared.StepResult {
	switch {
	case errors.Is(err, ErrUnsupported):
		return notChecked(shared.SkipUnsupportedOS, "")
	case len(rules) > 0:
		r := shared.Failed(shared.FindingFirewallBlock)
		r.Note = strings.Join(rules, "; ")
		return r
	case err != nil:
		// Fail closed: a policy that could not be read is not «ok».
		r := shared.Warning()
		r.Note = "firewall policy not read"
		return r
	}
	return shared.Ok()
}

// ConflictInputs is what «Другой VPN» needs to tell Crown's own adapter and processes from others.
type ConflictInputs struct {
	// OwnTunActive: Crown's own VPN runs in TUN mode now; its adapter (OwnTunPrefix, every utun on macOS) is left out.
	OwnTunActive bool
	OwnTunPrefix string
	OS           string
	// OwnPIDs: this process, Crown's core and its own TUN service.
	OwnPIDs []int
	// ClientNames: executable names of other proxy clients, lower case without ".exe".
	ClientNames []string
}

// DefaultClientNames are the clients that hold the same ports and routes as Crown.
var DefaultClientNames = []string{"throne", "nekoray", "nekobox", "crown"}

func clientKey(name string) string {
	name = strings.ToLower(filepath.Base(strings.ReplaceAll(name, `\`, "/")))
	return strings.TrimSuffix(name, ".exe")
}

// DecideOtherVPN is «Другой VPN»: fail with other_tun and/or other_client. A probe that failed with nothing found is
// a warning, not a pass.
func DecideOtherVPN(in ConflictInputs, adapters []Adapter, adaptersErr error, procs []Process, procsErr error) shared.StepResult {
	var findings []shared.Finding
	var notes []string
	var foreign []string
	for _, a := range adapters {
		if in.OwnTunActive {
			if in.OwnTunPrefix != "" && strings.HasPrefix(strings.ToLower(a.Name), strings.ToLower(in.OwnTunPrefix)) {
				continue
			}
			if in.OS == "darwin" && strings.HasPrefix(a.Name, "utun") {
				continue
			}
		}
		if a.Description != "" && a.Description != a.Name {
			foreign = append(foreign, a.Name+" ("+a.Description+")")
		} else {
			foreign = append(foreign, a.Name)
		}
	}
	if len(foreign) > 0 {
		findings = append(findings, shared.FindingOtherTUN)
		notes = append(notes, "another VPN adapter carries the default route: "+strings.Join(foreign, ", "))
	}
	names := in.ClientNames
	if names == nil {
		names = DefaultClientNames
	}
	var clients []string
	seen := map[int]bool{}
	for _, p := range procs {
		if slices.Contains(in.OwnPIDs, p.PID) || seen[p.PID] || !slices.Contains(names, clientKey(p.Name)) {
			continue
		}
		seen[p.PID] = true
		clients = append(clients, fmt.Sprintf("%s (pid %d)", p.Name, p.PID))
	}
	if len(clients) > 0 {
		findings = append(findings, shared.FindingOtherClient)
		notes = append(notes, "another proxy client runs: "+strings.Join(clients, ", "))
	}
	if len(findings) > 0 {
		r := shared.Failed(findings...)
		r.Note = strings.Join(notes, "; ")
		return r
	}
	if errors.Is(adaptersErr, ErrUnsupported) && errors.Is(procsErr, ErrUnsupported) {
		return notChecked(shared.SkipUnsupportedOS, "")
	}
	if adaptersErr != nil || procsErr != nil {
		r := shared.Warning()
		r.Note = "not every probe answered"
		return r
	}
	return shared.Ok()
}

// ProxyPortInputs is what «Системный прокси и порт» needs.
type ProxyPortInputs struct {
	// Port is Crown's local mixed port (inbound_socks_port).
	Port         int
	Method       Method
	VPNConnected bool
	// OwnPIDs: Crown's running core and this process. While Crown is connected, a listener on Port whose owner the
	// OS hides (PID 0) is Crown's too.
	OwnPIDs []int
}

// ProxyPortScan is what the platform answered.
type ProxyPortScan struct {
	Slots     []ProxySlot
	SlotsErr  error
	Listeners []Listener
	// ListenersErr: the socket table could not be read; a stale proxy is then not judged.
	ListenersErr error
}

// LocalPorts are the ports the scan needs: Crown's and every local port a slot points at.
func LocalPorts(port int, slots []ProxySlot) []int {
	ports := []int{}
	if port > 0 {
		ports = append(ports, port)
	}
	for _, s := range slots {
		for _, e := range s.Endpoints {
			if e.Local() && e.Port > 0 && !slices.Contains(ports, e.Port) {
				ports = append(ports, e.Port)
			}
		}
	}
	return ports
}

func (in ProxyPortInputs) own(l Listener) bool {
	if l.PID != 0 {
		return slices.Contains(in.OwnPIDs, l.PID)
	}
	return l.Port == in.Port && in.VPNConnected
}

func describe(l Listener) string {
	if l.PID == 0 {
		return "a process the OS does not name"
	}
	return fmt.Sprintf("%s (pid %d)", l.Process, l.PID)
}

// staleSlot: enabled, and every endpoint is local with nobody listening.
func staleSlot(s ProxySlot, byPort map[int][]Listener) bool {
	if !s.Enabled || len(s.Endpoints) == 0 {
		return false
	}
	for _, e := range s.Endpoints {
		if !e.Local() || e.Port == 0 || len(byPort[e.Port]) > 0 {
			return false
		}
	}
	return true
}

// DecideProxyPort is «Системный прокси и порт»:
//   - port_busy (fail): another process listens on Crown's port;
//   - stale_proxy (fail): an enabled proxy points only at local ports nobody listens on;
//   - foreign_proxy (warn): an enabled proxy points at another live address; fail when the method is the system proxy
//     and Crown is connected;
//   - the system proxy method, connected, and no enabled proxy points at Crown's port: fail.
//
// Fail closed: with the socket table unread neither a busy port nor a stale proxy is judged, and the result is a
// warning at best.
func DecideProxyPort(in ProxyPortInputs, scan ProxyPortScan) shared.StepResult {
	if errors.Is(scan.SlotsErr, ErrUnsupported) && errors.Is(scan.ListenersErr, ErrUnsupported) {
		return notChecked(shared.SkipUnsupportedOS, "")
	}
	byPort := map[int][]Listener{}
	for _, l := range scan.Listeners {
		byPort[l.Port] = append(byPort[l.Port], l)
	}
	complete := scan.ListenersErr == nil
	var findings []shared.Finding
	var notes []string
	var holders []string
	for _, l := range byPort[in.Port] {
		if !in.own(l) {
			holders = append(holders, describe(l))
		}
	}
	busy := complete && len(holders) > 0
	if busy {
		findings = append(findings, shared.FindingPortBusy)
		notes = append(notes, fmt.Sprintf("port %d is held by %s", in.Port, strings.Join(holders, ", ")))
	}
	var stale, foreign, pointsAtOwn bool
	for _, s := range scan.Slots {
		if !s.Enabled || len(s.Endpoints) == 0 {
			continue
		}
		if complete && staleSlot(s, byPort) {
			stale = true
			notes = append(notes, fmt.Sprintf("system proxy %s points at a local port where nothing listens", s.ID))
			continue
		}
		for _, e := range s.Endpoints {
			if !e.Local() {
				foreign = true
				notes = append(notes, fmt.Sprintf("system proxy %s points at another host", s.ID))
				continue
			}
			ls := byPort[e.Port]
			if len(ls) == 0 {
				continue
			}
			if slices.ContainsFunc(ls, in.own) {
				if e.Port == in.Port {
					pointsAtOwn = true
				}
				continue
			}
			foreign = true
			notes = append(notes, fmt.Sprintf("system proxy %s points at %s", s.ID, describe(ls[0])))
		}
	}
	if stale {
		findings = append(findings, shared.FindingStaleProxy)
	}
	if foreign {
		findings = append(findings, shared.FindingForeignProxy)
	}
	ownMissing := in.Method == MethodSystemProxy && in.VPNConnected && !pointsAtOwn
	if ownMissing {
		notes = append(notes, fmt.Sprintf("the system proxy does not point at Crown's port %d while Crown is connected", in.Port))
	}
	if !complete {
		notes = append(notes, "the listening sockets could not be read: port and stale proxy not judged")
	}
	if scan.SlotsErr != nil && !errors.Is(scan.SlotsErr, ErrUnsupported) {
		notes = append(notes, "the system proxy could not be read")
	}
	var r shared.StepResult
	switch {
	case busy || stale || ownMissing || (foreign && in.Method == MethodSystemProxy && in.VPNConnected):
		r = shared.Failed(findings...)
	case foreign || !complete || (scan.SlotsErr != nil && !errors.Is(scan.SlotsErr, ErrUnsupported)):
		r = shared.Warning(findings...)
	default:
		r = shared.Ok()
	}
	r.Note = strings.Join(notes, "; ")
	return r
}
