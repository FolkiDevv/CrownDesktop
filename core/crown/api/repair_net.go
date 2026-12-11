package api

import (
	"context"
	"errors"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/prober"
)

// repairNet measures what the core's checks of «Починка» need: the network checks of core/crown/repair/netcheck
// (FolkiDevv/CrownDesktop#87). It gives measurements, not statuses: repair_check.go makes the statuses of them. Tests
// replace it with a fake network.
var repairNet repairNetwork = pendingNetcheck{}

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

// errNetcheckPending answers every measurement until the network checks of #87 are in: the step is then
// skipped/error with this note.
var errNetcheckPending = errors.New("the network checks of «Починка» are not in this core yet (FolkiDevv/CrownDesktop#87)")

// pendingNetcheck stands in for netcheck until #87 is merged.
type pendingNetcheck struct{}

func (pendingNetcheck) Physical() prober.Network { return nil }

func (pendingNetcheck) Internet(context.Context, checkconfig.Config) (repairInternet, error) {
	return repairInternet{}, errNetcheckPending
}

func (pendingNetcheck) Clock(context.Context, prober.Network, checkconfig.Config) (repairClock, error) {
	return repairClock{}, errNetcheckPending
}

func (pendingNetcheck) DirectDNS(context.Context, prober.Network, string, checkconfig.Config) (repairDNS, error) {
	return repairDNS{}, errNetcheckPending
}

func (pendingNetcheck) VPNDNS(context.Context, string, checkconfig.Config) (repairDNS, error) {
	return repairDNS{}, errNetcheckPending
}
