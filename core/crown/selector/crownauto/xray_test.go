package crownauto

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"ThroneCore/crown/selector/experience"

	"github.com/sagernet/sing-box/option"
)

const xraySecret = "11111111-2222-3333-4444-555555555555"

// bridgeTo is the socks outbound sing-box reaches an Xray inbound by.
func bridgeTo(tag string, port uint16) option.Outbound {
	o := &option.SOCKSOutboundOptions{Username: xraySecret, Password: xraySecret}
	o.Server, o.ServerPort = "127.0.0.1", port
	return option.Outbound{Type: "socks", Tag: tag, Options: o}
}

// xrayText is an Xray config as the clients build it: an inbound, a rule and an outbound per server.
func xrayText(inbounds map[uint16]string, outbounds ...string) string {
	var in, rules []string
	for port, tag := range inbounds {
		in = append(in, fmt.Sprintf(`{"tag":"%s-inbound","listen":"127.0.0.1","port":%d,"protocol":"socks","settings":{"auth":"password","accounts":[{"user":"u","pass":"%s"}]}}`, tag, port, xraySecret))
		rules = append(rules, fmt.Sprintf(`{"type":"field","inboundTag":["%s-inbound"],"outboundTag":"%s"}`, tag, tag))
	}
	return fmt.Sprintf(`{"inbounds":[%s],"outbounds":[%s],"routing":{"rules":[%s]}}`,
		strings.Join(in, ","), strings.Join(outbounds, ","), strings.Join(rules, ","))
}

func xrayReality(tag, host, extra string) string {
	return fmt.Sprintf(`{"tag":%q,"protocol":"vless","settings":{"address":%q,"port":443,"id":%q,"encryption":"none","flow":"xtls-rprx-vision"},
		"streamSettings":{"network":"raw","security":"reality","realitySettings":{"serverName":"a.example","publicKey":"public-%s","shortId":"ab"}%s}}`,
		tag, host, xraySecret, host, extra)
}

// A server Xray connects to is the same one after the ports changed, and the same as sing-box would call it.
func TestIdentifyBehindXray(t *testing.T) {
	name := func(port uint16, config string) identity {
		options := &option.Options{Outbounds: []option.Outbound{bridgeTo("pool-0-0", port)}}
		return identify(options, "pool-0-0", readXrayBridges([]string{"", config}))
	}
	a := name(40001, xrayText(map[uint16]string{40001: "x0", 40002: "x1"}, xrayReality("x0", "203.0.113.1", ""), xrayReality("x1", "203.0.113.2", "")))
	b := name(40002, xrayText(map[uint16]string{40001: "x0", 40002: "x1"}, xrayReality("x0", "203.0.113.1", ""), xrayReality("x1", "203.0.113.2", "")))
	again := name(51000, xrayText(map[uint16]string{51000: "other"}, xrayReality("other", "203.0.113.1", "")))
	if a.name == "" || b.name == "" || a.name == b.name {
		t.Fatalf("names %q and %q", a.name, b.name)
	}
	if again.name != a.name {
		t.Errorf("a new build renamed %q to %q", a.name, again.name)
	}
	inBox := identify(&option.Options{Outbounds: []option.Outbound{vless("a", "203.0.113.1", "id", "a.example", true)}}, "a", nil)
	if inBox.name != a.name || !slices.Equal(inBox.traits, a.traits) {
		t.Errorf("Xray %+v, sing-box %+v", a, inBox)
	}
	if text := a.name + strings.Join(a.traits, " "); strings.Contains(text, xraySecret) {
		t.Errorf("a secret in %q", text)
	}
}

func TestIdentifyXrayServers(t *testing.T) {
	seen := map[string]string{}
	for _, c := range []struct{ what, outbound, trait string }{
		{"vnext", `{"protocol":"vmess","settings":{"vnext":[{"address":"a.example","port":443,"users":[{"id":"x"}]}]},"streamSettings":{"network":"ws","security":"tls","tlsSettings":{"serverName":"cdn.example"},"wsSettings":{"path":"/de","headers":{"Host":"de.example"}}}}`, "transport ws"},
		{"another path", `{"protocol":"vmess","settings":{"vnext":[{"address":"a.example","port":443}]},"streamSettings":{"network":"ws","security":"tls","tlsSettings":{"serverName":"cdn.example"},"wsSettings":{"path":"/jp","headers":{"Host":"de.example"}}}}`, "sni cdn.example"},
		{"servers", `{"protocol":"trojan","settings":{"servers":[{"address":"b.example","port":443,"password":"x"}]},"streamSettings":{"network":"grpc","security":"tls","grpcSettings":{"serviceName":"s"}}}`, "protocol trojan"},
		{"xhttp", `{"protocol":"vless","settings":{"address":"c.example","port":443},"streamSettings":{"network":"xhttp","security":"tls","xhttpSettings":{"path":"/x","host":"c.example"}}}`, "transport xhttp"},
		{"splithttp", `{"protocol":"vless","settings":{"address":"c.example","port":443},"streamSettings":{"network":"splithttp","security":"tls","splithttpSettings":{"path":"/y"}}}`, "transport xhttp"},
		{"kcp", `{"protocol":"vless","settings":{"address":"d.example","port":443},"streamSettings":{"network":"mkcp"}}`, "carrier udp"},
		{"wireguard", `{"protocol":"wireguard","settings":{"address":["10.0.0.2/32"],"peers":[{"endpoint":"[2001:db8::1]:51820"}]}}`, "block 2001:db8::/32"},
	} {
		// The odd outbound beside it costs it nothing.
		text := `{"inbounds":[{"tag":"in","listen":"127.0.0.1","port":"40001","protocol":"socks"}],"outbounds":[` + c.outbound + `,{"tag":"odd","protocol":7,"settings":{"port":"x"}}]}`
		options := &option.Options{Outbounds: []option.Outbound{bridgeTo("s", 40001)}}
		s := identify(options, "s", readXrayBridges([]string{text}))
		if other, taken := seen[s.name]; taken || s.name == "" {
			t.Errorf("%s: the name %q, also of %q", c.what, s.name, other)
		}
		seen[s.name] = c.what
		if !slices.Contains(s.traits, c.trait) {
			t.Errorf("%s: no %q in %v", c.what, c.trait, s.traits)
		}
	}
}

func TestIdentifyXrayChains(t *testing.T) {
	through := func(tag string) string { return `,"sockopt":{"dialerProxy":"` + tag + `"}` }
	identified := func(outbounds ...string) identity {
		options := &option.Options{Outbounds: []option.Outbound{bridgeTo("s", 40001)}}
		return identify(options, "s", readXrayBridges([]string{xrayText(map[uint16]string{40001: "x0"}, outbounds...)}))
	}
	alone := identified(xrayReality("x0", "203.0.113.1", ""))
	chained := identified(xrayReality("x0", "203.0.113.1", through("x1")), xrayReality("x1", "198.51.100.7", ""))
	if chained.name == "" || chained.name == alone.name {
		t.Errorf("behind another server: %+v", chained)
	}
	// The provider sees the first hop only.
	if !slices.Contains(chained.traits, "host 198.51.100.7") || slices.Contains(chained.traits, "host 203.0.113.1") {
		t.Errorf("traits %v", chained.traits)
	}
	for what, s := range map[string]identity{
		"a loop":                 identified(xrayReality("x0", "203.0.113.1", through("x0"))),
		"an unknown next hop":    identified(xrayReality("x0", "203.0.113.1", through("gone"))),
		"a bridge back":          identified(xrayReality("x0", "203.0.113.1", through("x1")), `{"tag":"x1","protocol":"socks","settings":{"address":"127.0.0.1","port":40009}}`),
		"a direct exit":          identified(`{"tag":"x0","protocol":"freedom"}`),
		"a server not in Xray's": identified(xrayReality("elsewhere", "203.0.113.1", "")),
	} {
		if s.name != "" || !slices.Equal(s.traits, []string{"local"}) {
			t.Errorf("%s: %+v", what, s)
		}
	}

	// sing-box reaches this one through a server that Xray connects to.
	hidden := vless("hidden", "192.0.2.5", "id", "", false)
	hidden.Options.(*option.VLESSOutboundOptions).Detour = "s"
	options := &option.Options{Outbounds: []option.Outbound{hidden, bridgeTo("s", 40001)}}
	bridges := readXrayBridges([]string{xrayText(map[uint16]string{40001: "x0"}, xrayReality("x0", "203.0.113.1", ""))})
	if s := identify(options, "hidden", bridges); s.name == alone.name || !strings.Contains(s.name, alone.name) || !slices.Equal(s.traits, alone.traits) {
		t.Errorf("over an Xray server: %+v", s)
	}
}

// A full config of the user's routes some sites on its own: the server is where the rest goes.
func TestIdentifyXrayFullConfig(t *testing.T) {
	identified := func(rules string) string {
		text := `{"inbounds":[{"tag":"throne-bridge","listen":"127.0.0.1","port":40001,"protocol":"socks"}],"outbounds":[` +
			xrayReality("first", "203.0.113.1", "") + `,` + xrayReality("second", "203.0.113.2", "") + `,{"tag":"direct","protocol":"freedom"}],"routing":{"rules":[` + rules + `]}}`
		options := &option.Options{Outbounds: []option.Outbound{bridgeTo("s", 40001)}}
		return identify(options, "s", readXrayBridges([]string{text})).name
	}
	const direct = `{"type":"field","domain":["geosite:ru"],"outboundTag":"direct"},{"type":"field","network":"udp","port":"443","outboundTag":"direct"}`
	for _, c := range []struct{ what, rules, host string }{
		{"no rules", ``, "203.0.113.1"},
		{"only conditions", direct, "203.0.113.1"},
		{"everything to one", direct + `,{"type":"field","network":"tcp,udp","outboundTag":"second"}`, "203.0.113.2"},
		{"an inbound of its own", `{"type":"field","inboundTag":"throne-bridge","outboundTag":"second"}`, "203.0.113.2"},
		{"another inbound", `{"type":"field","inboundTag":["dns"],"outboundTag":"second"}`, "203.0.113.1"},
		{"a balancer", direct + `,{"type":"field","network":"tcp,udp","balancerTag":"all"}`, ""},
	} {
		if name := identified(c.rules); (name == "") != (c.host == "") || !strings.Contains(name, c.host) {
			t.Errorf("%s: %q", c.what, name)
		}
	}
}

func TestReadXrayBridgesOfNothing(t *testing.T) {
	for _, text := range []string{"", "{", "[]", "null", "{}", `{"inbounds":[{"listen":"127.0.0.1","port":1,"protocol":"socks"}]}`,
		`{"inbounds":[{"listen":"0.0.0.0","port":1,"protocol":"socks"}],"outbounds":[{"protocol":"vless","settings":{"address":"a.example","port":1}}]}`} {
		if bridges := readXrayBridges([]string{text}); len(bridges) != 0 {
			t.Errorf("%q: %v", text, bridges)
		}
	}
}

func TestLearnNamesXrayServers(t *testing.T) {
	config := xrayText(map[uint16]string{40001: "x0"}, xrayReality("x0", "203.0.113.1", ""))
	o := &Options{}
	o.Outbounds = []string{"s"}
	options := &option.Options{Outbounds: []option.Outbound{{Type: Type, Tag: "auto", Options: o}, bridgeTo("s", 40001)}}
	Learn(options, map[string]string{"auto": "auto"}, experience.New())
	if o.servers["s"].name != "" {
		t.Errorf("a name without the config: %+v", o.servers["s"])
	}
	Learn(options, map[string]string{"auto": "auto"}, experience.New(), config)
	if o.servers["s"].name == "" {
		t.Error("no name with the config")
	}
}
