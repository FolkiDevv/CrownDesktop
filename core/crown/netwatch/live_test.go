package netwatch

import (
	"net"
	"os"
	"testing"
	"time"
)

// TestLive runs the process's watcher over the real OS and logs what it sees, for checking on a live machine:
//
//	NETWATCH_LIVE=2m go test -run TestLive -v ./crown/netwatch
//
// It logs every network the watcher issues or drops, every change of the default network, and for the default network
// its DNS servers and whether it is cellular. Switch networks while it runs.
func TestLive(t *testing.T) {
	value := os.Getenv("NETWATCH_LIVE")
	if value == "" {
		t.Skip("set NETWATCH_LIVE to a duration to watch the real networks")
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		t.Fatalf("NETWATCH_LIVE: %v", err)
	}
	report := func(n Network) {
		if n.Handle == 0 {
			t.Logf("current: no network")
			return
		}
		t.Logf("current: network %d on %s (interface %d) since %s, alive %v, cellular %v, DNS %v",
			n.Handle, n.Name, n.Index, n.Since.Format(time.TimeOnly), Alive(n.Handle), Cellular(n.Handle), DNSServers(n.Handle))
	}
	if snapshot, err := newSystemSource().snapshot(); err == nil {
		t.Logf("default interface by auto_detect_interface: %d", snapshot.Default)
		for _, ifc := range snapshot.Interfaces {
			t.Logf("interface %d %q: up %v, virtual %v, cellular %v, gateways %v, addresses %v",
				ifc.Index, ifc.Name, ifc.Up, ifc.Virtual, ifc.Cellular, ifc.Gateways, ifc.Addresses)
		}
	}
	report(Current())
	// NETWATCH_LIVE_DIAL=host:port also dials it through the current network, to see the socket bound to its interface.
	if target := os.Getenv("NETWATCH_LIVE_DIAL"); target != "" {
		dialer := net.Dialer{Control: Control(Current().Handle), Timeout: 5 * time.Second}
		conn, err := dialer.Dial("tcp", target)
		if err != nil {
			t.Logf("dial %s through network %d: %v", target, Current().Handle, err)
		} else {
			t.Logf("dial %s through network %d: local address %s", target, Current().Handle, conn.LocalAddr())
			conn.Close()
		}
	}
	unsubscribe := Subscribe(func(event Event) {
		t.Logf("event: %s -> %s", describe(event.Previous), describe(event.Network))
		report(event.Network)
	})
	defer unsubscribe()
	time.Sleep(duration)
	report(Current())
}
