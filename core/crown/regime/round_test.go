package regime

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

// Ports T/regime/ProbeRoundTest.kt of FolkiDevv/Crown: the early exit of the watcher's check
// (stop-network-check-at-first-answer), with gated requests.

var (
	allowed = []string{"a0", "a1", "a2", "a3"}
	blocked = []string{"b0", "b1", "b2", "b3"}
)

const wait = 5 * time.Second

// requests answers each address when its gate gets an outcome; cancelled lists the requests whose context ended first.
type requests struct {
	t         *testing.T
	gates     map[string]chan ProbeOutcome
	received  chan int
	mu        sync.Mutex
	cancelled []string
}

type roundResult struct{ allowed, blocked []ProbeOutcome }

func newRequests(t *testing.T) *requests {
	r := &requests{t: t, gates: map[string]chan ProbeOutcome{}, received: make(chan int, 8)}
	for _, address := range append(slices.Clone(allowed), blocked...) {
		r.gates[address] = make(chan ProbeOutcome, 1)
	}
	return r
}

func (r *requests) request(ctx context.Context, address string) ProbeOutcome {
	select {
	case outcome := <-r.gates[address]:
		return outcome
	case <-ctx.Done():
		r.mu.Lock()
		r.cancelled = append(r.cancelled, address)
		r.mu.Unlock()
		// What a real request gives when it is torn down; RunRound must not keep it.
		return NetworkGone
	}
}

func (r *requests) run(stopAtNormal bool) <-chan roundResult {
	done := make(chan roundResult, 1)
	go func() {
		a, b := runRound(context.Background(), allowed, blocked, stopAtNormal, r.request, func(int) { r.received <- 0 })
		done <- roundResult{a, b}
	}()
	return done
}

func (r *requests) answer(address string, outcome ProbeOutcome) { r.gates[address] <- outcome }

// awaitReceived waits until the round took in n more outcomes, so later answers come after them.
func (r *requests) awaitReceived(n int) {
	r.t.Helper()
	for range n {
		select {
		case <-r.received:
		case <-time.After(wait):
			r.t.Fatal("the round did not take in an answer")
		}
	}
}

func (r *requests) cancelledSorted() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Sorted(slices.Values(r.cancelled))
}

func await(t *testing.T, done <-chan roundResult) roundResult {
	t.Helper()
	select {
	case result := <-done:
		return result
	case <-time.After(wait):
		t.Fatal("the round did not end")
		return roundResult{}
	}
}

func assertRunning(t *testing.T, done <-chan roundResult) {
	t.Helper()
	select {
	case result := <-done:
		t.Fatalf("the round ended early: %v", result)
	case <-time.After(20 * time.Millisecond):
	}
}

func assertOutcomes(t *testing.T, name string, want, got []ProbeOutcome) {
	t.Helper()
	if !slices.Equal(want, got) {
		t.Errorf("%s outcomes = %v, want %v", name, got, want)
	}
}

func without(addresses []string, drop ...string) []string {
	return slices.DeleteFunc(slices.Clone(addresses), func(a string) bool { return slices.Contains(drop, a) })
}

func TestTheFirstBlockedAnswerEndsTheCheckAsNormal(t *testing.T) {
	r := newRequests(t)
	done := r.run(true)
	r.answer("b1", Reachable)
	result := await(t, done)
	assertOutcomes(t, "allowed", repeat(Skipped, 4), result.allowed)
	assertOutcomes(t, "blocked", list(Skipped, Reachable, Skipped, Skipped), result.blocked)
	// Every other request was interrupted through its context before RunRound returned.
	if want := slices.Sorted(slices.Values(without(append(slices.Clone(allowed), blocked...), "b1"))); !slices.Equal(want, r.cancelledSorted()) {
		t.Errorf("cancelled = %v, want %v", r.cancelledSorted(), want)
	}
	assertRegime(t, Normal, result.allowed, result.blocked)
	if Inconclusive(result.allowed, result.blocked) {
		t.Error("the cancelled requests made the check inconclusive")
	}
}

func TestASlowAllowedAddressDoesNotHoldTheCheck(t *testing.T) {
	// Three allowed and one blocked address answer; the fourth allowed one would take its whole timeout.
	r := newRequests(t)
	done := r.run(true)
	for _, a := range without(allowed, "a3") {
		r.answer(a, Reachable)
	}
	r.awaitReceived(3)
	assertRunning(t, done)
	r.answer("b0", Reachable)
	result := await(t, done)
	assertOutcomes(t, "allowed", list(Reachable, Reachable, Reachable, Skipped), result.allowed)
	assertOutcomes(t, "blocked", list(Reachable, Skipped, Skipped, Skipped), result.blocked)
	if want := []string{"a3", "b1", "b2", "b3"}; !slices.Equal(want, r.cancelledSorted()) {
		t.Errorf("cancelled = %v, want %v", r.cancelledSorted(), want)
	}
	assertRegime(t, Normal, result.allowed, result.blocked)
	if Inconclusive(result.allowed, result.blocked) {
		t.Error("inconclusive")
	}
}

func TestThreeSlowBlockedAddressesDoNotHoldTheCheck(t *testing.T) {
	// Every allowed address answers, one blocked address answers fast and the other three would time out.
	r := newRequests(t)
	done := r.run(true)
	for _, a := range allowed {
		r.answer(a, Reachable)
	}
	r.awaitReceived(4)
	r.answer("b3", Reachable)
	result := await(t, done)
	assertOutcomes(t, "allowed", repeat(Reachable, 4), result.allowed)
	assertOutcomes(t, "blocked", list(Skipped, Skipped, Skipped, Reachable), result.blocked)
	if want := []string{"b0", "b1", "b2"}; !slices.Equal(want, r.cancelledSorted()) {
		t.Errorf("cancelled = %v, want %v", r.cancelledSorted(), want)
	}
	assertRegime(t, Normal, result.allowed, result.blocked)
	if Inconclusive(result.allowed, result.blocked) {
		t.Error("inconclusive")
	}
}

func TestAnswersBeforeTheExitStayAndANetworkLostBeforeItStillMakesTheCheckInconclusive(t *testing.T) {
	r := newRequests(t)
	done := r.run(true)
	r.answer("a0", Reachable)
	r.answer("b2", Unreachable)
	r.answer("a1", NetworkGone)
	r.awaitReceived(3)
	assertRunning(t, done)
	r.answer("b3", Reachable)
	result := await(t, done)
	assertOutcomes(t, "allowed", list(Reachable, NetworkGone, Skipped, Skipped), result.allowed)
	assertOutcomes(t, "blocked", list(Skipped, Skipped, Unreachable, Reachable), result.blocked)
	if want := []string{"a2", "a3", "b0", "b1"}; !slices.Equal(want, r.cancelledSorted()) {
		t.Errorf("cancelled = %v, want %v", r.cancelledSorted(), want)
	}
	assertRegime(t, Normal, result.allowed, result.blocked)
	if !Inconclusive(result.allowed, result.blocked) {
		t.Error("the network_gone received before the exit was lost")
	}
}

func TestAnAllowedAnswerDoesNotEndTheCheck(t *testing.T) {
	r := newRequests(t)
	done := r.run(true)
	for _, a := range allowed {
		r.answer(a, Reachable)
	}
	r.awaitReceived(4)
	assertRunning(t, done)
	for _, b := range blocked {
		r.answer(b, Timeout)
	}
	result := await(t, done)
	assertOutcomes(t, "allowed", repeat(Reachable, 4), result.allowed)
	assertOutcomes(t, "blocked", repeat(Timeout, 4), result.blocked)
	if c := r.cancelledSorted(); len(c) != 0 {
		t.Errorf("cancelled = %v", c)
	}
}

func TestWithoutABlockedAnswerTheWaitIsFullAndTheVerdictsDoNotChange(t *testing.T) {
	// Whitelists with an allowed address missing, and no internet: every request is awaited.
	for _, c := range []struct {
		first, last ProbeOutcome
		want        Regime
	}{
		{Reachable, Timeout, Whitelist},
		{Unreachable, Unreachable, NoInternet},
	} {
		r := newRequests(t)
		done := r.run(true)
		for _, a := range without(allowed, "a3") {
			r.answer(a, c.first)
		}
		for _, b := range blocked {
			r.answer(b, Unreachable)
		}
		r.awaitReceived(7)
		assertRunning(t, done)
		r.answer("a3", c.last)
		result := await(t, done)
		if slices.Contains(result.allowed, Skipped) || slices.Contains(result.blocked, Skipped) {
			t.Errorf("skipped outcomes: %v", result)
		}
		assertRegime(t, c.want, result.allowed, result.blocked)
		if Inconclusive(result.allowed, result.blocked) {
			t.Error("inconclusive")
		}
	}
}

func TestWithoutTheEarlyExitEveryRequestIsAwaited(t *testing.T) {
	// «Починка» counts the answers of all the addresses.
	r := newRequests(t)
	done := r.run(false)
	r.answer("b0", Reachable)
	r.awaitReceived(1)
	assertRunning(t, done)
	for _, address := range without(append(slices.Clone(allowed), blocked...), "b0") {
		r.answer(address, Timeout)
	}
	result := await(t, done)
	assertOutcomes(t, "allowed", repeat(Timeout, 4), result.allowed)
	assertOutcomes(t, "blocked", list(Reachable, Timeout, Timeout, Timeout), result.blocked)
	if c := r.cancelledSorted(); len(c) != 0 {
		t.Errorf("cancelled = %v", c)
	}
}

func TestASkippedRequestIsNeitherReachableNorALostNetwork(t *testing.T) {
	if Skipped.Reachable() {
		t.Error("skipped is reachable")
	}
	assertRegime(t, NoInternet, repeat(Skipped, 4), repeat(Skipped, 4))
	assertRegime(t, Whitelist, list(Reachable, Skipped), repeat(Skipped, 4))
	if Inconclusive(repeat(Skipped, 4), repeat(Skipped, 4)) {
		t.Error("skipped outcomes make the check inconclusive")
	}
}

// The public entry point, with real time instead of gates: the cancelled requests end through their context.
func TestRunRoundCancelsTheRequestsStillRunning(t *testing.T) {
	var interrupted sync.WaitGroup
	interrupted.Add(len(allowed) + len(blocked) - 1)
	start := time.Now()
	a, b := RunRound(context.Background(), allowed, blocked, true, func(ctx context.Context, address string) ProbeOutcome {
		if address == "b2" {
			return Reachable
		}
		select {
		case <-ctx.Done():
			interrupted.Done()
			return Timeout
		case <-time.After(wait):
			return Unreachable
		}
	})
	if elapsed := time.Since(start); elapsed >= wait {
		t.Errorf("the round waited %v for requests it no longer needed", elapsed)
	}
	interrupted.Wait() // returns at once: RunRound waited for every request
	assertOutcomes(t, "allowed", repeat(Skipped, 4), a)
	assertOutcomes(t, "blocked", list(Skipped, Skipped, Reachable, Skipped), b)
}

func TestEmptyRound(t *testing.T) {
	a, b := RunRound(context.Background(), nil, nil, true, func(context.Context, string) ProbeOutcome {
		t.Error("a request without addresses")
		return Reachable
	})
	if len(a) != 0 || len(b) != 0 {
		t.Errorf("outcomes of an empty round: %v %v", a, b)
	}
	assertRegime(t, NoInternet, a, b)
}
