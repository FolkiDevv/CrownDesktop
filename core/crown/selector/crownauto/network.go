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
)

// NetworkSource is the Crown core's word on the physical network: netwatch on the desktop. Subscribe calls f on every
// change until unsubscribe; f must not block.
type NetworkSource interface {
	// Available reports whether there is a network now.
	Available() bool
	Subscribe(f func(NetworkEvent)) (unsubscribe func())
}

var (
	networkAccess sync.Mutex
	networkSource NetworkSource
)

// SetNetworkSource sets the network input of the crown-auto-selectors that start from now on. Without one (Crown for
// Android until it has its own), a change of the interfaces sing-box reports (InterfaceUpdated) counts as a change of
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
	default:
		return selector.NetworkChanged{}
	}
}
