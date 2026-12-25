package repair

import (
	"errors"
	"slices"
	"testing"

	shared "ThroneCore/crown/repair"
)

func TestDecideService(t *testing.T) {
	cases := []struct {
		method Method
		priv   bool
		state  ServiceState
		err    error
		status shared.Status
		want   shared.Finding
		skip   shared.Skip
	}{
		{MethodSystemProxy, false, ServiceMissing, nil, shared.Skipped, "", shared.SkipNotApplicable},
		{MethodProxyOnly, false, ServiceMissing, nil, shared.Skipped, "", shared.SkipNotApplicable},
		{MethodTUN, true, ServiceMissing, nil, shared.OK, "", ""},
		{MethodTUN, false, 0, ErrUnsupported, shared.Skipped, "", shared.SkipUnsupportedOS},
		{MethodTUN, false, 0, errors.New("x"), shared.Warn, "", ""},
		{MethodTUN, false, ServiceMissing, nil, shared.Fail, shared.FindingServiceMissing, ""},
		{MethodTUN, false, ServiceStopped, nil, shared.Fail, shared.FindingServiceStopped, ""},
		{MethodTUN, false, ServiceRunning, nil, shared.OK, "", ""},
	}
	for i, c := range cases {
		r := DecideService(c.method, c.priv, c.state, c.err)
		if r.Status != c.status || r.Skip != c.skip || (c.want != "" && !r.Has(c.want)) {
			t.Errorf("%d: %+v", i, r)
		}
	}
}

func TestDecideFirewallFailsClosed(t *testing.T) {
	if r := DecideFirewall(nil, errors.New("no policy")); r.Status != shared.Warn {
		t.Fatalf("unread policy = %+v", r)
	}
	if r := DecideFirewall([]string{"Block Crown"}, nil); !r.Has(shared.FindingFirewallBlock) {
		t.Fatal(r)
	}
	if r := DecideFirewall(nil, ErrUnsupported); r.Skip != shared.SkipUnsupportedOS {
		t.Fatal(r)
	}
}

func TestDecideOtherVPN(t *testing.T) {
	in := ConflictInputs{OwnTunActive: true, OwnTunPrefix: "throne-tun", OS: "windows", OwnPIDs: []int{10}}
	adapters := []Adapter{{Name: "throne-tun 2"}, {Name: "WG", Description: "WireGuard Tunnel"}}
	procs := []Process{{10, "Crown.exe"}, {11, "nekoray.exe"}, {12, "notepad.exe"}}
	r := DecideOtherVPN(in, adapters, nil, procs, nil)
	if r.Status != shared.Fail || !r.Has(shared.FindingOtherTUN) || !r.Has(shared.FindingOtherClient) {
		t.Fatalf("%+v", r)
	}
	// Crown's own adapter and process only.
	if r := DecideOtherVPN(in, adapters[:1], nil, procs[:1], nil); r.Status != shared.OK {
		t.Fatalf("own = %+v", r)
	}
	// A probe that failed with nothing found is not a pass.
	if r := DecideOtherVPN(in, nil, errors.New("x"), nil, nil); r.Status != shared.Warn {
		t.Fatalf("failed probe = %+v", r)
	}
	// Crown's TUN off: an adapter of its name is somebody's.
	in.OwnTunActive = false
	if r := DecideOtherVPN(in, adapters[:1], nil, nil, nil); !r.Has(shared.FindingOtherTUN) {
		t.Fatal(r)
	}
}

func TestDecideProxyPort(t *testing.T) {
	own := ProxyPortInputs{Port: 2080, Method: MethodSystemProxy, VPNConnected: true, OwnPIDs: []int{7}}
	lan := func(host string, port int) ProxySlot {
		return ProxySlot{ID: "lan", Enabled: true, Endpoints: []Endpoint{{Host: host, Port: port}}}
	}
	// Pointing at Crown's own port, held by its core.
	r := DecideProxyPort(own, ProxyPortScan{Slots: []ProxySlot{lan("127.0.0.1", 2080)}, Listeners: []Listener{{2080, 7, "core"}}})
	if r.Status != shared.OK {
		t.Fatalf("own = %+v", r)
	}
	// Port held by someone else.
	r = DecideProxyPort(own, ProxyPortScan{Listeners: []Listener{{2080, 99, "other"}}})
	if r.Status != shared.Fail || !r.Has(shared.FindingPortBusy) {
		t.Fatalf("busy = %+v", r)
	}
	// A stale proxy left on a dead local port.
	tun := ProxyPortInputs{Port: 2080, Method: MethodTUN, VPNConnected: true}
	r = DecideProxyPort(tun, ProxyPortScan{Slots: []ProxySlot{lan("localhost", 3128)}})
	if r.Status != shared.Fail || !r.Has(shared.FindingStaleProxy) {
		t.Fatalf("stale = %+v", r)
	}
	// Another host: a warning in TUN mode, the host itself never in the note.
	r = DecideProxyPort(tun, ProxyPortScan{Slots: []ProxySlot{lan("10.9.8.7", 8080)}})
	if r.Status != shared.Warn || !r.Has(shared.FindingForeignProxy) || slices.Contains([]string{r.Note}, "10.9.8.7") {
		t.Fatalf("foreign = %+v", r)
	}
	// Socket table unread: no stale judgement, a warning at best.
	r = DecideProxyPort(tun, ProxyPortScan{Slots: []ProxySlot{lan("127.0.0.1", 3128)}, ListenersErr: errors.New("x")})
	if r.Status != shared.Warn || r.Has(shared.FindingStaleProxy) {
		t.Fatalf("unread = %+v", r)
	}
	// System proxy method, connected, proxy not pointing at Crown.
	r = DecideProxyPort(own, ProxyPortScan{Listeners: []Listener{{2080, 7, "core"}}})
	if r.Status != shared.Fail {
		t.Fatalf("own missing = %+v", r)
	}
	if r := DecideProxyPort(tun, ProxyPortScan{SlotsErr: ErrUnsupported, ListenersErr: ErrUnsupported}); r.Skip != shared.SkipUnsupportedOS {
		t.Fatal(r)
	}
}

func TestProcParsers(t *testing.T) {
	tcp := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:0820 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 4242 1 0
   1: 0100007F:0821 0100007F:9999 01 00000000:00000000 00:00000000 00000000  1000        0 4343 1 0`
	if got := ParseProcNetTCP(tcp); len(got) != 1 || got[0] != [2]uint64{2080, 4242} {
		t.Fatalf("tcp = %v", got)
	}
	route := `Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
eth0	00000000	0102A8C0	0003	0	0	100	00000000	0	0	0
tun0	00000000	00000000	0001	0	0	0	00000080	0	0	0
tun0	00000080	00000000	0001	0	0	0	00000080	0	0	0
eth0	0002A8C0	00000000	0001	0	0	100	00FFFFFF	0	0	0`
	if got := ParseProcNetRoute(route); !slices.Equal(got, []string{"eth0", "tun0"}) {
		t.Fatalf("route = %v", got)
	}
	v6 := `00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003 wg0
fe800000000000000000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001 eth0`
	if got := ParseProcNetIPv6Route(v6); !slices.Equal(got, []string{"wg0"}) {
		t.Fatalf("v6 = %v", got)
	}
	if tun, _ := TunnelName("wg0"); !tun {
		t.Fatal("wg0")
	}
	if _, ppp := TunnelName("ppp0"); !ppp {
		t.Fatal("ppp0")
	}
}
