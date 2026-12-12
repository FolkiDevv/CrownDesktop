package regime

import "sync"

// Mode is the traffic mode (Режим трафика); a nil *Mode means no mode was chosen yet. Crown for Android also has
// «Только выбранные приложения», which the desktop does not (GLOSSARY, «Расхождения»).
type Mode string

const (
	ModeAuto      Mode = "auto"
	ModeSmart     Mode = "smart"
	ModeWhitelist Mode = "whitelist"
)

// Ticket identifies one check: its generation, the physical network it runs on, and the mode revision and the mode
// at its start.
type Ticket[N comparable] struct {
	Generation   int64
	Network      N
	ModeRevision int64
	Mode         *Mode
}

// Verdict is why a result is (not) applied, in the order the rules are checked.
type Verdict string

const (
	Accepted Verdict = "accepted"
	// Superseded: a newer check started (or the network was lost, or the watcher stopped) after this one.
	Superseded Verdict = "superseded"
	// OtherNetwork: the physical network is not the one the check ran on any more (the VPN network does not count).
	OtherNetwork Verdict = "other_network"
	// ModeChanged: the user changed the mode since the check started, or the mode is not the one it started in.
	ModeChanged Verdict = "mode_changed"
)

// Gate lets only the result of the latest check in the current physical network through (traffic-modes «Результат
// проверки относится только к своей сети», design.md D6). Every check gets a Ticket; a new check or a lost network
// makes all earlier tickets stale. N is the identity of a physical network. The zero Gate is ready to use and safe
// for concurrent use.
type Gate[N comparable] struct {
	mu         sync.Mutex
	generation int64
}

// Begin starts a check on network in mode (nil = none chosen: a configuration for whitelists before any mode was
// picked); every earlier ticket is stale from now on.
func (g *Gate[N]) Begin(network N, modeRevision int64, mode *Mode) Ticket[N] {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.generation++
	if mode != nil {
		// The ticket keeps the mode at the start, not the caller's variable, which may change later.
		started := *mode
		mode = &started
	}
	return Ticket[N]{Generation: g.generation, Network: network, ModeRevision: modeRevision, Mode: mode}
}

// Invalidate makes every ticket handed out so far stale (the network was lost, the watcher stopped).
func (g *Gate[N]) Invalidate() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.generation++
}

// IsLatest reports whether no check began and nothing was invalidated since ticket was handed out. A ticket that
// Begin did not hand out (generation 0) is never the latest.
func (g *Gate[N]) IsLatest(ticket Ticket[N]) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return ticket.Generation != 0 && ticket.Generation == g.generation
}

// Verdict says whether ticket's result may be applied now: it is the latest check, currentNetwork (the physical
// network now, nil = none) is the one it ran on, and mode (nil = never chosen) and modeRevision are still the ones
// the check started with. Only a result in «Авто» changes the routing; in another mode it is only stored, for the
// hint.
func (g *Gate[N]) Verdict(ticket Ticket[N], currentNetwork *N, mode *Mode, modeRevision int64) Verdict {
	switch {
	case !g.IsLatest(ticket):
		return Superseded
	case currentNetwork == nil || *currentNetwork != ticket.Network:
		return OtherNetwork
	case !sameMode(mode, ticket.Mode) || modeRevision != ticket.ModeRevision:
		return ModeChanged
	default:
		return Accepted
	}
}

func sameMode(a, b *Mode) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// Record is the stored result of the network checks: the Regime found in the physical Network, or nil while that
// network has not been checked yet. «Авто» only follows a result of the physical network it runs in now; until there
// is one it routes like «Умный».
type Record[N comparable] struct {
	Regime  *Regime
	Network N
}

// WhitelistsIn reports whether «Авто» routes with the whitelist rules in currentNetwork (the physical network now,
// nil = none).
func (r Record[N]) WhitelistsIn(currentNetwork *N) bool {
	return r.Regime != nil && *r.Regime == Whitelist && currentNetwork != nil && *currentNetwork == r.Network
}
