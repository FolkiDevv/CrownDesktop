package regime

import "sync"

const (
	// RecentSize is how many networks Recent keeps.
	RecentSize = 4
	// RecentMaxAgeMs is how long a remembered verdict is taken without a check of its own.
	RecentMaxAgeMs int64 = 30 * 60_000
)

// RecentEntry is a verdict found in Network at AtMs (monotonic ms).
type RecentEntry[N comparable] struct {
	Regime  Regime
	Network N
	AtMs    int64
}

// Recent keeps the verdicts of the last few physical networks: a network the device comes back to gets its verdict at
// once and a check to confirm it (traffic-modes «Результат проверки относится только к своей сети»). Newest first, at
// most RecentSize networks. It ports S/regime/RecentRegimes.kt, but lives in memory: the core lives while the app
// runs, so the process lifetime takes the place of the boot check of the Kotlin original, and there is no string
// format. NoInternet says nothing about whitelists and is never remembered. The zero Recent is ready to use and safe
// for concurrent use.
type Recent[N comparable] struct {
	mu      sync.Mutex
	entries []RecentEntry[N]
}

// Add puts regime found in network at nowMs in front; an older entry of the same network goes. NoInternet changes
// nothing.
func (r *Recent[N]) Add(regime Regime, network N, nowMs int64) {
	if regime != Normal && regime != Whitelist {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entries := make([]RecentEntry[N], 0, RecentSize)
	entries = append(entries, RecentEntry[N]{Regime: regime, Network: network, AtMs: nowMs})
	for _, e := range r.entries {
		if len(entries) == RecentSize {
			break
		}
		if e.Network != network {
			entries = append(entries, e)
		}
	}
	r.entries = entries
}

// Find returns the verdict of network if it was found no more than RecentMaxAgeMs before nowMs (and not after it);
// nil otherwise.
func (r *Recent[N]) Find(network N, nowMs int64) *RecentEntry[N] {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.entries {
		if e.Network != network {
			continue
		}
		if e.AtMs <= nowMs && nowMs-e.AtMs <= RecentMaxAgeMs {
			return &e
		}
		return nil
	}
	return nil
}

// Entries returns a copy of the entries, newest first.
func (r *Recent[N]) Entries() []RecentEntry[N] {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]RecentEntry[N](nil), r.entries...)
}
