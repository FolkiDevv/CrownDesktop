package connection

import "time"

// ResetForTest forgets the tracker's attempt, session and measurements and sets how long a stopped session waits for
// its restart, for the tests of other packages.
func (t *Tracker) ResetForTest(grace time.Duration) {
	t.access.Lock()
	defer t.access.Unlock()
	if s := t.session; s != nil {
		stopTimer(s.firstOK)
		stopTimer(s.end)
		if s.stopPoll != nil {
			s.stopPoll()
		}
	}
	t.attempt, t.session, t.latency, t.grace = nil, nil, LatencyStore{}, grace
}
