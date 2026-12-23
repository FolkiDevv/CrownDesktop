package mobile

import (
	"slices"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/selector/crownauto"
)

// testNetwork is an androidNetwork whose installs are counted instead of reaching crownauto.
func testNetwork() (n *androidNetwork, installs func() []crownauto.NetworkSource) {
	var access sync.Mutex
	var installed []crownauto.NetworkSource
	n = newAndroidNetwork(func(source crownauto.NetworkSource) {
		access.Lock()
		installed = append(installed, source)
		access.Unlock()
	})
	return n, func() []crownauto.NetworkSource {
		access.Lock()
		defer access.Unlock()
		return slices.Clone(installed)
	}
}

// subscribe collects n's events on a channel.
func subscribe(n *androidNetwork) (events chan crownauto.NetworkEvent, unsubscribe func()) {
	events = make(chan crownauto.NetworkEvent, 1024)
	return events, n.Subscribe(func(e crownauto.NetworkEvent) { events <- e })
}

func expect(t *testing.T, events chan crownauto.NetworkEvent, want ...crownauto.NetworkEvent) {
	t.Helper()
	for i, w := range want {
		select {
		case got := <-events:
			if got != w {
				t.Fatalf("event %d: got %s, want %s", i, networkEventText(got), networkEventText(w))
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("event %d (%s) did not come", i, networkEventText(w))
		}
	}
}

// marker is an event no source sends: drain queues it after everything else.
const marker crownauto.NetworkEvent = 200

// drain waits until n has handed out every event queued so far: they all go before a marker.
func drain(t *testing.T, n *androidNetwork) {
	t.Helper()
	seen := make(chan struct{})
	var once sync.Once
	unsubscribe := n.Subscribe(func(e crownauto.NetworkEvent) {
		if e == marker {
			once.Do(func() { close(seen) })
		}
	})
	defer unsubscribe()
	n.access.Lock()
	n.enqueueLocked(marker)
	n.access.Unlock()
	select {
	case <-seen:
	case <-time.After(5 * time.Second):
		t.Fatal("the queue does not drain")
	}
}

// expectNothing drains n: events, still subscribed, must get only the marker.
func expectNothing(t *testing.T, n *androidNetwork, events chan crownauto.NetworkEvent) {
	t.Helper()
	drain(t, n)
	select {
	case got := <-events:
		if got != marker {
			t.Fatalf("unexpected %s", networkEventText(got))
		}
	default:
		t.Fatal("the marker did not reach the subscriber")
	}
	select {
	case got := <-events:
		t.Fatalf("unexpected %s after the marker", networkEventText(got))
	default:
	}
}

func TestDefaultNetworkEventsInOrder(t *testing.T) {
	n, installs := testNetwork()
	const h1, h2 = 101, 202
	events, unsubscribe := subscribe(n)
	n.set(0, "")
	if got := installs(); len(got) != 1 || got[0] != crownauto.NetworkSource(n) {
		t.Fatalf("installs %v", got)
	}
	if n.Available() {
		t.Fatal("available without a network")
	}
	n.set(h1, "")
	if !n.Available() {
		t.Fatal("not available with a network")
	}
	n.set(0, "")
	if n.Available() {
		t.Fatal("available after the loss")
	}
	n.set(h1, "")
	n.set(h1, "")
	n.set(h2, "")
	expect(t, events, crownauto.NetworkChanged, crownauto.NetworkLost, crownauto.NetworkBack, crownauto.NetworkChanged)
	expectNothing(t, n, events)
	if got := installs(); len(got) != 1 {
		t.Fatalf("installed %d times", len(got))
	}

	unsubscribe()
	n.set(0, "")
	n.set(h2, "")
	drain(t, n)
	other, unsubscribeOther := subscribe(n)
	defer unsubscribeOther()
	n.set(h1, "")
	expect(t, other, crownauto.NetworkChanged)
	select {
	case got := <-events:
		t.Fatalf("the unsubscribed got %s", networkEventText(got))
	default:
	}
}

func TestDefaultNetworkLostThenOtherIsChanged(t *testing.T) {
	n, _ := testNetwork()
	events, unsubscribe := subscribe(n)
	defer unsubscribe()
	n.set(1, "")
	n.set(0, "")
	n.set(2, "")
	n.set(0, "")
	n.set(2, "")
	n.set(1, "")
	expect(t, events, crownauto.NetworkChanged, crownauto.NetworkLost, crownauto.NetworkChanged,
		crownauto.NetworkLost, crownauto.NetworkBack, crownauto.NetworkChanged)
}

// The name of a network may come after the network: it reaches the selectors without a word of another network.
func TestPlaceComesLater(t *testing.T) {
	n, _ := testNetwork()
	events, unsubscribe := subscribe(n)
	defer unsubscribe()
	expectPlace := func(want string, of uint64) {
		t.Helper()
		if place, network := n.Place(); place != want || network != of {
			t.Fatalf("place %q of %d, want %q of %d", place, network, want, of)
		}
	}
	expectPlace("", 0)
	n.set(1, "")
	expectPlace("", 1)
	n.set(1, "home")
	expectPlace("home", 1)
	n.set(2, "work")
	expectPlace("work", 2)
	n.set(0, "work")
	expectPlace("", 0)
	expect(t, events, crownauto.NetworkChanged, crownauto.NetworkChanged, crownauto.NetworkLost)
	expectNothing(t, n, events)
}

func TestDeviceWoke(t *testing.T) {
	n, installs := testNetwork()
	events, unsubscribe := subscribe(n)
	defer unsubscribe()
	n.woke()
	if len(installs()) != 0 {
		t.Fatal("a wake installed the source")
	}
	expectNothing(t, n, events)

	n.set(0, "")
	n.woke()
	expect(t, events, crownauto.NetworkWoke, crownauto.NetworkLost)
	n.set(7, "")
	n.woke()
	expect(t, events, crownauto.NetworkChanged, crownauto.NetworkWoke)
	expectNothing(t, n, events)
}

func TestEveryEventToEverySubscriber(t *testing.T) {
	n, _ := testNetwork()
	a, unsubscribeA := subscribe(n)
	defer unsubscribeA()
	b, unsubscribeB := subscribe(n)
	defer unsubscribeB()
	n.set(1, "")
	n.set(0, "")
	expect(t, a, crownauto.NetworkChanged, crownauto.NetworkLost)
	expect(t, b, crownauto.NetworkChanged, crownauto.NetworkLost)
}

// The caller never waits on a subscriber: a stuck one holds back only the queue.
func TestSetDefaultNetworkNeverBlocks(t *testing.T) {
	n, _ := testNetwork()
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	unsubscribe := n.Subscribe(func(crownauto.NetworkEvent) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
	})
	events, unsubscribeEvents := subscribe(n)
	defer unsubscribeEvents()
	n.set(1, "")
	<-entered
	done := make(chan struct{})
	go func() {
		for i := range 100 {
			n.set(int64(i%3), "")
			n.woke()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the caller waits on a stuck subscriber")
	}
	close(release)
	expect(t, events, crownauto.NetworkChanged)
	unsubscribe()
}

// After unsubscribe returns, f is not called again, even while a call of it was in progress.
func TestUnsubscribeWaitsForTheCall(t *testing.T) {
	n, _ := testNetwork()
	entered := make(chan struct{})
	release := make(chan struct{})
	var access sync.Mutex
	calls := 0
	unsubscribe := n.Subscribe(func(crownauto.NetworkEvent) {
		access.Lock()
		calls++
		first := calls == 1
		access.Unlock()
		if first {
			close(entered)
			<-release
		}
	})
	n.set(1, "")
	n.set(0, "")
	<-entered
	unsubscribed := make(chan struct{})
	go func() {
		unsubscribe()
		close(unsubscribed)
	}()
	select {
	case <-unsubscribed:
		t.Fatal("unsubscribe returned during a call")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-unsubscribed
	events, unsubscribeEvents := subscribe(n)
	defer unsubscribeEvents()
	expectNothing(t, n, events)
	access.Lock()
	defer access.Unlock()
	if calls != 1 {
		t.Fatalf("called %d times", calls)
	}
}

// The package functions drive the process's source: the first SetDefaultNetwork installs it, DeviceWoke before it does nothing.
func TestSetDefaultNetworkInstallsTheSource(t *testing.T) {
	saved := defaultNetwork
	n, installs := testNetwork()
	defaultNetwork = n
	t.Cleanup(func() { defaultNetwork = saved })
	events, unsubscribe := subscribe(n)
	defer unsubscribe()
	DeviceWoke()
	if len(installs()) != 0 {
		t.Fatal("DeviceWoke installed the source")
	}
	SetDefaultNetwork(5, "home")
	DeviceWoke()
	if len(installs()) != 1 || !n.Available() {
		t.Fatalf("installs %d, available %t", len(installs()), n.Available())
	}
	if place, network := installs()[0].(crownauto.PlacedSource).Place(); place != "home" || network != 5 {
		t.Fatalf("place %q of %d", place, network)
	}
	expect(t, events, crownauto.NetworkChanged, crownauto.NetworkWoke)
}
