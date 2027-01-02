package game

// Ranking belongs to a single active telemetry consent. The client owns the
// lock and consent context and discards this value when it revokes consent.
// A read or rename has score zero. Neither may replace a waiting result.
type Ranking struct {
	busy    bool
	pending int32
}

// Begin reports whether to issue the request now. A slow request can span
// multiple completed runs. Only their highest score can change the ranking.
func (r *Ranking) Begin(score int32) bool {
	if r.busy {
		r.pending = max(r.pending, score)
		return false
	}
	r.busy = true
	return true
}

// Complete returns the next score to submit, or zero to display the reply.
// The caller rechecks consent before starting any follow-up request.
func (r *Ranking) Complete() int32 {
	next := r.pending
	*r = Ranking{}
	return next
}
