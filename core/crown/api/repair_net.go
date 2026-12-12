package api

import (
	"context"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/prober"
	"ThroneCore/crown/repair/netcheck"
)

// repairNet measures what the core's checks of «Починка» need: the network checks of core/crown/repair/netcheck. It
// gives measurements, not statuses: repair_check.go makes the statuses of them. Tests replace it with a fake network.
var repairNet repairNetwork = netcheckNetwork{}

// repairNetwork is the side of netcheck the handlers use.
type repairNetwork interface {
	// Physical is the physical network now; nil when there is none.
	Physical() prober.Network
	// Internet asks every address of cfg through the physical network (netcheck.Internet).
	Internet(ctx context.Context, cfg checkconfig.Config) (repairInternet, error)
	// Clock reads the clock's offset through network (netcheck.Clock).
	Clock(ctx context.Context, network prober.Network, cfg checkconfig.Config) (repairClock, error)
	// DirectDNS looks a trusted name up with the direct DNS server of the settings through network, with a second look
	// at a quick failure (netcheck.DirectDNS, netcheck.SecondLook).
	DirectDNS(ctx context.Context, network prober.Network, server string, cfg checkconfig.Config) (repairDNS, error)
	// VPNDNS looks a blocked name up through the running core, with a second look at a quick failure (netcheck.VPNDNS).
	VPNDNS(ctx context.Context, server string, cfg checkconfig.Config) (repairDNS, error)
}

// repairInternet is what «Интернет без VPN» measured.
type repairInternet struct {
	// Network is the physical network the check ran on; nil when there was none.
	Network prober.Network
	Result  prober.Result
}

// repairClock is what «Время на устройстве» measured.
type repairClock struct {
	// Found: a time host told the time; false is «нет источника времени».
	Found bool
	// OffsetSeconds: the clock minus the host's time.
	OffsetSeconds int64
}

// repairDNS is what one DNS check measured.
type repairDNS struct {
	// Unsupported: the server's scheme is not one the check speaks; nothing was asked.
	Unsupported bool
	// VPNOff: no core runs to ask through.
	VPNOff   bool
	Answered bool
	// Note: why there was no answer, for the report.
	Note string
}

// dnsLooks is how many looks «DNS напрямую» and «DNS через VPN» take at a quick failure (DeviceRepairChecks.kt
// secondLook(step, tries = 2)).
const dnsLooks = 2

// netcheckNetwork is repairNetwork over netcheck. Its zero value is the real one: the physical network of netwatch past
// the running core's Tun, and the running core for «DNS через VPN». Tests set networks and box.
type netcheckNetwork struct {
	networks netcheck.Networks
	box      func() netcheck.Box
}

// runningCore is the running core's box context and its Tun's mark; nil and 0 while none runs.
func runningCore() (context.Context, uint32) {
	wiringAccess.Lock()
	defer wiringAccess.Unlock()
	return coreBox, coreMark
}

// physical is the physical network past the Tun of the core running at the moment of each ask: Internet asks again
// after a pause, and a core may start or stop in it.
func (n netcheckNetwork) physical() netcheck.Networks {
	if n.networks != nil {
		return n.networks
	}
	return func() (prober.Network, bool) {
		_, mark := runningCore()
		return netcheck.Physical(mark)()
	}
}

// runningBox is the core running at the moment of the call; nil while none runs.
func (n netcheckNetwork) runningBox() netcheck.Box {
	if n.box != nil {
		return n.box()
	}
	boxCtx, _ := runningCore()
	return netcheck.RunningBox(boxCtx)
}

func (n netcheckNetwork) Physical() prober.Network {
	network, ok := n.physical()()
	if !ok {
		return nil
	}
	return network
}

func (n netcheckNetwork) Internet(ctx context.Context, cfg checkconfig.Config) (repairInternet, error) {
	measured := netcheck.Internet(ctx, n.physical(), cfg)
	return repairInternet{Network: measured.Network, Result: measured.Result}, nil
}

func (netcheckNetwork) Clock(ctx context.Context, network prober.Network, cfg checkconfig.Config) (repairClock, error) {
	measured := netcheck.Clock(ctx, network, cfg)
	return repairClock{Found: measured.Found, OffsetSeconds: measured.OffsetSeconds}, nil
}

func (netcheckNetwork) DirectDNS(ctx context.Context, network prober.Network, server string, cfg checkconfig.Config) (repairDNS, error) {
	measured := netcheck.SecondLook(ctx, dnsLooks, netcheck.DNSResult.Failed, func(ctx context.Context) netcheck.DNSResult {
		return netcheck.DirectDNS(ctx, network, server, cfg)
	})
	return dnsOf(measured), nil
}

// VPNDNS asks the core running at each look: the second look is for a core that has just started or reloaded, and a
// reload replaces the box.
func (n netcheckNetwork) VPNDNS(ctx context.Context, server string, cfg checkconfig.Config) (repairDNS, error) {
	measured := netcheck.SecondLook(ctx, dnsLooks, netcheck.DNSResult.Failed, func(ctx context.Context) netcheck.DNSResult {
		return netcheck.VPNDNS(ctx, n.runningBox(), server, cfg)
	})
	return dnsOf(measured), nil
}

func dnsOf(measured netcheck.DNSResult) repairDNS {
	dns := repairDNS{Unsupported: measured.Unsupported, VPNOff: measured.VPNOff, Answered: measured.Answered()}
	if !dns.Answered && measured.Err != nil {
		dns.Note = measured.Err.Error()
	}
	return dns
}
