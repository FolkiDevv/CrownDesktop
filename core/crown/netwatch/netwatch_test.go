package netwatch

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"testing"
	"time"

	"ThroneCore/crown/regime"
	"ThroneCore/internal/scan"
)

type fakeSource struct {
	access   sync.Mutex
	current  Snapshot
	changed  func()
	dns      map[int][]netip.Addr
	watchErr error
}

func (s *fakeSource) snapshot() (Snapshot, error) {
	s.access.Lock()
	defer s.access.Unlock()
	return s.current, nil
}

func (s *fakeSource) watch(changed func()) (func(), error) {
	if s.watchErr != nil {
		return nil, s.watchErr
	}
	s.access.Lock()
	defer s.access.Unlock()
	s.changed = changed
	return func() {}, nil
}

func (s *fakeSource) dnsServers(index int, _ string) []netip.Addr {
	return s.dns[index]
}

func (s *fakeSource) set(snapshot Snapshot) {
	s.access.Lock()
	s.current = snapshot
	changed := s.changed
	s.access.Unlock()
	changed()
}

func startFake(t *testing.T, initial Snapshot) (*fakeSource, *Watcher) {
	t.Helper()
	src := &fakeSource{current: initial}
	w := newWatcher(src, time.Now, t.Logf)
	w.start()
	t.Cleanup(w.close)
	return src, w
}

func nextEvent(t *testing.T, events <-chan Event) Event {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return Event{}
	}
}

func TestWatcherCurrentIsReadyAtStart(t *testing.T) {
	_, w := startFake(t, snap(4, ethernet, wifi))
	got := w.Current()
	if got.Handle == 0 || got.Name != "Ethernet" || got.Index != 4 || got.Since.IsZero() {
		t.Fatalf("current %+v, want Ethernet", got)
	}
	if !w.Alive(got.Handle) {
		t.Fatal("the current network is not alive")
	}
}

func TestWatcherEvents(t *testing.T) {
	src, w := startFake(t, snap(4, ethernet, wifi))
	events := make(chan Event, 8)
	unsubscribe := w.Subscribe(func(event Event) { events <- event })
	eth := w.Current()

	src.set(snap(7, ethernet, wifi))
	toWifi := nextEvent(t, events)
	if toWifi.Previous != eth || toWifi.Network.Name != "Wi-Fi" {
		t.Fatalf("event %+v, want Ethernet -> Wi-Fi", toWifi)
	}

	src.set(snap(0))
	gone := nextEvent(t, events)
	if gone.Previous != toWifi.Network || gone.Network.Handle != 0 {
		t.Fatalf("event %+v, want Wi-Fi -> none", gone)
	}
	if w.Alive(eth.Handle) || w.Alive(toWifi.Network.Handle) {
		t.Fatal("a network is alive after every interface went away")
	}

	src.set(snap(4, ethernet))
	back := nextEvent(t, events)
	if back.Previous.Handle != 0 || back.Network.Handle == eth.Handle || back.Network.Name != "Ethernet" {
		t.Fatalf("event %+v, want none -> Ethernet under a new handle", back)
	}

	unsubscribe()
	src.set(snap(0))
	deadline := time.Now().Add(5 * time.Second)
	for w.Current().Handle != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case event := <-events:
		t.Fatalf("event %+v after unsubscribe", event)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestWatcherPollsWithoutNotifications(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for one poll")
	}
	src := &fakeSource{current: snap(0), watchErr: errors.New("no monitor")}
	w := newWatcher(src, time.Now, t.Logf)
	w.start()
	t.Cleanup(w.close)
	src.access.Lock()
	src.current = snap(4, ethernet)
	src.access.Unlock()
	deadline := time.Now().Add(pollInterval + 5*time.Second)
	for w.Current().Handle == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the change was not picked up by polling")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestWatcherCellularAndDNS(t *testing.T) {
	modem := Interface{Index: 9, Name: "Cellular", Up: true, Cellular: true, Addresses: prefixes("100.64.12.7/32"), Gateways: addrs("0.0.0.0")}
	// A VPN that put its resolver (10.8.0.1) into resolv.conf, which Linux falls back to.
	src, w := startFake(t, snap(9, modem, wifi, otherVPN))
	src.dns = map[int][]netip.Addr{
		9: addrs("10.177.0.34", "10.8.0.1", "127.0.0.53", "fec0:0:0:ffff::1", "fe80::1", "10.177.0.34", "::ffff:10.177.0.35", "2001:4860:4860::8888"),
	}
	h := w.Current().Handle
	if !w.Cellular(h) {
		t.Fatal("the modem's network is not cellular")
	}
	got := w.DNSServers(h)
	want := addrs("10.177.0.34", "10.177.0.35", "2001:4860:4860::8888")
	if len(got) != len(want) {
		t.Fatalf("DNS %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("DNS %v, want %v", got, want)
		}
	}
	if w.DNSServers(h+100) != nil || w.Cellular(h+100) {
		t.Fatal("a network that is not there has DNS servers or is cellular")
	}
}

func TestControlOfAGoneNetworkFailsAsNetworkGone(t *testing.T) {
	src, w := startFake(t, snap(4, ethernet))
	h := w.Current().Handle
	events := make(chan Event, 1)
	w.Subscribe(func(event Event) { events <- event })
	src.set(snap(0))
	nextEvent(t, events)

	dialer := net.Dialer{Control: w.Control(h), Timeout: time.Second}
	conn, err := dialer.Dial("udp4", "127.0.0.1:9")
	if err == nil {
		conn.Close()
		t.Fatal("dialed through a network that is gone")
	}
	if !errors.Is(err, ErrGone) || !errors.Is(err, scan.ErrNoEgress) {
		t.Fatalf("error %v is not ErrGone wrapping scan.ErrNoEgress", err)
	}
	if !regime.IsNetworkGone(err) {
		t.Fatalf("regime.IsNetworkGone(%v) is false", err)
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) || errno != errNetDown {
		t.Fatalf("error %v does not carry the OS's network-down errno", err)
	}
}

// TestControlBindsToTheInterface binds a real socket to the loopback interface, the one every OS has, through a Watcher
// whose snapshot calls it a network (an address that is not loopback, as identity requires).
func TestControlBindsToTheInterface(t *testing.T) {
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	var loopback *net.Interface
	for i := range interfaces {
		if interfaces[i].Flags&net.FlagLoopback != 0 && interfaces[i].Flags&net.FlagUp != 0 {
			loopback = &interfaces[i]
			break
		}
	}
	if loopback == nil {
		t.Skip("no loopback interface")
	}
	lo := Interface{Index: loopback.Index, Name: loopback.Name, Up: true, Addresses: prefixes("192.0.2.1/24"), Gateways: addrs("0.0.0.0")}
	_, w := startFake(t, snap(loopback.Index, lo))
	listener, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	dialer := net.Dialer{Control: w.Control(w.Current().Handle), Timeout: time.Second}
	conn, err := dialer.Dial("udp4", listener.LocalAddr().String())
	if err != nil {
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			t.Skipf("binding to an interface needs privileges here: %v", err)
		}
		t.Fatalf("dial bound to %s: %v", loopback.Name, err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("netwatch")); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 16)
	listener.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := listener.ReadFrom(buffer)
	if err != nil || string(buffer[:n]) != "netwatch" {
		t.Fatalf("read %q, %v", buffer[:n], err)
	}
}

// Describe names a network for the log of «Починка» (#217): interface, index and default gateways.
func TestWatcherDescribe(t *testing.T) {
	dual := Interface{
		Index: 19, Name: "Ethernet 2", Up: true,
		Addresses: prefixes("192.168.1.20/24", "2001:db8::20/64"),
		Gateways:  addrs("192.168.1.1", "fe80::1"),
	}
	modem := Interface{Index: 9, Name: "Cellular", Up: true, Cellular: true, Addresses: prefixes("100.64.12.7/32"), Gateways: addrs("0.0.0.0")}
	src, w := startFake(t, snap(19, dual, modem))
	events := make(chan Event, 8)
	t.Cleanup(w.Subscribe(func(event Event) { events <- event }))
	h := w.Current().Handle
	if got, want := w.Describe(h), fmt.Sprintf("network %d (Ethernet 2, index 19, gw 192.168.1.1 fe80::1)", h); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	src.set(snap(9, modem))
	nextEvent(t, events)
	cellular := w.Current().Handle
	if got, want := w.Describe(cellular), fmt.Sprintf("network %d (Cellular, index 9, gw on-link)", cellular); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := w.Describe(h), fmt.Sprintf("network %d (gone)", h); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := w.Describe(0); got != "no network" {
		t.Errorf("got %q for no network", got)
	}
}
