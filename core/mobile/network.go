package mobile

import (
	stdlog "log"
	"slices"
	"sync"

	"ThroneCore/crown/selector/crownauto"
)

// SetDefaultNetwork tells Crown's own auto-select (crownauto, ADR 0013) Android's physical default network: handle is
// android.net.Network.getNetworkHandle() of the network the app's traffic leaves by (never the VPN), 0 when there is
// none. The first call installs the source (crownauto.SetNetworkSource) for the crown-auto-selectors that start from
// then on; before it they fall back to InterfaceUpdated. It returns at once: events reach the subscribers in order on a
// goroutine of the source, never on the caller's thread. Not tied to an instance, so it holds across restarts.
//
// place is what the network is told by after a restart, for what «Авто» remembers (crownauto.PlacedSource, ADR 0014):
// the same text whenever the device is back in it, "" when nothing tells it. The memory keeps only a hash of it. The
// same handle with another place is no event: a network often gets the address it is told by a moment after it came.
func SetDefaultNetwork(handle int64, place string) {
	defaultNetwork.set(handle, place)
}

// DeviceWoke tells the crown-auto-selectors that the device woke from sleep: crownauto.NetworkWoke, then NetworkLost
// when the last SetDefaultNetwork was 0. Nothing before the first SetDefaultNetwork.
func DeviceWoke() {
	defaultNetwork.woke()
}

var defaultNetwork = newAndroidNetwork(crownauto.SetNetworkSource)

// androidNetwork is the crownauto.NetworkSource of Android: the default network the app tells, as a queue of events
// that one goroutine hands to every subscriber in order, so the caller never waits on a selector.
type androidNetwork struct {
	install func(crownauto.NetworkSource)

	access      sync.Mutex
	installed   bool
	handle      int64
	place       string
	tracker     crownauto.NetworkTracker
	subscribers []*networkSubscriber
	queue       []crownauto.NetworkEvent
	delivering  bool // a goroutine empties the queue
}

func newAndroidNetwork(install func(crownauto.NetworkSource)) *androidNetwork {
	return &androidNetwork{install: install}
}

func (n *androidNetwork) set(handle int64, place string) {
	n.access.Lock()
	defer n.access.Unlock()
	if !n.installed {
		n.installed = true
		n.install(n)
	}
	previous := n.handle
	n.handle, n.place = handle, place
	if handle == 0 {
		n.place = ""
	}
	if event, ok := n.tracker.Next(uint64(previous), uint64(handle)); ok {
		n.enqueueLocked(event)
	}
}

func (n *androidNetwork) woke() {
	n.access.Lock()
	defer n.access.Unlock()
	if !n.installed {
		return
	}
	n.enqueueLocked(crownauto.NetworkWoke)
	if n.handle == 0 {
		n.enqueueLocked(crownauto.NetworkLost)
	}
}

func (n *androidNetwork) Available() bool {
	n.access.Lock()
	defer n.access.Unlock()
	return n.handle != 0
}

// Place names the network for what «Авто» remembers (crownauto.PlacedSource).
func (n *androidNetwork) Place() (string, uint64) {
	n.access.Lock()
	defer n.access.Unlock()
	return n.place, uint64(n.handle)
}

// Subscribe calls f with every event dequeued from now on until unsubscribe, which waits for a call of f in progress:
// after it returns f is not called again. f must not unsubscribe itself.
func (n *androidNetwork) Subscribe(f func(crownauto.NetworkEvent)) (unsubscribe func()) {
	s := &networkSubscriber{f: f}
	n.access.Lock()
	n.subscribers = append(n.subscribers, s)
	n.access.Unlock()
	return func() {
		n.access.Lock()
		n.subscribers = slices.DeleteFunc(n.subscribers, func(other *networkSubscriber) bool { return other == s })
		n.access.Unlock()
		s.access.Lock()
		s.f = nil
		s.access.Unlock()
	}
}

func (n *androidNetwork) enqueueLocked(event crownauto.NetworkEvent) {
	n.queue = append(n.queue, event)
	if !n.delivering {
		n.delivering = true
		go n.deliver()
	}
}

// deliver hands out the queue, each event to the subscribers present when it is dequeued, and ends when it is empty.
func (n *androidNetwork) deliver() {
	for {
		n.access.Lock()
		if len(n.queue) == 0 {
			n.queue = nil // let a burst's array go
			n.delivering = false
			n.access.Unlock()
			return
		}
		event := n.queue[0]
		n.queue = n.queue[1:]
		subscribers := slices.Clone(n.subscribers)
		n.access.Unlock()
		stdlog.Println("crown auto-select: " + networkEventText(event))
		for _, s := range subscribers {
			s.call(event)
		}
	}
}

type networkSubscriber struct {
	access sync.Mutex
	f      func(crownauto.NetworkEvent) // nil after unsubscribe
}

func (s *networkSubscriber) call(event crownauto.NetworkEvent) {
	s.access.Lock()
	defer s.access.Unlock()
	if s.f != nil {
		s.f(event)
	}
}

// networkEventText is the event in the core log, which the Android live check reads.
func networkEventText(event crownauto.NetworkEvent) string {
	switch event {
	case crownauto.NetworkLost:
		return "network lost"
	case crownauto.NetworkBack:
		return "network back"
	case crownauto.NetworkChanged:
		return "network changed"
	case crownauto.NetworkWoke:
		return "device woke"
	default:
		return "network event"
	}
}
