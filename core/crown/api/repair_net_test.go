package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"ThroneCore/crown/prober"
	"ThroneCore/crown/repair"
	"ThroneCore/crown/repair/netcheck"

	"github.com/miekg/dns"
)

// answeringDNS is a UDP DNS server on loopback that answers every A question with 192.0.2.1.
func answeringDNS(t *testing.T) netip.AddrPort {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buffer := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFrom(buffer)
			if err != nil {
				return
			}
			var query dns.Msg
			if query.Unpack(buffer[:n]) != nil || len(query.Question) != 1 {
				continue
			}
			reply := new(dns.Msg)
			reply.SetReply(&query)
			if question := query.Question[0]; question.Qtype == dns.TypeA {
				reply.Answer = append(reply.Answer, &dns.A{
					Hdr: dns.RR_Header{Name: question.Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
					A:   net.IPv4(192, 0, 2, 1),
				})
			}
			packed, _ := reply.Pack()
			conn.WriteTo(packed, from)
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr).AddrPort()
}

// boxOf is a running core whose remote DNS answers with addresses or err.
type boxOf struct {
	addresses []netip.Addr
	err       error
}

func (b boxOf) LookupRemote(context.Context, string) ([]netip.Addr, error) { return b.addresses, b.err }

// useNetcheck makes the real network checks answer CrownRepairCheck, on network and with box as the running core.
func useNetcheck(t *testing.T, network prober.Network, box netcheck.Box) {
	t.Helper()
	useChecks(t)
	repairNet = netcheckNetwork{
		networks: func() (prober.Network, bool) { return network, network != nil },
		box:      func() netcheck.Box { return box },
	}
}

// «DNS напрямую» through CrownRepairCheck asks the direct DNS server of the settings with netcheck.
func TestRepairNetcheckDirectDNS(t *testing.T) {
	server := answeringDNS(t)
	for name, c := range map[string]struct {
		direct string
		status repair.Status
		skip   repair.Skip
		find   []repair.Finding
	}{
		"answers":     {fmt.Sprintf("udp://%s", server), repair.OK, "", nil},
		"no answer":   {"tcp://127.0.0.1:1", repair.Fail, "", []repair.Finding{repair.FindingDNSNoAnswer}},
		"unsupported": {"tls://1.1.1.1", repair.Skipped, repair.SkipUnsupportedDNS, nil},
	} {
		t.Run(name, func(t *testing.T) {
			useNetcheck(t, newFakeNetwork("wifi"), nil)
			got := check(t, repair.DNSDirect, &RepairInputs{DirectDns: c.direct, ConnectionMethod: "tun"},
				passed(repair.Internet), passed(repair.Clock))
			wants(t, got, c.status, c.skip, c.find...)
			if c.status == repair.Fail && got.GetNote() == "" {
				t.Error("no reason in the note")
			}
		})
	}
}

// «DNS через VPN» through CrownRepairCheck asks the running core; without one it is vpn_off.
func TestRepairNetcheckVPNDNS(t *testing.T) {
	inputs := &RepairInputs{RemoteDns: "tcp://8.8.8.8", ConnectionMethod: "tun", VpnConnected: true}
	for name, c := range map[string]struct {
		box    netcheck.Box
		status repair.Status
		skip   repair.Skip
		find   []repair.Finding
	}{
		"answers":   {boxOf{addresses: []netip.Addr{netip.MustParseAddr("192.0.2.9")}}, repair.OK, "", nil},
		"no answer": {boxOf{err: errors.New("lookup blocked.test: i/o timeout")}, repair.Fail, "", []repair.Finding{repair.FindingVPNDNSNoAnswer}},
		"no core":   {nil, repair.Skipped, repair.SkipVPNOff, nil},
	} {
		t.Run(name, func(t *testing.T) {
			useNetcheck(t, newFakeNetwork("wifi"), c.box)
			got := check(t, repair.DNSVPN, inputs, vpnReady()...)
			wants(t, got, c.status, c.skip, c.find...)
			if c.status == repair.Fail && !strings.Contains(got.GetNote(), "i/o timeout") {
				t.Errorf("note %q", got.GetNote())
			}
		})
	}
}

// The real wiring asks the core CoreStarted handed over, and nothing once it stopped.
func TestRepairNetcheckRunningCore(t *testing.T) {
	useChecks(t)
	repairNet = netcheckNetwork{networks: func() (prober.Network, bool) { return newFakeNetwork("wifi"), true }}
	wiringAccess.Lock()
	savedBox, savedMark := coreBox, coreMark
	coreBox, coreMark = nil, 0
	wiringAccess.Unlock()
	t.Cleanup(func() {
		wiringAccess.Lock()
		coreBox, coreMark = savedBox, savedMark
		wiringAccess.Unlock()
	})
	inputs := &RepairInputs{RemoteDns: "tcp://8.8.8.8", ConnectionMethod: "tun", VpnConnected: true}
	wants(t, check(t, repair.DNSVPN, inputs, vpnReady()...), repair.Skipped, repair.SkipVPNOff)

	// A core whose context has no DNS router: it is asked, and fails with its reason.
	wiringAccess.Lock()
	coreBox = context.Background()
	wiringAccess.Unlock()
	got := check(t, repair.DNSVPN, inputs, vpnReady()...)
	wants(t, got, repair.Fail, "", repair.FindingVPNDNSNoAnswer)
	if !strings.Contains(got.GetNote(), "DNS router") {
		t.Errorf("note %q", got.GetNote())
	}
}

// A core that reloads between the looks of «DNS через VPN» is asked again as the new core, not as the one stopped.
func TestRepairNetcheckVPNDNSAsksTheReloadedCore(t *testing.T) {
	useChecks(t)
	var looks atomic.Int32
	repairNet = netcheckNetwork{
		networks: func() (prober.Network, bool) { return newFakeNetwork("wifi"), true },
		box: func() netcheck.Box {
			if looks.Add(1) == 1 {
				return boxOf{err: errors.New("dns router closed")}
			}
			return boxOf{addresses: []netip.Addr{netip.MustParseAddr("192.0.2.9")}}
		},
	}
	inputs := &RepairInputs{RemoteDns: "tcp://8.8.8.8", ConnectionMethod: "tun", VpnConnected: true}
	wants(t, check(t, repair.DNSVPN, inputs, vpnReady()...), repair.OK, "")
	if got := looks.Load(); got != 2 {
		t.Errorf("%d looks, want 2", got)
	}
}
