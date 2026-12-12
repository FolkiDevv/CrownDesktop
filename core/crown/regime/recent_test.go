package regime

import (
	"slices"
	"testing"
)

// Ports T/regime/RecentRegimesTest.kt of FolkiDevv/Crown. The entries live in memory for the life of the process, so
// the boot check and the damaged DataStore text of the Kotlin original have no counterpart here.

const recentNow int64 = 60 * 60_000

func findRegime(r *Recent[int64], network int64, nowMs int64) *Regime {
	if e := r.Find(network, nowMs); e != nil {
		return &e.Regime
	}
	return nil
}

func assertFound(t *testing.T, want *Regime, r *Recent[int64], network int64, nowMs int64) {
	t.Helper()
	if got := findRegime(r, network, nowMs); deref(got) != deref(want) {
		t.Errorf("Find(%d, %d) = %v, want %v", network, nowMs, deref(got), deref(want))
	}
}

func networks(r *Recent[int64]) []int64 {
	var out []int64
	for _, e := range r.Entries() {
		out = append(out, e.Network)
	}
	return out
}

func TestANetworkComingBackFindsItsVerdict(t *testing.T) {
	var r Recent[int64]
	r.Add(Whitelist, 10, recentNow-20_000)
	r.Add(Normal, 11, recentNow-10_000)
	assertFound(t, regimePtr(Whitelist), &r, 10, recentNow)
	assertFound(t, regimePtr(Normal), &r, 11, recentNow)
	assertFound(t, nil, &r, 12, recentNow)
}

func TestANewerVerdictReplacesTheOlderOneOfTheSameNetwork(t *testing.T) {
	var r Recent[int64]
	r.Add(Whitelist, 10, recentNow-20_000)
	r.Add(Normal, 10, recentNow-5_000)
	if got := len(r.Entries()); got != 1 {
		t.Errorf("%d entries, want 1", got)
	}
	assertFound(t, regimePtr(Normal), &r, 10, recentNow)
}

func TestOnlyTheLastFewNetworksAreKept(t *testing.T) {
	var r Recent[int64]
	for network := int64(1); network <= RecentSize+1; network++ {
		r.Add(Normal, network, recentNow-1_000)
	}
	assertFound(t, nil, &r, 1, recentNow)
	assertFound(t, regimePtr(Normal), &r, RecentSize+1, recentNow)
	if got := len(r.Entries()); got != RecentSize {
		t.Errorf("%d entries, want %d", got, RecentSize)
	}
	// Newest first.
	if got, want := networks(&r), []int64{5, 4, 3, 2}; !slices.Equal(got, want) {
		t.Errorf("networks %v, want %v", got, want)
	}
}

func TestAnOldVerdictDoesNotCount(t *testing.T) {
	var old, fresh Recent[int64]
	old.Add(Whitelist, 10, recentNow-RecentMaxAgeMs-1)
	assertFound(t, nil, &old, 10, recentNow)
	fresh.Add(Whitelist, 10, recentNow-RecentMaxAgeMs)
	assertFound(t, regimePtr(Whitelist), &fresh, 10, recentNow)
}

// The boot check of the Kotlin original is the process lifetime here; a verdict from the future still does not count.
func TestAVerdictFromTheFutureDoesNotCount(t *testing.T) {
	var r Recent[int64]
	r.Add(Whitelist, 10, recentNow+1)
	assertFound(t, nil, &r, 10, recentNow)
}

func TestNoInternetIsNotRemembered(t *testing.T) {
	var r Recent[int64]
	r.Add(Whitelist, 10, recentNow-1)
	r.Add(NoInternet, 11, recentNow-1)
	r.Add(Normal, 12, recentNow-1)
	if got, want := networks(&r), []int64{12, 10}; !slices.Equal(got, want) {
		t.Errorf("networks %v, want %v", got, want)
	}
	// No internet in a remembered network leaves its verdict as it was.
	r.Add(NoInternet, 10, recentNow)
	assertFound(t, regimePtr(Whitelist), &r, 10, recentNow)
	var empty Recent[int64]
	if got := empty.Entries(); len(got) != 0 {
		t.Errorf("an empty Recent has entries %v", got)
	}
}
