package netwatch

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func TestParseProcRoute(t *testing.T) {
	// The kernel's host-order numbers, as this machine prints them.
	hostOrder := func(addr string) string {
		raw := netip.MustParseAddr(addr).As4()
		return fmt.Sprintf("%08X", binary.NativeEndian.Uint32(raw[:]))
	}
	text := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"wlan0\t00000000\t" + hostOrder("192.168.2.1") + "\t0003\t0\t0\t600\t00000000\t0\t0\t0\n" +
		"wlan0\t" + hostOrder("192.168.2.0") + "\t00000000\t0001\t0\t0\t600\t" + hostOrder("255.255.255.0") + "\t0\t0\t0\n" +
		"wwan0\t00000000\t00000000\t0001\t0\t0\t700\t00000000\t0\t0\t0\n" +
		"eth0\t00000000\t" + hostOrder("10.0.0.1") + "\t0002\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"lo\t00000000\t00000000\t0201\t0\t0\t0\t00000000\t0\t0\t0\n"
	got := parseProcRoute(text)
	want := []route{
		{name: "wlan0", gateway: netip.MustParseAddr("192.168.2.1")},
		{name: "wwan0", gateway: netip.IPv4Unspecified()},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("routes %+v, want %+v", got, want)
	}
}

func TestParseProcIPv6Route(t *testing.T) {
	text := "" +
		"00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003     eth0\n" +
		"20010db8000100020000000000000000 40 00000000000000000000000000000000 00 00000000000000000000000000000000 00000100 00000001 00000000 00000001     eth0\n" +
		"00000000000000000000000000000000 00 00000000000000000000000000000000 00 00000000000000000000000000000000 ffffffff 00000001 00000000 00200200       lo\n" +
		"00000000000000000000000000000000 00 00000000000000000000000000000000 00 00000000000000000000000000000000 00000400 00000001 00000000 00000001    wwan0\n"
	got := parseProcIPv6Route(text)
	want := []route{
		{name: "eth0", gateway: netip.MustParseAddr("fe80::1")},
		{name: "wwan0", gateway: netip.IPv6Unspecified()},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("routes %+v, want %+v", got, want)
	}
}

func TestParseResolvedLink(t *testing.T) {
	text := "# This is private data. Do not parse.\n" +
		"LLMNR=yes\n" +
		"MDNS=no\n" +
		"SERVERS=192.168.2.1 [fe80::1%2]:53 1.1.1.1#cloudflare-dns.com 9.9.9.9:853#dns.quad9.net 2001:db8::53\n" +
		"DOMAINS=lan\n"
	got := parseResolvedLink(text)
	want := addrs("192.168.2.1", "fe80::1%2", "1.1.1.1", "9.9.9.9", "2001:db8::53")
	if !slices.Equal(got, want) {
		t.Fatalf("servers %v, want %v", got, want)
	}
}

func TestParseResolvConf(t *testing.T) {
	text := "# generated\nnameserver 127.0.0.53\noptions edns0\nnameserver 192.168.2.1 # router\nsearch lan\n"
	got := parseResolvConf(text)
	want := addrs("127.0.0.53", "192.168.2.1")
	if !slices.Equal(got, want) {
		t.Fatalf("servers %v, want %v", got, want)
	}
}

const scutilDNS = `
DNS configuration

resolver #1
  search domain[0] : lan
  nameserver[0] : 192.168.1.1
  nameserver[1] : fe80::1%en0
  if_index : 6 (en0)
  flags    : Request A records, Request AAAA records
  reach    : 0x00020002 (Reachable,Directly Reachable Address)

resolver #2
  domain   : local
  options  : mdns
  timeout  : 5
  flags    : Request A records, Request AAAA records
  reach    : 0x00000000 (Not Reachable)
  order    : 300000

resolver #3
  domain   : corp.example
  nameserver[0] : 10.1.1.1
  if_index : 6 (en0)

DNS configuration (for scoped queries)

resolver #1
  search domain[0] : lan
  nameserver[0] : 192.168.1.1
  nameserver[1] : fe80::1%en0
  if_index : 6 (en0)
  flags    : Scoped, Request A records, Request AAAA records
  reach    : 0x00020002 (Reachable,Directly Reachable Address)

resolver #2
  nameserver[0] : 172.20.10.1
  if_index : 14 (en7)
  flags    : Scoped, Request A records
  reach    : 0x00020002 (Reachable,Directly Reachable Address)
`

func TestParseScutilDNS(t *testing.T) {
	if got, want := parseScutilDNS(scutilDNS, 6), addrs("192.168.1.1", "fe80::1%en0"); !slices.Equal(got, want) {
		t.Fatalf("en0: %v, want %v", got, want)
	}
	if got, want := parseScutilDNS(scutilDNS, 14), addrs("172.20.10.1"); !slices.Equal(got, want) {
		t.Fatalf("en7: %v, want %v", got, want)
	}
	if got := parseScutilDNS(scutilDNS, 3); got != nil {
		t.Fatalf("an interface with no resolvers: %v", got)
	}
	// Without the scoped section, the default resolvers of the interface, not the supplemental ones for a domain.
	unscoped := scutilDNS[:strings.Index(scutilDNS, "DNS configuration (for scoped")]
	if got, want := parseScutilDNS(unscoped, 6), addrs("192.168.1.1", "fe80::1%en0"); !slices.Equal(got, want) {
		t.Fatalf("en0 without scoped resolvers: %v, want %v", got, want)
	}
}

func TestParseUevent(t *testing.T) {
	if got := parseUevent("DEVTYPE=wwan\nINTERFACE=wwan0\nIFINDEX=5\n"); got != "wwan" {
		t.Fatalf("devtype %q", got)
	}
	if got := parseUevent("INTERFACE=eth0\nIFINDEX=2\n"); got != "" {
		t.Fatalf("devtype %q", got)
	}
}
