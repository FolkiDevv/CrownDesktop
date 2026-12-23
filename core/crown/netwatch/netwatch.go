// Package netwatch tells which physical network the desktop is on and when that changes: the desktop's counterpart of
// Android's Network and of PhysicalNetworkMonitor in Crown. The «Авто» watcher uses it to know which network a verdict
// belongs to, and sends its probes through it, past the TUN.
//
// A network is an interface connected to it: an interface that is up, has an address that is not link-local and a
// default route. Its Handle is issued when the interface connects and lives while the interface stays on the same
// network: the same interface index, default gateway and prefix. It survives another interface becoming the default,
// so Ethernet → Wi-Fi → Ethernet without unplugging the cable gives Ethernet its Handle back, as a cellular network on
// Android keeps its Network. An interface that goes down, loses its addresses or changes its gateway gets a new Handle
// when it comes back, as Wi-Fi on Android gets a new Network on every connection. Handles are not reused and do not
// outlive the process.
//
// The default network is the one sing-box's auto_detect_interface would pick (internal/netmon), never Crown's TUN or
// another VPN's adapter. Changes are reported as they come, flapping included: holding the rules over a change is the
// watcher's job (FolkiDevv/Crown#141).
//
// The identity rules live in a pure state machine over snapshots of interfaces (tracker); the OS calls are a thin layer.
// The package is for the desktop core: it starts internal/netmon, which Android's core must never do.
package netwatch

import (
	"fmt"
	"log"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"ThroneCore/internal/scan"

	"github.com/sagernet/sing/common/control"
)

// Handle identifies one physical network for as long as an interface stays connected to it; 0 is no network.
type Handle uint64

// Network is the physical default network; the zero value is no network.
type Network struct {
	Handle Handle
	// Name and Index are the interface's.
	Name  string
	Index int
	// Since is when this process first saw the network: when its Handle was issued.
	Since time.Time
	// Place names the network the same way in every process, unlike Handle: a hash of its gateway and prefix, or of the
	// interface for a mobile or an on-link one, whose addresses change with every connection. Two networks with the same
	// private addresses share a Place: it is good for a guess, not for a decision.
	Place string
}

// Event is a change of the default network; Network is zero when there is none left.
type Event struct {
	Previous Network
	Network  Network
}

// ErrGone is the reason a socket cannot be bound to a network that is no longer there. regime.IsNetworkGone knows it
// by both the errors it wraps: scan.ErrNoEgress and the OS's "network is down".
var ErrGone error = goneError{}

type goneError struct{}

func (goneError) Error() string { return "the network is gone" }

func (goneError) Unwrap() []error { return []error{scan.ErrNoEgress, errNetDown} }

// source is the OS behind a Watcher: snapshots on demand and a signal when one may have changed.
type source interface {
	snapshot() (Snapshot, error)
	// watch calls changed, without blocking, after every route or interface change; the stop func ends that.
	watch(changed func()) (stop func(), err error)
	dnsServers(index int, name string) []netip.Addr
}

// Watcher follows the physical networks of one source. The package functions use the process's Watcher over the OS.
type Watcher struct {
	source source
	now    func() time.Time
	logf   func(format string, args ...any)

	access      sync.Mutex
	tracker     tracker
	subscribers map[int]func(Event)
	lastID      int
	// The addresses of TUN and VPN interfaces at the last snapshot: a DNS server in them is not the physical network's.
	virtual []netip.Prefix
	// tunnelsUp is the TUN and VPN interfaces up with an address at the last snapshot (TunnelsUp).
	tunnelsUp int

	wake    chan struct{}
	done    chan struct{}
	stopped chan struct{}
	stop    func()
}

// pollInterval is how often a Watcher looks when its source cannot report changes.
const pollInterval = 5 * time.Second

func newWatcher(src source, now func() time.Time, logf func(format string, args ...any)) *Watcher {
	return &Watcher{
		source:      src,
		now:         now,
		logf:        logf,
		subscribers: map[int]func(Event){},
		wake:        make(chan struct{}, 1),
		done:        make(chan struct{}),
		stopped:     make(chan struct{}),
	}
}

// start takes the first snapshot before it returns, so Current is right from the start. It watches first: a change
// during the first snapshot waits in wake for the loop.
func (w *Watcher) start() {
	stop, err := w.source.watch(w.poke)
	if err != nil {
		w.logf("crown netwatch: no change notifications (%v), looking every %v", err, pollInterval)
		ticker := time.NewTicker(pollInterval)
		stopTicker := make(chan struct{})
		go func() {
			for {
				select {
				case <-ticker.C:
					w.poke()
				case <-stopTicker:
					return
				}
			}
		}()
		stop = func() {
			ticker.Stop()
			close(stopTicker)
		}
	}
	w.stop = stop
	w.refresh()
	go w.loop()
}

// close returns once the watcher's goroutine has ended: no snapshot, log line or event comes after it.
func (w *Watcher) close() {
	if w.stop != nil {
		w.stop()
	}
	close(w.done)
	<-w.stopped
}

// poke asks for a new snapshot; changes that come while one is taken are folded into one more.
func (w *Watcher) poke() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *Watcher) loop() {
	defer close(w.stopped)
	for {
		select {
		case <-w.done:
			return
		case <-w.wake:
			select {
			case <-w.done:
				return
			default:
				w.refresh()
			}
		}
	}
}

// refresh runs on one goroutine at a time (start, then loop), so subscribers get events in order.
func (w *Watcher) refresh() {
	snapshot, err := w.source.snapshot()
	if err != nil {
		w.logf("crown netwatch: no snapshot of the interfaces: %v", err)
		return
	}
	w.access.Lock()
	before := handlesByIndex(w.tracker.networks)
	previous := w.tracker.current
	changed := w.tracker.apply(snapshot, w.now())
	current := w.tracker.current
	after := w.tracker.networks
	w.virtual = w.virtual[:0]
	w.tunnelsUp = 0
	for _, ifc := range snapshot.Interfaces {
		if ifc.Virtual {
			w.virtual = append(w.virtual, ifc.Addresses...)
			if tunnelUp(ifc) {
				w.tunnelsUp++
			}
		}
	}
	for index, handle := range before {
		if known := after[index]; known == nil || known.Handle != handle {
			w.logf("crown netwatch: network %d (interface %d) is gone", handle, index)
		}
	}
	for index, known := range after {
		if before[index] != known.Handle {
			w.logf("crown netwatch: network %d on %s (interface %d), cellular %v", known.Handle, known.Name, index, known.cellular)
		}
	}
	var subscribers []func(Event)
	if changed {
		w.logf("crown netwatch: default network %s -> %s", describe(previous), describe(current))
		for _, subscriber := range w.subscribers {
			subscribers = append(subscribers, subscriber)
		}
	}
	w.access.Unlock()
	for _, subscriber := range subscribers {
		subscriber(Event{Previous: previous, Network: current})
	}
}

func handlesByIndex(networks map[int]*network) map[int]Handle {
	handles := make(map[int]Handle, len(networks))
	for index, known := range networks {
		handles[index] = known.Handle
	}
	return handles
}

func describe(n Network) string {
	if n.Handle == 0 {
		return "none"
	}
	return fmt.Sprintf("%d (%s)", n.Handle, n.Name)
}

// Current is the physical default network; zero when there is none.
func (w *Watcher) Current() Network {
	w.access.Lock()
	defer w.access.Unlock()
	return w.tracker.current
}

// Subscribe calls f on every change of the default network, "no network" included, until the returned func is
// called. Calls come one at a time from the watcher's goroutine: f must not block it.
func (w *Watcher) Subscribe(f func(Event)) (unsubscribe func()) {
	w.access.Lock()
	defer w.access.Unlock()
	w.lastID++
	id := w.lastID
	w.subscribers[id] = f
	return func() {
		w.access.Lock()
		defer w.access.Unlock()
		delete(w.subscribers, id)
	}
}

// Alive reports whether network h is still there.
func (w *Watcher) Alive(h Handle) bool {
	w.access.Lock()
	defer w.access.Unlock()
	return w.tracker.byHandle(h) != nil
}

// Cellular reports whether network h is on a WWAN interface; false when it is gone.
func (w *Watcher) Cellular(h Handle) bool {
	w.access.Lock()
	defer w.access.Unlock()
	known := w.tracker.byHandle(h)
	return known != nil && known.cellular
}

func (w *Watcher) lookup(h Handle) (name string, index int, ok bool) {
	w.access.Lock()
	defer w.access.Unlock()
	known := w.tracker.byHandle(h)
	if known == nil {
		return "", 0, false
	}
	return known.Name, known.Index, true
}

// Control binds a socket to the interface of network h. When the network is gone, the dial fails with ErrGone.
// Binding to the interface is all it does: on Linux under auto_redirect the caller adds the TUN's output mark
// (control.RoutingMark), as internal/rpc's scanEgress does, or nftables still redirects the socket into the TUN.
func (w *Watcher) Control(h Handle) control.Func {
	return func(network, address string, conn syscall.RawConn) error {
		name, index, ok := w.lookup(h)
		if !ok {
			return fmt.Errorf("bind to network %d: %w", h, ErrGone)
		}
		err := control.BindToInterface(nil, name, index)(network, address, conn)
		if err != nil {
			return fmt.Errorf("bind to network %d (%s): %w", h, name, err)
		}
		return nil
	}
}

// DNSServers are the DNS servers of network h's own interface, as far as the OS tells them; nil when it does not or
// the network is gone.
func (w *Watcher) DNSServers(h Handle) []netip.Addr {
	name, index, ok := w.lookup(h)
	if !ok {
		return nil
	}
	w.access.Lock()
	virtual := slices.Clone(w.virtual)
	w.access.Unlock()
	var servers []netip.Addr
	for _, server := range w.source.dnsServers(index, name) {
		server = server.Unmap()
		// Linux falls back to resolv.conf, where a VPN may have put its own resolver.
		inTunnel := slices.ContainsFunc(virtual, func(prefix netip.Prefix) bool { return prefix.Contains(server) })
		if usableDNS(server) && !inTunnel && !slices.Contains(servers, server) {
			servers = append(servers, server)
		}
	}
	return servers
}

// Describe names network h for the log: its handle, interface name and index and default gateways, as
// "network 2 (Ethernet, index 19, gw 192.168.1.1)"; an on-link default route is "gw on-link". A network that is gone is
// "network 2 (gone)", no network "no network".
func (w *Watcher) Describe(h Handle) string {
	if h == 0 {
		return "no network"
	}
	w.access.Lock()
	defer w.access.Unlock()
	known := w.tracker.byHandle(h)
	if known == nil {
		return fmt.Sprintf("network %d (gone)", h)
	}
	var gateways []string
	for _, f := range []*family{known.id.v4, known.id.v6} {
		if f == nil {
			continue
		}
		for _, gateway := range f.gateways {
			if gateway.IsUnspecified() {
				gateways = append(gateways, "on-link")
			} else {
				gateways = append(gateways, gateway.String())
			}
		}
	}
	label := fmt.Sprintf("network %d (%s, index %d", h, known.Name, known.Index)
	if len(gateways) > 0 {
		label += ", gw " + strings.Join(gateways, " ")
	}
	return label + ")"
}

// TunnelsUp is how many TUN and VPN interfaces are up with an address that is not loopback or link-local at the last
// snapshot: Crown's own TUN and those of other VPNs (the telemetry sender binds no socket around another VPN, #100).
func (w *Watcher) TunnelsUp() int {
	w.access.Lock()
	defer w.access.Unlock()
	return w.tunnelsUp
}

// tunnelUp: a virtual interface (never loopback) that is up and carries an address of its own.
func tunnelUp(ifc Interface) bool {
	if !ifc.Up {
		return false
	}
	for _, prefix := range ifc.Addresses {
		addr := prefix.Addr().Unmap()
		if addr.IsValid() && !addr.IsLoopback() && !addr.IsLinkLocalUnicast() && !addr.IsUnspecified() && !addr.IsMulticast() {
			return true
		}
	}
	return false
}

// usableDNS is internal/rpc's usableResolver: a server a socket bound to the interface can ask.
func usableDNS(addr netip.Addr) bool {
	if !addr.IsValid() || addr.IsUnspecified() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsMulticast() || addr.Zone() != "" {
		return false
	}
	// Windows lists fec0::/10 site-local resolvers when no IPv6 one is configured.
	return !addr.Is6() || addr.As16()[0] != 0xfe || addr.As16()[1]&0xc0 != 0xc0
}

var (
	startOnce sync.Once
	std       *Watcher
)

// Start starts the process's watcher over the OS; the functions below start it on first use. It takes the first
// snapshot before it returns.
func Start() {
	startOnce.Do(func() {
		std = newWatcher(newSystemSource(), time.Now, log.Printf)
		std.start()
	})
}

func watcher() *Watcher {
	Start()
	return std
}

// Current is the physical default network; zero when there is none.
func Current() Network { return watcher().Current() }

// Subscribe calls f on every change of the default network; see Watcher.Subscribe.
func Subscribe(f func(Event)) (unsubscribe func()) { return watcher().Subscribe(f) }

// Control binds a socket to the interface of network h; see Watcher.Control.
func Control(h Handle) control.Func { return watcher().Control(h) }

// Alive reports whether network h is still there.
func Alive(h Handle) bool { return watcher().Alive(h) }

// DNSServers are the DNS servers of network h's own interface; see Watcher.DNSServers.
func DNSServers(h Handle) []netip.Addr { return watcher().DNSServers(h) }

// TunnelsUp is the TUN and VPN interfaces up; see Watcher.TunnelsUp.
func TunnelsUp() int { return watcher().TunnelsUp() }

// Cellular reports whether network h is on a WWAN interface. It is for the journal and the state only: the «Авто»
// rules on the desktop do not depend on it.
func Cellular(h Handle) bool { return watcher().Cellular(h) }

// Describe names network h for the log; see Watcher.Describe.
func Describe(h Handle) string { return watcher().Describe(h) }
