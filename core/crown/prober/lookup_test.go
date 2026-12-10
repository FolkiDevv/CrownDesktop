package prober

import (
	"errors"
	"net/netip"
	"os"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// The scenarios of T/regime/DnsMessageTest.kt that are not about the message itself (miekg/dns builds and reads it):
// the order of the record types and the plain servers.

func TestATimedOutFamilyDoesNotStopTheOther(t *testing.T) {
	var asked []uint16
	found := askFamilies(families, func() time.Duration { return time.Second },
		func(qtype uint16, _ time.Duration) ([]string, error) {
			asked = append(asked, qtype)
			if qtype == dns.TypeA {
				return nil, os.ErrDeadlineExceeded
			}
			return []string{"2a02::1"}, nil
		}, func(error) { t.Fatal("a timeout is no failure") })
	if !slices.Equal(asked, []uint16{dns.TypeA, dns.TypeAAAA}) || !slices.Equal(found, []string{"2a02::1"}) {
		t.Fatalf("asked %v, found %v", asked, found)
	}
}

func TestAnotherFailureEndsTheServer(t *testing.T) {
	var asked []uint16
	var failures []error
	found := askFamilies(families, func() time.Duration { return time.Second },
		func(qtype uint16, _ time.Duration) ([]string, error) {
			asked = append(asked, qtype)
			return nil, syscall.ENETUNREACH
		}, func(err error) { failures = append(failures, err) })
	if !slices.Equal(asked, []uint16{dns.TypeA}) || len(found) != 0 || len(failures) != 1 {
		t.Fatalf("asked %v, found %v, failures %v", asked, found, failures)
	}
}

func TestNoTimeLeftAsksNothingMore(t *testing.T) {
	left := time.Second
	var asked []uint16
	found := askFamilies(families, func() time.Duration { return left },
		func(qtype uint16, wait time.Duration) ([]uint16, error) {
			if wait <= 0 {
				t.Fatal("asked with no time left")
			}
			asked = append(asked, qtype)
			left = 0
			return []uint16{qtype}, nil
		}, func(error) {})
	if !slices.Equal(asked, []uint16{dns.TypeA}) || !slices.Equal(found, []uint16{dns.TypeA}) {
		t.Fatalf("asked %v, found %v", asked, found)
	}
}

func TestPlainServersOnly(t *testing.T) {
	for entry, want := range map[string]string{
		"77.88.8.8":                                   "77.88.8.8:53",
		"udp://77.88.8.1:5353":                        "77.88.8.1:5353",
		"UDP://77.88.8.1/":                            "77.88.8.1:53",
		"2a02:6b8::feed:0ff":                          "[2a02:6b8::feed:ff]:53",
		"[2a02:6b8::feed:0ff]":                        "[2a02:6b8::feed:ff]:53",
		"udp://[2a02:6b8::feed:0ff]:54":               "[2a02:6b8::feed:ff]:54",
		"https://common.dot.dns.yandex.net/dns-query": "",
		"tls://77.88.8.8":                             "",
		"dns.yandex.ru":                               "",
		"300.1.1.1":                                   "",
		"1.1.1.1:0":                                   "",
		"1.1.1.1:65536":                               "",
		"[2a02:6b8::1]x":                              "",
		"fe80::1%eth0":                                "",
		"::ffff:1.2.3.4":                              "[::ffff:1.2.3.4]:53",
		"tcp://77.88.8.8:53":                          "",
		" 77.88.8.8 ":                                 "77.88.8.8:53",
		"77.88.8.8:53:53":                             "",
		"[2a02:6b8::1":                                "",
		"udp://77.88.8.8:abc":                         "",
	} {
		server, ok := plainServer(entry)
		got := ""
		if ok {
			got = server.String()
		}
		if got != want {
			t.Errorf("plainServer(%q) = %q, want %q", entry, got, want)
		}
	}
}

func TestAtMostFourPlainFallbackServers(t *testing.T) {
	servers := fallbackServers([]string{
		"https://dns.example/dns-query", "1.1.1.1", "tls://8.8.8.8", "1.0.0.1", "8.8.8.8", "8.8.4.4", "9.9.9.9",
	})
	want := []netip.AddrPort{
		netip.MustParseAddrPort("1.1.1.1:53"), netip.MustParseAddrPort("1.0.0.1:53"),
		netip.MustParseAddrPort("8.8.8.8:53"), netip.MustParseAddrPort("8.8.4.4:53"),
	}
	if !slices.Equal(servers, want) {
		t.Fatalf("servers %v", servers)
	}
}

func TestLookupGivesARecordsFirst(t *testing.T) {
	e := newEnv(t)
	e.dns.add("twice.test", "::1", "127.0.0.1")
	r := &resolver{network: e.network, s: e.s}

	found, err := r.lookup(t.Context(), "twice.test")

	want := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1")}
	if err != nil || !slices.Equal(found, want) {
		t.Fatalf("found %v, %v", found, err)
	}
}

func TestNetworkDNSKeepsItsAAnswerWhenAAAAStaysSilent(t *testing.T) {
	e := newEnv(t)
	e.s.networkDNSWait = 200 * time.Millisecond
	e.dns.silentAAAA.Store(true)
	e.dns.add("allowed0.test", "127.0.0.1")
	r := &resolver{network: e.network, servers: fallbackServers(e.cfg.WhitelistDNS), s: e.s}

	start := time.Now()
	found, err := r.lookup(t.Context(), "allowed0.test")

	if err != nil || !slices.Equal(found, []netip.Addr{netip.MustParseAddr("127.0.0.1")}) {
		t.Fatalf("found %v, %v", found, err)
	}
	if elapsed := time.Since(start); elapsed > e.s.networkDNSWait+500*time.Millisecond || e.fallback.asked.Load() != 0 {
		t.Fatalf("took %v, whitelisted DNS asked %d times", elapsed, e.fallback.asked.Load())
	}
}

func TestFailedLookupCarriesTheLossOfTheNetwork(t *testing.T) {
	e := newEnv(t)
	e.network.dns = nil
	e.network.refuse(e.fallback.addr().String(), syscall.ENETUNREACH)
	r := &resolver{network: e.network, servers: fallbackServers(e.cfg.WhitelistDNS), s: e.s}

	_, err := r.lookup(t.Context(), "allowed0.test")

	var lookup *lookupError
	if !errors.As(err, &lookup) || !errors.Is(err, syscall.ENETUNREACH) {
		t.Fatalf("error %v", err)
	}
}
