package experience

import "time"

// The numbers of the penalty. Estimate.lean states the same formula over the rationals and proves what the package
// comment promises of it; testdata/estimate.json are its values, which TestPenaltyMatchesLean compares with this file.
const (
	// HalfLife is how soon a record loses half its weight.
	HalfLife = 3 * 24 * time.Hour
	// forgiven stalls cost nothing: one is an accident, the next one within days is a habit.
	forgiven = 1.0
	// trustHours is how many hours of traffic halve what a stall costs: a server that froze twice in an hour is not the
	// one that froze twice in a week of work.
	trustHours = 4.0
	// cost is the latency one stall per hour is worth.
	cost = 400 * time.Millisecond
	// maxPenalty keeps a bad record from hiding a server for good.
	maxPenalty = 2 * time.Second
)

// rate is the stalls per hour to expect of a server with stalls in hours of traffic, the forgiven ones aside.
func rate(stalls, hours float64) float64 {
	return max(stalls-forgiven, 0) / (hours + trustHours)
}

// penalty is the latency the record is worth.
func penalty(stalls, hours float64) time.Duration {
	return time.Duration(min(rate(stalls, hours)*float64(cost), float64(maxPenalty)))
}
