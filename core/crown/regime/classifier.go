// Package regime is the base of the network verdict (Вердикт сети, traffic-modes «Определение белых списков в
// сети», design.md D6): the outcomes of the probes, the classifier, one round of probes and the gate that lets only
// the latest check of the current network through. It ports S/regime/{RegimeClassifier,ProbeGate,RegimeRecord}.kt
// of FolkiDevv/Crown; the probers and the «Авто» watcher are built on it.
//
// It also holds the watcher's pure decisions: the hold after a network change (hold.go), the verdicts of recent
// networks (recent.go), the checks again in the same network (recheck.go), the hints of the auto-selector (hint.go),
// the hint outside the whitelist zone (zone.go) and the «no internet» finding that rules a rebuild out (unusable.go).
// Time is always a parameter, in monotonic ms.
package regime

// Regime is what a network check found; its value is the key Crown keeps in DataStore.
type Regime string

const (
	// Normal: at least one address outside the whitelists answers.
	Normal Regime = "normal"
	// Whitelist: some whitelisted address answers and none of the others does.
	Whitelist Regime = "whitelist"
	// NoInternet: nothing answers. It says nothing about whitelists, so the traffic mode stays as it is.
	NoInternet Regime = "no_internet"
)

// ParseRegime returns the regime with the key, or nil for an unknown one.
func ParseRegime(key string) *Regime {
	for _, r := range []Regime{Normal, Whitelist, NoInternet} {
		if string(r) == key {
			return &r
		}
	}
	return nil
}

// ProbeOutcome is one request of a check. Only an answer counts: a timeout is as unreachable as a refused connection.
type ProbeOutcome string

const (
	// Reachable: any HTTP answer, whatever its status.
	Reachable   ProbeOutcome = "reachable"
	Unreachable ProbeOutcome = "unreachable"
	Timeout     ProbeOutcome = "timeout"
	// NetworkGone: the request failed because the network itself went away (see IsNetworkGone). It says nothing
	// about the address and makes the whole check inconclusive.
	NetworkGone ProbeOutcome = "network_gone"
	// Skipped: not awaited, because a blocked address had already answered and made the check Normal (RunRound).
	// Neither reachable nor a failure of the network.
	Skipped ProbeOutcome = "skipped"
)

// Reachable reports whether the address answered.
func (o ProbeOutcome) Reachable() bool { return o == Reachable }

// Classify gives the regime of a check over the allowed (whitelisted) and blocked addresses:
//   - at least one allowed address reachable and no blocked one: Whitelist;
//   - nothing reachable at all: NoInternet;
//   - otherwise Normal: a blocked address answered, or only blocked ones did.
func Classify(allowed, blocked []ProbeOutcome) Regime {
	allowedUp, blockedUp := countReachable(allowed), countReachable(blocked)
	switch {
	case allowedUp > 0 && blockedUp == 0:
		return Whitelist
	case allowedUp == 0 && blockedUp == 0:
		return NoInternet
	default:
		return Normal
	}
}

// Inconclusive reports whether a request failed because the network went away during the check. The other answers
// are partial then (two allowed addresses answering before the drop would read as whitelists), so the result is
// discarded and the network checked again.
func Inconclusive(allowed, blocked []ProbeOutcome) bool {
	for _, set := range [][]ProbeOutcome{allowed, blocked} {
		for _, o := range set {
			if o == NetworkGone {
				return true
			}
		}
	}
	return false
}

func countReachable(outcomes []ProbeOutcome) int {
	n := 0
	for _, o := range outcomes {
		if o.Reachable() {
			n++
		}
	}
	return n
}
