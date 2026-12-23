package netwatch

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"slices"
	"time"
)

// Interface is one network interface as the OS layer saw it at one moment.
type Interface struct {
	Index int
	Name  string
	// Up means the interface is up and has a link (net.FlagUp and net.FlagRunning).
	Up        bool
	Addresses []netip.Prefix
	// Gateways are the next hops of the default routes through this interface. An on-link default route (PPP, WWAN)
	// has an unspecified next hop. Without a default route the interface is not a network: nothing can reach the
	// internet through it, as a network without NET_CAPABILITY_INTERNET on Android.
	Gateways []netip.Addr
	// Virtual is a TUN, VPN or loopback interface: Crown's own TUN, another VPN's adapter. It never gets a Handle.
	Virtual  bool
	Cellular bool
}

// Snapshot is every interface at one moment and the default one chosen by the auto_detect_interface rule.
type Snapshot struct {
	Interfaces []Interface
	// Default is the index of the default interface, 0 when there is none.
	Default int
}

// family is what identifies a network within one address family: the default gateways and the prefixes.
type family struct {
	gateways []netip.Addr
	prefixes []netip.Prefix
}

// identity is what a Handle stays bound to: an interface's IPv4 and IPv6 families; nil when the family has no address.
type identity struct {
	v4, v6 *family
}

func identityOf(ifc Interface) (identity, bool) {
	if !ifc.Up || ifc.Virtual || len(ifc.Gateways) == 0 {
		return identity{}, false
	}
	var id identity
	for _, prefix := range ifc.Addresses {
		bits := prefix.Bits()
		if prefix.Addr().Is4In6() {
			bits -= 96
		}
		addr := prefix.Addr().Unmap().WithZone("")
		if !addr.IsValid() || addr.IsUnspecified() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsMulticast() {
			continue
		}
		f := &id.v4
		if addr.Is6() {
			// A host changes its temporary IPv6 addresses within the same /64, as sing-tun's InterfaceChanged assumes.
			bits = min(bits, 64)
			f = &id.v6
		}
		masked, err := addr.Prefix(bits)
		if err != nil {
			continue
		}
		if *f == nil {
			*f = &family{}
		}
		(*f).prefixes = append((*f).prefixes, masked)
	}
	routed := false
	for _, gateway := range ifc.Gateways {
		gateway = gateway.Unmap().WithZone("")
		if !gateway.IsValid() {
			continue
		}
		f := id.v4
		if gateway.Is6() {
			f = id.v6
		}
		// A default route of a family the interface has no address of leads nowhere.
		if f != nil {
			f.gateways = append(f.gateways, gateway)
			routed = true
		}
	}
	if !routed {
		return identity{}, false
	}
	for _, f := range []*family{id.v4, id.v6} {
		if f == nil {
			continue
		}
		slices.SortFunc(f.prefixes, func(a, b netip.Prefix) int {
			return cmp.Or(a.Addr().Compare(b.Addr()), cmp.Compare(a.Bits(), b.Bits()))
		})
		f.prefixes = slices.Compact(f.prefixes)
		slices.SortFunc(f.gateways, netip.Addr.Compare)
		f.gateways = slices.Compact(f.gateways)
	}
	return id, true
}

// continues reports whether next is still the network that was identified by prev. What the network gains keeps it
// (an IPv6 prefix or gateway that comes up after IPv4, as a network on Android keeps its Network when its LinkProperties
// grow); what it loses or changes ends it: a family's addresses gone, a prefix gone, a gateway changed or gone.
func (prev identity) continues(next identity) bool {
	return prev.v4.continues(next.v4) && prev.v6.continues(next.v6)
}

func (prev *family) continues(next *family) bool {
	if prev == nil {
		return true
	}
	if next == nil {
		return false
	}
	for _, prefix := range prev.prefixes {
		if !slices.Contains(next.prefixes, prefix) {
			return false
		}
	}
	return len(prev.gateways) == 0 || slices.Equal(prev.gateways, next.gateways)
}

// place is Network.Place of the network id on ifc. IPv6 counts only without IPv4: its prefix may come later than the
// IPv4 address, and a provider may change it.
func (id identity) place(ifc Interface) string {
	f := id.v4
	if f == nil || len(f.gateways) == 0 {
		f = id.v6
	}
	text := "interface " + ifc.Name
	if !ifc.Cellular && f != nil && slices.ContainsFunc(f.gateways, func(g netip.Addr) bool { return !g.IsUnspecified() }) {
		text = fmt.Sprint("network ", f.gateways, f.prefixes)
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:10])
}

// network is one physical network the tracker has given a Handle.
type network struct {
	Network
	id       identity
	cellular bool
}

// tracker is the pure state machine behind the package: it turns snapshots of interfaces into network handles.
type tracker struct {
	last     Handle
	networks map[int]*network // by interface index
	current  Network
}

// apply moves the tracker to snapshot s, taken at now, and reports whether the default network changed.
//
// A Handle is issued when an interface connects to a network and lives while the interface stays on it (see
// identity.continues), even when another interface becomes the default. An interface that goes down, loses its
// addresses or changes its gateway gets a new Handle when it comes back. Virtual interfaces never get one: a default
// that is one is no network.
func (t *tracker) apply(s Snapshot, now time.Time) (changed bool) {
	if t.networks == nil {
		t.networks = map[int]*network{}
	}
	seen := make(map[int]bool, len(s.Interfaces))
	for _, ifc := range s.Interfaces {
		id, ok := identityOf(ifc)
		if !ok {
			continue
		}
		seen[ifc.Index] = true
		known := t.networks[ifc.Index]
		if known != nil && known.id.continues(id) {
			known.id = id
			known.Name = ifc.Name
			known.Place = id.place(ifc)
			known.cellular = ifc.Cellular
			continue
		}
		t.last++
		t.networks[ifc.Index] = &network{
			Network:  Network{Handle: t.last, Name: ifc.Name, Index: ifc.Index, Since: now, Place: id.place(ifc)},
			id:       id,
			cellular: ifc.Cellular,
		}
	}
	for index := range t.networks {
		if !seen[index] {
			delete(t.networks, index)
		}
	}
	var current Network
	if known := t.networks[s.Default]; s.Default != 0 && known != nil {
		current = known.Network
	}
	changed = current.Handle != t.current.Handle
	t.current = current
	return changed
}

func (t *tracker) byHandle(h Handle) *network {
	if h == 0 {
		return nil
	}
	for _, known := range t.networks {
		if known.Handle == h {
			return known
		}
	}
	return nil
}
