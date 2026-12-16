package crownauto

import (
	"testing"

	"ThroneCore/crown/selector"
)

func TestNetworkTrackerTellsBackFromChanged(t *testing.T) {
	const none, wifi, lte = 0, 1, 2
	var tracker NetworkTracker
	steps := []struct {
		previous, current uint64
		want              NetworkEvent
		ok                bool
	}{
		{none, none, 0, false},
		{none, wifi, NetworkChanged, true},
		{wifi, none, NetworkLost, true},
		{none, wifi, NetworkBack, true},
		{wifi, wifi, 0, false},
		{wifi, none, NetworkLost, true},
		{none, wifi, NetworkBack, true},
		{wifi, lte, NetworkChanged, true},
		{lte, none, NetworkLost, true},
		{none, wifi, NetworkChanged, true}, // another network than the lost one
		{wifi, none, NetworkLost, true},
		{none, wifi, NetworkBack, true},
		{wifi, none, NetworkLost, true},
		{none, lte, NetworkChanged, true},
		{lte, none, NetworkLost, true},
		{none, wifi, NetworkChanged, true}, // the change forgot wifi: back only once
	}
	for i, step := range steps {
		got, ok := tracker.Next(step.previous, step.current)
		if got != step.want || ok != step.ok {
			t.Fatalf("step %d (%d → %d): got %d %t, want %d %t", i, step.previous, step.current, got, ok, step.want, step.ok)
		}
	}
}

func TestNetworkEvents(t *testing.T) {
	for e, want := range map[NetworkEvent]selector.Event{
		NetworkLost:     selector.NetworkLost{},
		NetworkBack:     selector.NetworkBack{},
		NetworkChanged:  selector.NetworkChanged{},
		NetworkWoke:     selector.Woke{},
		NetworkWoke + 1: selector.NetworkChanged{}, // an unknown value is a change
	} {
		if got := e.event(); got != want {
			t.Fatalf("%d: got %T, want %T", e, got, want)
		}
	}
}

// A wake from the source starts every server over, as a change of network does.
func TestWokeFromTheSourceChecksAgain(t *testing.T) {
	source := &fakeSource{available: true}
	useSource(t, source)
	b := newTestBox(t, "a", "b")
	auto := b.add("Авто", Options{Outbounds: []string{"a", "b"}})
	b.start()
	ready(t, auto)
	eventually(t, "both checked", func() bool { return b.servers["a"].checked() > 0 && b.servers["b"].checked() > 0 })
	beforeA, beforeB := b.servers["a"].checked(), b.servers["b"].checked()
	source.send(NetworkWoke)
	eventually(t, "every server checked again", func() bool {
		return b.servers["a"].checked() > beforeA && b.servers["b"].checked() > beforeB
	})
}
