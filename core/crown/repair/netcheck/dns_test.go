package netcheck

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"net/netip"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/checkconfig"
)

const trusted = "time.test"

func cfgWith(whitelist ...string) checkconfig.Config {
	return checkconfig.Config{
		TimeHosts:     []string{trusted},
		WhitelistDNS:  whitelist,
		ProbesBlocked: []string{"https://blocked.test/generate_204"},
	}
}

func TestDirectDNSAnswers(t *testing.T) {
	d := startDNS(t)
	d.add(trusted, "192.0.2.1", "2001:db8::1")
	doh := httptest.NewTLSServer(dohHandler(d))
	defer doh.Close()
	port := d.addr().Port()
	for _, server := range []string{
		fmt.Sprintf("127.0.0.1:%d", port),
		fmt.Sprintf("udp://127.0.0.1:%d", port),
		fmt.Sprintf("tcp://127.0.0.1:%d", port),
		doh.URL + "/dns-query",
		// A query string stays one.
		doh.URL + "/dns-query?ct=application/dns-message",
		// The first entry of a list counts.
		fmt.Sprintf(" udp://127.0.0.1:%d, tls://192.0.2.53", port),
		"local",
		"",
	} {
		t.Run(server, func(t *testing.T) {
			network := &testNetwork{dns: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
			s := testSettings(doh)
			s.dnsPort = port
			result := directDNS(context.Background(), network, server, cfgWith(), s)
			if !result.Answered() || result.Failed() || result.Unsupported {
				t.Fatalf("result %+v, want an answer", result)
			}
			if !slices.Equal(result.Addresses, []netip.Addr{netip.MustParseAddr("192.0.2.1")}) {
				t.Fatalf("addresses %v, want the A record", result.Addresses)
			}
			if result.Name != trusted {
				t.Fatalf("result %+v: wrong name", result)
			}
			if len(network.boundSockets()) == 0 {
				t.Fatal("the question did not go through the network")
			}
		})
	}
}

func TestDirectDNSAnswersWithAAAAOnly(t *testing.T) {
	d := startDNS(t)
	d.add(trusted, "2001:db8::1")
	result := directDNS(context.Background(), &testNetwork{}, d.addr().String(), cfgWith(), testSettings(nil))
	if !slices.Equal(result.Addresses, []netip.Addr{netip.MustParseAddr("2001:db8::1")}) {
		t.Fatalf("result %+v, want the AAAA record", result)
	}
}

func TestDirectDNSDoesNotAnswer(t *testing.T) {
	unknown := startDNS(t)
	silent := startDNS(t)
	silent.silent.Store(true)
	for _, c := range []struct {
		name, server string
	}{
		{"nxdomain", unknown.addr().String()},
		{"silent udp", "udp://" + silent.addr().String()},
		{"silent tcp", "tcp://" + silent.addr().String()},
		{"refused", "tcp://127.0.0.1:1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			started := time.Now()
			result := directDNS(context.Background(), &testNetwork{}, c.server, cfgWith(), testSettings(nil))
			if !result.Failed() || result.Err == nil {
				t.Fatalf("result %+v, want no answer with its reason", result)
			}
			// A silent server is waited for 500 ms at most.
			if elapsed := time.Since(started); elapsed > 2*time.Second {
				t.Fatalf("the check took %v", elapsed)
			}
		})
	}
}

func TestDirectDNSLocalAsksEveryNetworkServerAtOnce(t *testing.T) {
	answering := startDNS(t)
	answering.add(trusted, "192.0.2.1")
	// The same port on another loopback address: the network's servers share port 53. macOS has no 127.0.0.2 by
	// default.
	if probe, err := net.ListenPacket("udp", "127.0.0.2:0"); err != nil {
		t.Skip("no 127.0.0.2 here:", err)
	} else {
		probe.Close()
	}
	silent := startDNSAt(t, fmt.Sprintf("127.0.0.2:%d", answering.addr().Port()))
	silent.silent.Store(true)
	network := &testNetwork{dns: []netip.Addr{netip.MustParseAddr("127.0.0.2"), netip.MustParseAddr("127.0.0.1")}}
	s := testSettings(nil)
	s.dnsPort = answering.addr().Port()
	s.dnsWait = time.Minute
	started := time.Now()
	result := directDNS(context.Background(), network, "local", cfgWith(), s)
	if !result.Answered() || time.Since(started) > time.Second {
		t.Fatalf("result %+v in %v: a silent first server must not hold the answer of the second", result, time.Since(started))
	}
}

func TestWhitelistDNS(t *testing.T) {
	unknown := startDNS(t)
	silent := startDNS(t)
	silent.silent.Store(true)
	whitelist := startDNS(t)
	whitelist.add(trusted, "192.0.2.7")
	for _, c := range []struct {
		name        string
		entries     []string
		answered    bool
		unsupported bool
		server      string
	}{
		{"the first that answers", []string{"tls://192.0.2.53", "udp://" + silent.addr().String(), unknown.addr().String(), whitelist.addr().String()}, true, false, whitelist.addr().String()},
		{"none", nil, false, true, ""},
		{"none spoken", []string{"tls://192.0.2.53", "quic://192.0.2.53", "local"}, false, true, ""},
		{"none answers", []string{unknown.addr().String()}, false, false, unknown.addr().String()},
	} {
		t.Run(c.name, func(t *testing.T) {
			result := whitelistDNS(context.Background(), &testNetwork{}, cfgWith(c.entries...), testSettings(nil))
			if result.Answered() != c.answered || result.Unsupported != c.unsupported || result.Server != c.server {
				t.Fatalf("result %+v, want answered %v, unsupported %v from %q", result, c.answered, c.unsupported, c.server)
			}
		})
	}
}

func TestWhitelistDNSAsksAtMostFourServers(t *testing.T) {
	var servers []*fakeDNS
	var entries []string
	for range 6 {
		d := startDNS(t)
		servers = append(servers, d)
		entries = append(entries, d.addr().String())
	}
	whitelistDNS(context.Background(), &testNetwork{}, cfgWith(entries...), testSettings(nil))
	for i, d := range servers {
		if asked := d.asked.Load() > 0; asked != (i < MaxWhitelistServers) {
			t.Fatalf("whitelist server %d asked: %v", i, asked)
		}
	}
}

func TestDirectDNSUnsupportedScheme(t *testing.T) {
	for _, server := range []string{"tls://1.1.1.1", "quic://1.1.1.1", "h3://dns.example/dns-query", "dhcp://auto", "udp://1.1.1.1/path", "tcp://"} {
		t.Run(server, func(t *testing.T) {
			network := &testNetwork{}
			result := directDNS(context.Background(), network, server, cfgWith(), testSettings(nil))
			if !result.Unsupported || result.Failed() {
				t.Fatalf("result %+v, want unsupported", result)
			}
			if len(network.boundSockets()) != 0 {
				t.Fatal("something was asked")
			}
		})
	}
}

func TestDNSWithoutANetwork(t *testing.T) {
	for _, result := range []DNSResult{
		directDNS(context.Background(), nil, "1.1.1.1", cfgWith(), testSettings(nil)),
		whitelistDNS(context.Background(), nil, cfgWith("1.1.1.1"), testSettings(nil)),
	} {
		if !errors.Is(result.Err, ErrNoNetwork) || result.Answered() {
			t.Fatalf("result %+v, want no network", result)
		}
	}
}

func TestDirectDNSLocalWithoutServers(t *testing.T) {
	result := directDNS(context.Background(), &testNetwork{}, "local", cfgWith(), testSettings(nil))
	if !result.Failed() || !errors.Is(result.Err, ErrNoServers) {
		t.Fatalf("result %+v, want no answer for want of servers", result)
	}
}

func TestDirectDNSWithoutAName(t *testing.T) {
	d := startDNS(t)
	result := directDNS(context.Background(), &testNetwork{}, d.addr().String(), checkconfig.Config{}, testSettings(nil))
	if !errors.Is(result.Err, ErrNoName) || d.asked.Load() != 0 {
		t.Fatalf("result %+v, want no name and nothing asked", result)
	}
}

func TestDirectDNSStopsAtOnceWhenCancelled(t *testing.T) {
	silent := startDNS(t)
	silent.silent.Store(true)
	for _, server := range []string{"udp://" + silent.addr().String(), "tcp://" + silent.addr().String()} {
		t.Run(server, func(t *testing.T) {
			s := testSettings(nil)
			s.dnsWait = time.Minute
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(100*time.Millisecond, cancel)
			started := time.Now()
			result := directDNS(ctx, &testNetwork{}, server, cfgWith(), s)
			if elapsed := time.Since(started); elapsed > time.Second {
				t.Fatalf("the cancelled check took %v", elapsed)
			}
			if result.Answered() {
				t.Fatalf("result %+v from a cancelled check", result)
			}
		})
	}
}

// fakeBox is a running core whose remote DNS answers with addresses or err.
type fakeBox struct {
	addresses []netip.Addr
	err       error
	asked     []string
}

func (b *fakeBox) LookupRemote(_ context.Context, name string) ([]netip.Addr, error) {
	b.asked = append(b.asked, name)
	return b.addresses, b.err
}

func TestVPNDNS(t *testing.T) {
	answering := &fakeBox{addresses: []netip.Addr{netip.MustParseAddr("192.0.2.9")}}
	result := VPNDNS(context.Background(), answering, "tcp://8.8.8.8", cfgWith())
	if !result.Answered() || result.Server != "tcp://8.8.8.8" || !slices.Equal(answering.asked, []string{"blocked.test"}) {
		t.Fatalf("result %+v, asked %v: want an answer for the blocked name", result, answering.asked)
	}
	for _, box := range []*fakeBox{{err: errors.New("i/o timeout")}, {}} {
		result := VPNDNS(context.Background(), box, "tcp://8.8.8.8", cfgWith())
		if !result.Failed() || result.Err == nil {
			t.Fatalf("result %+v, want no answer with its reason", result)
		}
	}
	off := VPNDNS(context.Background(), nil, "tcp://8.8.8.8", cfgWith())
	if !off.VPNOff || off.Failed() {
		t.Fatalf("result %+v, want vpn_off", off)
	}
	if RunningBox(nil) != nil {
		t.Fatal("a box without a context")
	}
	unnamed := VPNDNS(context.Background(), answering, "", checkconfig.Config{})
	if !errors.Is(unnamed.Err, ErrNoName) {
		t.Fatalf("result %+v, want no name", unnamed)
	}
}

func TestRunningBoxWithoutDNSRouter(t *testing.T) {
	_, err := RunningBox(context.Background()).LookupRemote(context.Background(), "blocked.test")
	if err == nil {
		t.Fatal("a lookup without a DNS router")
	}
}

func TestParseServer(t *testing.T) {
	for _, c := range []struct {
		entry string
		want  dnsServer
		ok    bool
	}{
		{"1.1.1.1", dnsServer{scheme: "udp", host: "1.1.1.1", port: 53}, true},
		{"1.1.1.1:5353", dnsServer{scheme: "udp", host: "1.1.1.1", port: 5353}, true},
		{"UDP://[2606:4700::1111]:54", dnsServer{scheme: "udp", host: "2606:4700::1111", port: 54}, true},
		{"2606:4700::1111", dnsServer{scheme: "udp", host: "2606:4700::1111", port: 53}, true},
		{"tcp://dns.example", dnsServer{scheme: "tcp", host: "dns.example", port: 53}, true},
		{"https://dns.example", dnsServer{scheme: "https", host: "dns.example", port: 443, path: "/dns-query"}, true},
		{"https://dns.example:8443/q", dnsServer{scheme: "https", host: "dns.example", port: 8443, path: "/q"}, true},
		// The path as the core asks it.
		{"https://dns.example/", dnsServer{scheme: "https", host: "dns.example", port: 443, path: "/"}, true},
		{"https://dns.example/q?ct=1", dnsServer{scheme: "https", host: "dns.example", port: 443, path: "/q?ct=1"}, true},
		{"https://[2001:db8::1]:8443", dnsServer{scheme: "https", host: "2001:db8::1", port: 8443, path: "/dns-query"}, true},
		{"localhost", dnsServer{scheme: "local"}, true},
		{"Local", dnsServer{scheme: "local"}, true},
		{"tls://1.1.1.1", dnsServer{}, false},
		{"quic://1.1.1.1", dnsServer{}, false},
		{"h3://1.1.1.1/dns-query", dnsServer{}, false},
		{"dhcp://auto", dnsServer{}, false},
		{"tcp://1.1.1.1/x", dnsServer{}, false},
		{"1.1.1.1:0", dnsServer{}, false},
		{"1.1.1.1:x", dnsServer{}, false},
		// What Configs::ParseDnsAddress refuses too.
		{"1.1.1.1:", dnsServer{}, false},
		{"udp://1.1.1.1:+53", dnsServer{}, false},
		{"1.1.1.1:000053", dnsServer{}, false},
		{"999.1.1.1", dnsServer{}, false},
		{"1.1.1", dnsServer{}, false},
		{"[1.1.1.1]:53", dnsServer{}, false},
		{"2606:4700::zzzz", dnsServer{}, false},
		{"a b", dnsServer{}, false},
		{"https://tok@evil.example", dnsServer{}, false},
		{"https://evil.example?x=1", dnsServer{}, false},
		{"tcp://-dns.example", dnsServer{}, false},
		// A host name in ASCII, as the core asks it.
		{"udp://пример.рф", dnsServer{scheme: "udp", host: "xn--e1afmkfd.xn--p1ai", port: 53}, true},
		{"udp://ПРИМЕР.РФ", dnsServer{scheme: "udp", host: "xn--e1afmkfd.xn--p1ai", port: 53}, true},
		{"tcp://пример。рф", dnsServer{scheme: "tcp", host: "xn--e1afmkfd.xn--p1ai", port: 53}, true},
		{"tcp://DNS.Example", dnsServer{scheme: "tcp", host: "DNS.Example", port: 53}, true},
		{"tcp://dns_1.example.", dnsServer{scheme: "tcp", host: "dns_1.example.", port: 53}, true},
		{"[::1", dnsServer{}, false},
		{"udp://", dnsServer{}, false},
	} {
		got, ok := parseServer(c.entry)
		if ok != c.ok || got != c.want {
			t.Errorf("parseServer(%q) = %+v, %v; want %+v, %v", c.entry, got, ok, c.want, c.ok)
		}
	}
}

func TestFirstEntry(t *testing.T) {
	for entry, want := range map[string]string{
		"":                     "",
		" , ;":                 "",
		"1.1.1.1":              "1.1.1.1",
		" ,8.8.8.8; 1.1.1.1":   "8.8.8.8",
		"\nhttps://a.test/q\n": "https://a.test/q",
	} {
		if got := firstEntry(entry); got != want {
			t.Errorf("firstEntry(%q) = %q, want %q", entry, got, want)
		}
	}
}
