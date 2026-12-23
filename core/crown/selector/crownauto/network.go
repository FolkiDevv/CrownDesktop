package crownauto

import (
	"sync"

	"ThroneCore/crown/selector"
)

// NetworkEvent is a change of the physical network, as the Crown core tells it.
type NetworkEvent uint8

const (
	// NetworkLost: no network is left.
	NetworkLost NetworkEvent = iota
	// NetworkBack: the same network as before the loss is there again.
	NetworkBack
	// NetworkChanged: another network is there now.
	NetworkChanged
	// NetworkWoke: the device woke from sleep (selector.Woke). A source with no network sends NetworkLost right after it.
	NetworkWoke
)

// NetworkSource is the Crown core's word on the physical network: netwatch on the desktop, Android's default network
// on Android (core/mobile). Subscribe calls f on every change until unsubscribe; f must not block.
type NetworkSource interface {
	// Available reports whether there is a network now.
	Available() bool
	Subscribe(f func(NetworkEvent)) (unsubscribe func())
}

// PlacedSource is a NetworkSource that can tell a network again after a restart. The selectors that learn remember by
// its Place; without it they remember nothing.
type PlacedSource interface {
	// Place is a name of the network the device is in now, "" for none, and the source's handle of the network
	// (NetworkTracker): while the handle stays, a name may still change, as the addresses of a new network come up one
	// by one.
	Place() (name string, network uint64)
}

func placeOf(source NetworkSource) (name string, network uint64) {
	if placed, ok := source.(PlacedSource); ok {
		return placed.Place()
	}
	return "", 0
}

var (
	networkAccess sync.Mutex
	networkSource NetworkSource
)

// SetNetworkSource sets the network input of the crown-auto-selectors that start from now on. Without one (Crown for
// Android before its first word on the network), a change of the interfaces sing-box reports (InterfaceUpdated) counts as a change of
// network, and the network is never taken as lost.
func SetNetworkSource(source NetworkSource) {
	networkAccess.Lock()
	networkSource = source
	networkAccess.Unlock()
}

func currentNetworkSource() NetworkSource {
	networkAccess.Lock()
	defer networkAccess.Unlock()
	return networkSource
}

// event is the model's event for e.
func (e NetworkEvent) event() selector.Event {
	switch e {
	case NetworkLost:
		return selector.NetworkLost{}
	case NetworkBack:
		return selector.NetworkBack{}
	case NetworkWoke:
		return selector.Woke{}
	default:
		return selector.NetworkChanged{}
	}
}

// NetworkTracker turns the moves of the default network into events and tells a return of the network from a
// change: lost is the network before the last loss, 0 when the last event was no loss. A runner that starts without a
// network has no lost one: the first network is a change, so every server is checked again, which is what a new
// network needs anyway. The zero value is ready.
type NetworkTracker struct{ lost uint64 }

// Next is the event of a move of the default network from previous to current, each a handle of the source, 0 for no
// network; ok is false when the network stays.
func (t *NetworkTracker) Next(previous, current uint64) (event NetworkEvent, ok bool) {
	switch {
	case current == previous:
		return 0, false
	case current == 0:
		t.lost = previous
		return NetworkLost, true
	case previous == 0 && t.lost != 0 && current == t.lost:
		t.lost = 0
		return NetworkBack, true
	default:
		t.lost = 0
		return NetworkChanged, true
	}
}
