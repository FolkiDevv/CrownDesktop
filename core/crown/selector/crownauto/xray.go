package crownauto

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// xrayBridges are the servers behind the loopback ports of the Xray instances that run beside the box, each as its hops
// from the server to the one the device itself connects to. sing-box sees such a server as a socks proxy on a port that
// changes with every build.
type xrayBridges map[netip.AddrPort][]hop

// xrayConfig is what of an Xray config tells where it leads. Xray reads the keys whatever their case, as encoding/json.
type xrayConfig struct {
	Inbounds []struct {
		Tag, Listen, Protocol string
		Port                  json.RawMessage
	}
	Outbounds []xrayOutbound
	Routing   struct{ Rules []json.RawMessage }
}

type xrayOutbound struct {
	Tag, Protocol string
	Settings      struct {
		xrayServer
		Vnext, Servers []xrayServer
		Peers          []struct{ Endpoint string }
	}
	ProxySettings  struct{ Tag string }
	StreamSettings struct {
		Network, Method, Security string
		TLSSettings               struct{ ServerName string }
		// Password is what Xray calls the public key now.
		RealitySettings     struct{ ServerName, PublicKey, Password string }
		WSSettings          xrayRoute
		HTTPUpgradeSettings xrayRoute
		XHTTPSettings       xrayRoute
		SplitHTTPSettings   xrayRoute
		GRPCSettings        struct{ ServiceName string }
		Sockopt             struct{ DialerProxy string }
	}
}

type xrayServer struct {
	Address string
	Port    uint16
}

type xrayRoute struct {
	Path, Host string
	Headers    map[string]string
}

func (r xrayRoute) list() []string {
	host := r.Host
	for name, value := range r.Headers {
		if host == "" && strings.EqualFold(name, "Host") {
			host = value
		}
	}
	return []string{r.Path, host}
}

// readXrayBridges reads the bridges of configs. A config it cannot follow has none: its servers stay without a name.
func readXrayBridges(configs []string) xrayBridges {
	bridges := xrayBridges{}
	for _, text := range configs {
		var config xrayConfig
		// A field of another type is left out and the rest is read: one odd outbound does not cost the others their names.
		var odd *json.UnmarshalTypeError
		if err := json.Unmarshal([]byte(text), &config); text == "" || err != nil && !errors.As(err, &odd) {
			continue
		}
		for _, in := range config.Inbounds {
			ip, err := netip.ParseAddr(in.Listen)
			port, portErr := strconv.ParseUint(strings.Trim(string(in.Port), `"`), 10, 16)
			if err != nil || portErr != nil || !ip.Unmap().IsLoopback() || !strings.EqualFold(in.Protocol, "socks") {
				continue
			}
			if hops := config.chain(config.exit(in.Tag)); len(hops) > 0 {
				bridges[netip.AddrPortFrom(ip.Unmap(), uint16(port))] = hops
			}
		}
	}
	return bridges
}

// exit is the index of the outbound that carries what comes in through the inbound tag, -1 when no single one does. A
// rule with conditions of its own (a full config sends some sites directly) says nothing about the rest of the traffic;
// what no rule takes goes to the first outbound.
func (c *xrayConfig) exit(inbound string) int {
	for _, raw := range c.Routing.Rules {
		var rule map[string]json.RawMessage
		if json.Unmarshal(raw, &rule) != nil {
			return -1
		}
		var target, balancer string
		conditions := false
		for key, value := range rule {
			switch strings.ToLower(key) {
			case "type", "ruletag", "domainmatcher":
			case "outboundtag":
				_ = json.Unmarshal(value, &target)
			case "balancertag":
				_ = json.Unmarshal(value, &balancer)
			case "inboundtag":
				tags := xrayList(value)
				conditions = conditions || len(tags) > 0 && !slices.Contains(tags, inbound)
			case "network":
				conditions = conditions || !slices.Contains(xrayList(value), "tcp")
			default:
				conditions = true
			}
		}
		if conditions {
			continue
		}
		if balancer != "" {
			return -1
		}
		return c.outbound(target)
	}
	if len(c.Outbounds) == 0 {
		return -1
	}
	return 0
}

func (c *xrayConfig) outbound(tag string) int {
	return slices.IndexFunc(c.Outbounds, func(o xrayOutbound) bool { return o.Tag == tag })
}

// xrayList is a list Xray takes as an array or as one string with commas.
func xrayList(raw json.RawMessage) []string {
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return nil
	}
	return strings.Split(text, ",")
}

// chain is the hops from the outbound at index on, nil when one of them is not a server that can be told again: a
// balancer's, a direct one, a bridge back into sing-box.
func (c *xrayConfig) chain(index int) []hop {
	var hops []hop
	for range maxHops {
		if index < 0 {
			return nil
		}
		o := &c.Outbounds[index]
		h := o.hop()
		if h.host == "" || h.local() {
			return nil
		}
		hops = append(hops, h)
		next := cmp.Or(o.StreamSettings.Sockopt.DialerProxy, o.ProxySettings.Tag)
		if next == "" {
			return hops
		}
		index = c.outbound(next)
	}
	return nil
}

// hop is o in the words hopOf has for a sing-box outbound, so a server has the same traits in both cores.
func (o *xrayOutbound) hop() hop {
	h := hop{kind: strings.ToLower(o.Protocol), security: "none", transport: "tcp"}
	server := o.Settings.xrayServer
	switch {
	case server.Address != "":
	case len(o.Settings.Vnext) > 0:
		server = o.Settings.Vnext[0]
	case len(o.Settings.Servers) > 0:
		server = o.Settings.Servers[0]
	case len(o.Settings.Peers) > 0:
		if i := strings.LastIndexByte(o.Settings.Peers[0].Endpoint, ':'); i > 0 {
			port, _ := strconv.ParseUint(o.Settings.Peers[0].Endpoint[i+1:], 10, 16)
			server = xrayServer{Address: strings.Trim(o.Settings.Peers[0].Endpoint[:i], "[]"), Port: uint16(port)}
		}
	}
	h.host, h.port = strings.ToLower(server.Address), server.Port
	stream := &o.StreamSettings
	switch security := strings.ToLower(stream.Security); security {
	case "tls":
		h.security, h.sni = security, strings.ToLower(stream.TLSSettings.ServerName)
	case "reality":
		h.security, h.sni = security, strings.ToLower(stream.RealitySettings.ServerName)
		h.route = cmp.Or(stream.RealitySettings.Password, stream.RealitySettings.PublicKey)
	}
	var route []string
	switch network := strings.ToLower(cmp.Or(stream.Method, stream.Network)); network {
	case "", "raw", "tcp":
	case "ws", "websocket":
		h.transport, route = "ws", stream.WSSettings.list()
	case "httpupgrade":
		h.transport, route = "httpupgrade", stream.HTTPUpgradeSettings.list()
	case "xhttp", "splithttp":
		h.transport, route = "xhttp", stream.XHTTPSettings.list()
		if route[0] == "" && route[1] == "" {
			route = stream.SplitHTTPSettings.list()
		}
	case "grpc":
		h.transport, route = "grpc", []string{stream.GRPCSettings.ServiceName}
	case "kcp", "mkcp", "hysteria":
		h.transport = "udp"
	default:
		h.transport = network
	}
	if route != nil {
		h.route += fmt.Sprintf(" %q", route)
	}
	if h.kind == "wireguard" || h.kind == "hysteria" {
		h.transport = "udp"
	}
	return h
}
