package regime

// The hold after a physical network change (traffic-modes «Удержание правил после смены сети», «Моменты проверки
// белых списков»): the stored result stays in force until the new network has held HoldSettleMs and has a result of
// its own (a check's, or one remembered in Recent), at most HoldMaxMs from the first change away from the network in
// force; then the smart rules. A network that comes back while its own result is still in force changes nothing. The
// «Авто» watcher keeps the state and the timers; the decisions are here. Ports S/regime/RegimeHold.kt.

const (
	// HoldSettleMs is how long a new network must hold before its result (checked or remembered) changes the rules.
	HoldSettleMs int64 = 2_500
	// HoldMaxMs is the longest a result of another network stays in force after a change: one check of the new
	// network (its blocked addresses answer only by timeout) and a little more.
	HoldMaxMs int64 = 10_000
)

// Arrival is what a change to a new physical network (not the first of the run) does.
type Arrival string

const (
	// ArrivalNone: no hold, nothing stored or the stored result is of this very network. Checked as without a hold.
	ArrivalNone Arrival = "none"
	// ArrivalStart: a hold begins; the stored result of another network stays in force, the new network is checked.
	ArrivalStart Arrival = "start"
	// ArrivalContinue: a hold runs on; still not the network whose result is in force, the settle time starts again.
	ArrivalContinue Arrival = "continue"
	// ArrivalBack: back in the network whose result is in force, and this run found it: the hold ends, nothing
	// changes, no check.
	ArrivalBack Arrival = "back"
	// ArrivalBackCheck: back in the network whose result is in force, not found in this run yet: the hold ends, it is
	// checked.
	ArrivalBackCheck Arrival = "back_check"
)

// HoldArrival decides a change to network: held is the network the running hold keeps the result of (nil = no
// hold), stored the network of the stored result (nil = none stored), known what this run's checks found in network
// (nil = nothing yet). A hold whose network is not the stored one any more is over: a result of another network was
// stored while the change came in, and that one is in force.
func HoldArrival[N comparable](network N, held, stored *N, known *Regime) Arrival {
	var holding *N
	if held != nil && stored != nil && *held == *stored {
		holding = held
	}
	switch {
	case holding == nil && (stored == nil || *stored == network):
		return ArrivalNone
	case holding == nil:
		return ArrivalStart
	case network != *holding:
		return ArrivalContinue
	case known != nil && (*known == Normal || *known == Whitelist):
		return ArrivalBack
	default:
		return ArrivalBackCheck
	}
}

// HoldSettleWaitMs is how long a result of a network that arrived at arrivedMs still waits at nowMs during a hold.
func HoldSettleWaitMs(arrivedMs, nowMs int64) int64 {
	return max(arrivedMs+HoldSettleMs-nowMs, 0)
}

// HoldWhitelistRules reports whether «Авто» routes with the whitelist rules: during a hold (held) the stored result
// counts whatever network it is of; otherwise only in its own network, network (the physical network now, nil =
// none).
func HoldWhitelistRules[N comparable](stored *Record[N], held bool, network *N) bool {
	if stored == nil {
		return false
	}
	if held {
		return stored.Regime != nil && *stored.Regime == Whitelist
	}
	return stored.WhitelistsIn(network)
}
