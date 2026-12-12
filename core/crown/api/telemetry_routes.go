package api

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"

	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/prober"
	"ThroneCore/crown/telemetry/sender"

	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing/service"
)

func init() { sender.Std().SetRoutes(telemetryRoutes) }

// telemetryRoutes is how the next attempt of the telemetry sender reaches the backend (#100): through the running
// core's default outbound while Crown's VPN is on, else past the tunnel, bound to the physical network of netwatch;
// never bound while another VPN holds the device (FolkiDevv/Crown#75).
func telemetryRoutes() sender.Routes {
	wiringAccess.Lock()
	dial, box, mark := coreDialer, coreBox, coreMark
	wiringAccess.Unlock()
	current := netwatch.Current()
	routes := sender.Routes{NoNetwork: current.Handle == 0}
	if dial != nil {
		routes.Core = sender.Dial(dial)
	}
	if !routes.NoNetwork {
		routes.Direct = boundDial(prober.Physical(current.Handle, mark))
	}
	routes.ForeignVPN = foreignVPN(netwatch.TunnelsUp(), crownTun(box))
	return routes
}

// foreignVPN: a TUN or VPN interface is up that is not Crown's own.
func foreignVPN(tunnelsUp int, crownTun bool) bool {
	if crownTun {
		tunnelsUp--
	}
	return tunnelsUp > 0
}

// crownTun reports whether the running core, whose box context is box, has a Tun inbound.
func crownTun(box context.Context) bool {
	if box == nil {
		return false
	}
	inbounds := service.FromContext[adapter.InboundManager](box)
	if inbounds == nil {
		return false
	}
	for _, inbound := range inbounds.Inbounds() {
		if inbound.Type() == C.TypeTun {
			return true
		}
	}
	return false
}

// errNoAddress: the backend's name has no address on the physical network.
var errNoAddress = errors.New("no address")

// boundDial dials through network: the name looked up with its own DNS (then the whitelisted DNS of the check
// configuration), each address tried in turn on a socket bound to it.
func boundDial(network prober.Network) sender.Dial {
	return func(ctx context.Context, kind, address string) (net.Conn, error) {
		host, portText, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		port, err := strconv.ParseUint(portText, 10, 16)
		if err != nil {
			return nil, err
		}
		client := prober.NewClient(network, storedConfig(), nil)
		addrs, err := client.Lookup(ctx, host)
		client.Close()
		if err != nil {
			return nil, err
		}
		dialer := net.Dialer{Control: network.Control()}
		last := errNoAddress
		for _, addr := range addrs {
			conn, err := dialer.DialContext(ctx, kind, netip.AddrPortFrom(addr, uint16(port)).String())
			if err == nil {
				return conn, nil
			}
			last = err
			if ctx.Err() != nil {
				break
			}
		}
		return nil, last
	}
}

// CoreConfigs hands the configurations a Start was given to the telemetry sender: the support log is cleaned of the
// servers and secrets in them (#86). They stay after Stop and the next Start, since the log still holds those sessions.
func CoreConfigs(core, xray string, xrayFull []string) {
	sender.Std().SetConfigs(append([]string{core, xray}, xrayFull...))
}
