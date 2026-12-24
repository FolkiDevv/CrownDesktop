package crownauto

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"ThroneCore/crown/selector/experience"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
)

// identity is what is known of a server besides how it answers.
type identity struct {
	// name is what stays the same about it when the client builds the config again: where it is and how it is spoken to,
	// "" when that changes with every build. No tag, user, password or private key of it is in the name, and package
	// experience keeps only a hash.
	name string
	// traits are what it shares with others, of the hop the device itself connects to: the one a provider sees.
	traits []string
}

// Learn makes the crown-auto-selectors of options with the tags of names learn (ADR 0014): they come back to a network
// with what memory has of it and add to it, and a search checks servers unlike the ones that failed too. Without it they
// know only the present. The values of names tell the selectors apart in the memory: a tag does not, the client gives
// the same one to whatever selector it runs. xrayConfigs are the configs of the Xray instances that run beside the box:
// with them a server Xray connects to is told again too, without them it is only a loopback port that changes.
func Learn(options *option.Options, names map[string]string, memory *experience.Memory, xrayConfigs ...string) {
	servers := map[string]identity{}
	bridges := readXrayBridges(xrayConfigs)
	var own []*Options
	for i := range options.Outbounds {
		o, ok := options.Outbounds[i].Options.(*Options)
		name, learns := names[options.Outbounds[i].Tag]
		if !ok || !learns {
			continue
		}
		o.name = name
		own = append(own, o)
		for _, tag := range o.Outbounds {
			if _, known := servers[tag]; !known {
				servers[tag] = identify(options, tag, bridges)
			}
		}
	}
	// A trait of one server alone tells nothing of any other.
	holders := map[string]int{}
	for _, s := range servers {
		for _, trait := range s.traits {
			holders[trait]++
		}
	}
	for tag, s := range servers {
		s.traits = slices.DeleteFunc(s.traits, func(trait string) bool { return holders[trait] < 2 })
		servers[tag] = s
	}
	for _, o := range own {
		o.memory, o.servers = memory, servers
	}
}

// maxHops is the longest chain of detours identify follows.
const maxHops = 8

// identify is the identity of the server tag. One behind a local helper that is not in bridges has no name.
func identify(options *option.Options, tag string, bridges xrayBridges) identity {
	var hops []string
	var traits []string
	for range maxHops {
		kind, opts := find(options, tag)
		if opts == nil {
			return identity{}
		}
		h := hopOf(kind, opts)
		if h.local() {
			behind := bridges[h.endpoint()]
			if len(behind) == 0 {
				return identity{traits: []string{"local"}}
			}
			// Xray connects to the server by itself, so nothing of sing-box comes after it.
			for _, b := range behind {
				hops = append(hops, b.name())
			}
			return identity{name: strings.Join(hops, " "), traits: behind[len(behind)-1].traits()}
		}
		if h.host == "" {
			return identity{traits: h.traits()}
		}
		hops = append(hops, h.name())
		traits = h.traits()
		tag = ""
		if dialer, ok := opts.(option.DialerOptionsWrapper); ok {
			tag = dialer.TakeDialerOptions().Detour
		}
		if tag == "" {
			return identity{name: strings.Join(hops, " "), traits: traits}
		}
	}
	return identity{}
}

func find(options *option.Options, tag string) (kind string, opts any) {
	for i := range options.Outbounds {
		if options.Outbounds[i].Tag == tag {
			return options.Outbounds[i].Type, options.Outbounds[i].Options
		}
	}
	for i := range options.Endpoints {
		if options.Endpoints[i].Tag == tag {
			return options.Endpoints[i].Type, options.Endpoints[i].Options
		}
	}
	return "", nil
}

// hop is one server of a chain as the network sees it.
type hop struct {
	kind, host               string
	port                     uint16
	security, transport, sni string
	// route is what tells servers behind one address apart: the path, the Host header or the service of the transport, the
	// public key of Reality. Not the other headers: they may carry a password.
	route string
}

func hopOf(kind string, opts any) hop {
	h := hop{kind: kind, security: "none", transport: "tcp"}
	if server, ok := opts.(option.ServerOptionsWrapper); ok {
		s := server.TakeServerOptions()
		h.host, h.port = strings.ToLower(s.Server), s.ServerPort
	}
	if tls, ok := opts.(option.OutboundTLSOptionsWrapper); ok {
		if t := tls.TakeOutboundTLSOptions(); t != nil && t.Enabled {
			h.security, h.sni = "tls", strings.ToLower(t.ServerName)
			if t.Reality != nil && t.Reality.Enabled {
				h.security, h.route = "reality", t.Reality.PublicKey
			}
		}
	}
	var transport *option.V2RayTransportOptions
	switch o := opts.(type) {
	case *option.VLESSOutboundOptions:
		transport = o.Transport
	case *option.VMessOutboundOptions:
		transport = o.Transport
	case *option.TrojanOutboundOptions:
		transport = o.Transport
	case *option.WireGuardEndpointOptions:
		if len(o.Peers) > 0 {
			h.host, h.port = strings.ToLower(o.Peers[0].Address), o.Peers[0].Port
		}
	}
	if transport != nil && transport.Type != "" {
		h.transport = transport.Type
		var route []string
		switch t := transport; t.Type {
		case C.V2RayTransportTypeHTTP:
			route = append([]string{t.HTTPOptions.Path}, t.HTTPOptions.Host...)
		case C.V2RayTransportTypeWebsocket:
			route = []string{t.WebsocketOptions.Path, t.WebsocketOptions.Headers.Build().Get("Host")}
		case C.V2RayTransportTypeHTTPUpgrade:
			route = []string{t.HTTPUpgradeOptions.Path, t.HTTPUpgradeOptions.Host}
		case C.V2RayTransportTypeGRPC:
			route = []string{t.GRPCOptions.ServiceName}
		}
		h.route += fmt.Sprintf(" %q", route)
	}
	switch kind {
	case C.TypeHysteria, C.TypeHysteria2, C.TypeTUIC, C.TypeWireGuard:
		h.transport = "udp"
	}
	return h
}

func (h hop) name() string {
	return fmt.Sprintf("%q", []string{h.kind, h.host, fmt.Sprint(h.port), h.security, h.transport, h.sni, h.route})
}

func (h hop) local() bool {
	addr, err := netip.ParseAddr(h.host)
	return h.host == "localhost" || (err == nil && addr.Unmap().IsLoopback())
}

// endpoint is where h is, the zero one when it has a domain.
func (h hop) endpoint() netip.AddrPort {
	addr, _ := netip.ParseAddr(h.host)
	return netip.AddrPortFrom(addr.Unmap(), h.port)
}

func (h hop) traits() []string {
	carrier := "tcp"
	if h.transport == "udp" || h.transport == C.V2RayTransportTypeQUIC {
		carrier = "udp"
	}
	list := []string{"protocol " + h.kind, "security " + h.security, "transport " + h.transport, "carrier " + carrier}
	if h.host != "" {
		list = append(list, "host "+h.host)
	}
	if h.sni != "" {
		list = append(list, "sni "+h.sni)
	}
	if addr, err := netip.ParseAddr(h.host); err == nil {
		bits := 16
		if addr = addr.Unmap(); addr.Is6() {
			bits = 32
		}
		if block, err := addr.Prefix(bits); err == nil {
			list = append(list, "block "+block.String())
		}
	}
	return list
}
