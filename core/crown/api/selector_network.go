package api

import (
	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/selector/crownauto"
)

// netwatchSource gives Crown's own auto-select (crownauto, ADR 0013) the physical network of netwatch: its loss, its
// return and a change. Setup installs it, so only the desktop core has it.
type netwatchSource struct{}

func (netwatchSource) Available() bool { return netwatch.Current().Handle != 0 }

// Place names the network for what «Авто» remembers (crownauto.PlacedSource).
func (netwatchSource) Place() (string, uint64) {
	network := netwatch.Current()
	return network.Place, uint64(network.Handle)
}

func (netwatchSource) Subscribe(f func(crownauto.NetworkEvent)) (unsubscribe func()) {
	var tracker crownauto.NetworkTracker
	return netwatch.Subscribe(func(e netwatch.Event) {
		if event, ok := tracker.Next(uint64(e.Previous.Handle), uint64(e.Network.Handle)); ok {
			f(event)
		}
	})
}
