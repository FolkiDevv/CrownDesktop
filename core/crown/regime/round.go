package regime

import (
	"context"
	"sync"
)

// RunRound runs the requests of one check at once and returns their outcomes in the order of the addresses.
//
// With stopAtNormal, the first blocked address that answers ends the check: the verdict is Normal whatever the others
// give, so the requests still running are cancelled through their context and recorded as Skipped. The outcomes
// received before stay, so a NetworkGone among them still makes the check inconclusive. Until a blocked address
// answers every request is awaited: whitelists and no internet need all of them, and so does a check that counts the
// answers («Починка», stopAtNormal false).
//
// RunRound returns once every request has returned, like the coroutine scope of the Kotlin original: request must
// give up when its context is done. Cancelling ctx cancels every request; their outcomes are kept as they come.
func RunRound(
	ctx context.Context,
	allowed, blocked []string,
	stopAtNormal bool,
	request func(context.Context, string) ProbeOutcome,
) (allowedOutcomes, blockedOutcomes []ProbeOutcome) {
	return runRound(ctx, allowed, blocked, stopAtNormal, request, nil)
}

// runRound is RunRound with received, a test hook called for every outcome the round takes in.
func runRound(
	ctx context.Context,
	allowed, blocked []string,
	stopAtNormal bool,
	request func(context.Context, string) ProbeOutcome,
	received func(index int),
) (allowedOutcomes, blockedOutcomes []ProbeOutcome) {
	addresses := make([]string, 0, len(allowed)+len(blocked))
	addresses = append(append(addresses, allowed...), blocked...)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	type answer struct {
		index   int
		outcome ProbeOutcome
	}
	answers := make(chan answer, len(addresses))
	var requests sync.WaitGroup
	for i, address := range addresses {
		requests.Go(func() { answers <- answer{i, request(ctx, address)} })
	}

	outcomes := make([]ProbeOutcome, len(addresses))
	for i := range outcomes {
		outcomes[i] = Skipped
	}
	for range addresses {
		a := <-answers
		outcomes[a.index] = a.outcome
		if received != nil {
			received(a.index)
		}
		if stopAtNormal && a.index >= len(allowed) && a.outcome.Reachable() {
			break
		}
	}
	// The answers of the cancelled requests are dropped: they were not awaited, so they stay Skipped.
	cancel()
	requests.Wait()
	return outcomes[:len(allowed):len(allowed)], outcomes[len(allowed):]
}
