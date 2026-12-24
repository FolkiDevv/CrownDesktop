package netwatch

import (
	"net/netip"
	"testing"
	"time"
)

var (
	ethernet = Interface{
		Index: 4, Name: "Ethernet", Up: true,
		Addresses: prefixes("192.168.1.20/24", "fe80::1c2b:3c4d:5e6f:7a8b/64"),
		Gateways:  addrs("192.168.1.1"),
	}
	wifi = Interface{
		Index: 7, Name: "Wi-Fi", Up: true,
		Addresses: prefixes("10.0.0.15/24"),
		Gateways:  addrs("10.0.0.1"),
	}
	crownTun = Interface{
		Index: 30, Name: "throne-tun", Up: true, Virtual: true,
		Addresses: prefixes("172.19.0.1/30"),
		Gateways:  addrs("0.0.0.0"),
	}
	otherVPN = Interface{
		Index: 31, Name: "wg0", Up: true, Virtual: true,
		Addresses: prefixes("10.8.0.2/24"),
		Gateways:  addrs("10.8.0.1"),
	}
)

func prefixes(texts ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, text := range texts {
		out = append(out, netip.MustParsePrefix(text))
	}
	return out
}

func addrs(texts ...string) []netip.Addr {
	var out []netip.Addr
	for _, text := range texts {
		out = append(out, netip.MustParseAddr(text))
	}
	return out
}

// with returns ifc changed by f, leaving ifc itself as it was.
func with(ifc Interface, f func(*Interface)) Interface {
	ifc.Addresses = append([]netip.Prefix(nil), ifc.Addresses...)
	ifc.Gateways = append([]netip.Addr(nil), ifc.Gateways...)
	f(&ifc)
	return ifc
}

func snap(defaultIndex int, interfaces ...Interface) Snapshot {
	return Snapshot{Interfaces: interfaces, Default: defaultIndex}
}

// step is one snapshot and what the tracker must make of it. Handles are named by letters: the same letter is the
// same Handle, a new letter is a Handle never issued before, "" is no network.
type step struct {
	snapshot Snapshot
	current  string
	// networks: interface index → its Handle's letter; interfaces left out have no network.
	networks map[int]string
	changed  bool
}

func TestTracker(t *testing.T) {
	tests := []struct {
		name  string
		steps []step
	}{
		{
			name: "no network is the empty state",
			steps: []step{
				{snapshot: snap(0), current: "", networks: map[int]string{}},
				{snapshot: snap(4), current: "", networks: map[int]string{}},
			},
		},
		{
			name: "Wi-Fi reconnecting gets a new handle",
			steps: []step{
				{snapshot: snap(7, wifi), current: "a", networks: map[int]string{7: "a"}, changed: true},
				{snapshot: snap(0, with(wifi, func(it *Interface) { it.Up = false })), current: "", networks: map[int]string{}, changed: true},
				{snapshot: snap(7, wifi), current: "b", networks: map[int]string{7: "b"}, changed: true},
			},
		},
		{
			name: "Wi-Fi reconnecting behind the default network gets a new handle too",
			steps: []step{
				{snapshot: snap(4, ethernet, wifi), current: "a", networks: map[int]string{4: "a", 7: "b"}, changed: true},
				{snapshot: snap(4, ethernet), current: "a", networks: map[int]string{4: "a"}},
				{snapshot: snap(4, ethernet, wifi), current: "a", networks: map[int]string{4: "a", 7: "c"}},
				{snapshot: snap(7, ethernet, wifi), current: "c", networks: map[int]string{4: "a", 7: "c"}, changed: true},
			},
		},
		{
			name: "the default switching between two interfaces that stay up keeps both handles",
			steps: []step{
				{snapshot: snap(4, ethernet, wifi), current: "a", networks: map[int]string{4: "a", 7: "b"}, changed: true},
				{snapshot: snap(7, ethernet, wifi), current: "b", networks: map[int]string{4: "a", 7: "b"}, changed: true},
				{snapshot: snap(4, ethernet, wifi), current: "a", networks: map[int]string{4: "a", 7: "b"}, changed: true},
			},
		},
		{
			name: "a gateway change gives a new handle",
			steps: []step{
				{snapshot: snap(4, ethernet), current: "a", networks: map[int]string{4: "a"}, changed: true},
				{snapshot: snap(4, with(ethernet, func(it *Interface) { it.Gateways = addrs("192.168.1.254") })), current: "b", networks: map[int]string{4: "b"}, changed: true},
			},
		},
		{
			name: "a gateway gone gives a new handle when it comes back",
			steps: []step{
				{snapshot: snap(4, ethernet), current: "a", networks: map[int]string{4: "a"}, changed: true},
				{snapshot: snap(0, with(ethernet, func(it *Interface) { it.Gateways = nil })), current: "", networks: map[int]string{}, changed: true},
				{snapshot: snap(4, ethernet), current: "b", networks: map[int]string{4: "b"}, changed: true},
			},
		},
		{
			name: "a prefix change gives a new handle, a new address in the same prefix does not",
			steps: []step{
				{snapshot: snap(4, ethernet), current: "a", networks: map[int]string{4: "a"}, changed: true},
				{snapshot: snap(4, with(ethernet, func(it *Interface) { it.Addresses[0] = netip.MustParsePrefix("192.168.1.77/24") })), current: "a", networks: map[int]string{4: "a"}},
				{snapshot: snap(4, with(ethernet, func(it *Interface) { it.Addresses[0] = netip.MustParsePrefix("192.168.2.77/24") })), current: "b", networks: map[int]string{4: "b"}, changed: true},
			},
		},
		{
			name: "addresses gone give a new handle when they come back",
			steps: []step{
				{snapshot: snap(4, ethernet), current: "a", networks: map[int]string{4: "a"}, changed: true},
				// Only the link-local address left, as Windows keeps while DHCP has no lease.
				{snapshot: snap(4, with(ethernet, func(it *Interface) { it.Addresses = it.Addresses[1:] })), current: "", networks: map[int]string{}, changed: true},
				{snapshot: snap(4, ethernet), current: "b", networks: map[int]string{4: "b"}, changed: true},
			},
		},
		{
			name: "IPv6 coming up after IPv4 keeps the handle; IPv6 going away ends it",
			steps: []step{
				{snapshot: snap(7, wifi), current: "a", networks: map[int]string{7: "a"}, changed: true},
				{snapshot: snap(7, with(wifi, func(it *Interface) {
					it.Addresses = append(it.Addresses, netip.MustParsePrefix("2001:db8:1:2::15/64"))
					it.Gateways = append(it.Gateways, netip.MustParseAddr("fe80::1"))
				})), current: "a", networks: map[int]string{7: "a"}},
				{snapshot: snap(7, with(wifi, func(it *Interface) {
					// A new temporary address in the same /64.
					it.Addresses = append(it.Addresses, netip.MustParsePrefix("2001:db8:1:2:aaaa::99/128"))
					it.Gateways = append(it.Gateways, netip.MustParseAddr("fe80::1"))
				})), current: "a", networks: map[int]string{7: "a"}},
				{snapshot: snap(7, wifi), current: "b", networks: map[int]string{7: "b"}, changed: true},
			},
		},
		{
			name: "TUN and VPN adapters are ignored",
			steps: []step{
				{snapshot: snap(4, ethernet, crownTun, otherVPN), current: "a", networks: map[int]string{4: "a"}, changed: true},
				// A default that is a VPN adapter is no network: probes must not go into the tunnel.
				{snapshot: snap(31, ethernet, crownTun, otherVPN), current: "", networks: map[int]string{4: "a"}, changed: true},
				{snapshot: snap(4, ethernet, crownTun), current: "a", networks: map[int]string{4: "a"}, changed: true},
				{snapshot: snap(30, crownTun), current: "", networks: map[int]string{}, changed: true},
			},
		},
		{
			name: "an interface down is no network even with its routes left",
			steps: []step{
				{snapshot: snap(4, with(ethernet, func(it *Interface) { it.Up = false })), current: "", networks: map[int]string{}},
			},
		},
		{
			name: "a default route of a family without an address is no network, and a gateway change there is noticed",
			steps: []step{
				// IPv4 without a default route, and an IPv6 router that gave no global address.
				{snapshot: snap(4, with(ethernet, func(it *Interface) { it.Gateways = addrs("fe80::1") })), current: "", networks: map[int]string{}},
				{snapshot: snap(4, with(ethernet, func(it *Interface) {
					it.Addresses = append(it.Addresses, netip.MustParsePrefix("2001:db8::20/64"))
					it.Gateways = addrs("fe80::1")
				})), current: "a", networks: map[int]string{4: "a"}, changed: true},
				{snapshot: snap(4, with(ethernet, func(it *Interface) {
					it.Addresses = append(it.Addresses, netip.MustParsePrefix("2001:db8::20/64"))
					it.Gateways = addrs("fe80::2")
				})), current: "b", networks: map[int]string{4: "b"}, changed: true},
			},
		},
		{
			name: "an on-link default route is a network",
			steps: []step{
				{snapshot: snap(9, Interface{
					Index: 9, Name: "Cellular", Up: true, Cellular: true,
					Addresses: prefixes("100.64.12.7/32"),
					Gateways:  addrs("0.0.0.0"),
				}), current: "a", networks: map[int]string{9: "a"}, changed: true},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var tracker tracker
			letters := map[string]Handle{}
			issued := map[Handle]bool{}
			at := time.Unix(1_700_000_000, 0)
			check := func(i int, what, letter string, got Handle) {
				t.Helper()
				if letter == "" {
					if got != 0 {
						t.Fatalf("step %d: %s: got network %d, want none", i, what, got)
					}
					return
				}
				if got == 0 {
					t.Fatalf("step %d: %s: got no network, want %s", i, what, letter)
				}
				if want, known := letters[letter]; known {
					if got != want {
						t.Fatalf("step %d: %s: got network %d, want %s (%d)", i, what, got, letter, want)
					}
					return
				}
				if issued[got] {
					t.Fatalf("step %d: %s: got network %d again, want a new one (%s)", i, what, got, letter)
				}
				letters[letter] = got
				issued[got] = true
			}
			for i, step := range test.steps {
				at = at.Add(time.Second)
				changed := tracker.apply(step.snapshot, at)
				for index, letter := range step.networks {
					var got Handle
					if known := tracker.networks[index]; known != nil {
						got = known.Handle
					}
					check(i, "interface "+tracker.nameOf(index, step.snapshot), letter, got)
				}
				if len(tracker.networks) != len(step.networks) {
					t.Fatalf("step %d: %d networks, want %d", i, len(tracker.networks), len(step.networks))
				}
				check(i, "current", step.current, tracker.current.Handle)
				if changed != step.changed {
					t.Fatalf("step %d: changed %v, want %v", i, changed, step.changed)
				}
				if step.current != "" && tracker.current.Index != step.snapshot.Default {
					t.Fatalf("step %d: current on interface %d, want %d", i, tracker.current.Index, step.snapshot.Default)
				}
			}
		})
	}
}

func (t *tracker) nameOf(index int, s Snapshot) string {
	for _, ifc := range s.Interfaces {
		if ifc.Index == index {
			return ifc.Name
		}
	}
	return "?"
}

func TestTrackerSinceIsWhenTheNetworkWasFirstSeen(t *testing.T) {
	var tracker tracker
	first := time.Unix(1_700_000_000, 0)
	tracker.apply(snap(4, ethernet, wifi), first)
	tracker.apply(snap(7, ethernet, wifi), first.Add(time.Minute))
	tracker.apply(snap(4, ethernet, wifi), first.Add(2*time.Minute))
	if got := tracker.current; !got.Since.Equal(first) || got.Name != "Ethernet" || got.Index != 4 {
		t.Fatalf("current %+v, want Ethernet since %v", got, first)
	}
	tracker.apply(snap(0), first.Add(3*time.Minute))
	tracker.apply(snap(4, ethernet), first.Add(4*time.Minute))
	if got := tracker.current.Since; !got.Equal(first.Add(4 * time.Minute)) {
		t.Fatalf("since %v after reconnecting, want %v", got, first.Add(4*time.Minute))
	}
}

func TestTrackerCellular(t *testing.T) {
	var tracker tracker
	modem := Interface{Index: 9, Name: "Cellular", Up: true, Cellular: true, Addresses: prefixes("100.64.12.7/32"), Gateways: addrs("0.0.0.0")}
	tracker.apply(snap(9, modem, wifi), time.Now())
	if known := tracker.byHandle(tracker.current.Handle); known == nil || !known.cellular {
		t.Fatalf("the modem's network is not cellular: %+v", known)
	}
	if known := tracker.networks[wifi.Index]; known == nil || known.cellular {
		t.Fatalf("Wi-Fi's network is cellular: %+v", known)
	}
}

// Place is the same in every process and after every reconnect, unlike a Handle.
func TestPlace(t *testing.T) {
	placeIn := func(ifc Interface) string {
		var tr tracker
		tr.apply(snap(ifc.Index, ifc), time.Now())
		return tr.current.Place
	}
	home := placeIn(ethernet)
	if home == "" || home == placeIn(wifi) {
		t.Fatalf("places %q and %q", home, placeIn(wifi))
	}
	for name, same := range map[string]Interface{
		"another address of the host": with(ethernet, func(i *Interface) { i.Addresses[0] = netip.MustParsePrefix("192.168.1.77/24") }),
		"another adapter":             with(ethernet, func(i *Interface) { i.Name, i.Index = "Ethernet 2", 9 }),
		"IPv6 came up": with(ethernet, func(i *Interface) {
			i.Addresses = append(i.Addresses, netip.MustParsePrefix("2001:db8::5/64"))
			i.Gateways = append(i.Gateways, netip.MustParseAddr("fe80::1"))
		}),
	} {
		if got := placeIn(same); got != home {
			t.Errorf("%s: another place", name)
		}
	}
	mobile := func(address, gateway string) Interface {
		return Interface{Index: 12, Name: "wwan0", Up: true, Cellular: true, Addresses: prefixes(address), Gateways: addrs(gateway)}
	}
	if placeIn(mobile("100.64.3.4/32", "0.0.0.0")) != placeIn(mobile("100.71.8.9/30", "100.71.8.10")) {
		t.Error("a mobile network is another place with every connection")
	}
}
