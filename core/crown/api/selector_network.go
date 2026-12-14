package api

import (
	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/selector/crownauto"
)

// netwatchSource gives Crown's own auto-select (crownauto, ADR 0013) the physical network of netwatch: its loss, its
// return and a change. Setup installs it, so only the desktop core has it.
type netwatchSource struct{}

func (netwatchSource) Available() bool { return netwatch.Current().Handle != 0 }

func (netwatchSource) Subscribe(f func(crownauto.NetworkEvent)) (unsubscribe func()) {
	var tracker networkTracker
	return netwatch.Subscribe(func(e netwatch.Event) {
		if event, ok := tracker.next(e); ok {
			f(event)
		}
	})
}

// networkTracker tells a return of the network from a change: lost is the network before the last loss, 0 when the
// last event was no loss. A runner that starts without a network has no lost one: the first network is a change, so
// every server is checked again, which is what a new network needs anyway.
type networkTracker struct{ lost netwatch.Handle }

// next is the event of e; ok is false when e changes no network.
func (t *networkTracker) next(e netwatch.Event) (event crownauto.NetworkEvent, ok bool) {
	switch {
	case e.Network.Handle == e.Previous.Handle:
		return 0, false
	case e.Network.Handle == 0:
		t.lost = e.Previous.Handle
		return crownauto.NetworkLost, true
	case e.Previous.Handle == 0 && t.lost != 0 && e.Network.Handle == t.lost:
		t.lost = 0
		return crownauto.NetworkBack, true
	default:
		t.lost = 0
		return crownauto.NetworkChanged, true
	}
}
