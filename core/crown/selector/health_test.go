package selector

import (
	"testing"
	"time"
)

// The table «Сервер» of ADR 0013, a test per transition.

var t0 = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func at(d time.Duration) time.Time { return t0.Add(d) }

func good(started time.Time) result {
	return result{good: true, latency: 80 * time.Millisecond, started: started}
}
func bad(started time.Time) result { return result{started: started} }

// serverIn builds a server in state: its results come at 5 s and 10 s, each started a second before.
func serverIn(t *testing.T, p *Params, state ServerState) *server {
	t.Helper()
	s := &server{tag: "s", changedAt: t0}
	var steps []result
	switch state {
	case Untested:
	case Working:
		steps = []result{good(at(time.Second))}
	case Doubtful:
		steps = []result{good(at(time.Second)), bad(at(2 * time.Second))}
	case Down:
		steps = []result{bad(at(time.Second))}
	case Recovering:
		steps = []result{bad(at(time.Second)), good(at(2 * time.Second))}
	}
	for i, r := range steps {
		now := at(time.Duration(i+1) * 5 * time.Second)
		r.started = now.Add(-time.Second)
		s.record(p, now, r)
	}
	if s.state != state {
		t.Fatalf("setup: state %s, want %s", s.state, state)
	}
	return s
}

func TestServerTransitions(t *testing.T) {
	p := DefaultParams()
	now := at(20 * time.Second)
	cases := []struct {
		name string
		from ServerState
		r    result
		want ServerState
	}{
		{"untested, good: works", Untested, good(now), Working},
		{"untested, bad: down", Untested, bad(now), Down},
		{"working, good: works", Working, good(now), Working},
		{"working, bad: doubtful", Working, bad(now), Doubtful},
		{"doubtful, good: works", Doubtful, good(now), Working},
		{"doubtful, bad: down", Doubtful, bad(now), Down},
		{"down, good: recovering", Down, good(now), Recovering},
		{"down, bad: down", Down, bad(now), Down},
		{"recovering, bad: down", Recovering, bad(now), Down},
		{"recovering, one more good before the hold: recovering", Recovering, good(now), Recovering},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := serverIn(t, &p, c.from)
			if from := s.record(&p, now, c.r); from != c.from || s.state != c.want {
				t.Errorf("%s + %v = %s, want %s", from, c.r.good, s.state, c.want)
			}
		})
	}
}

func TestRecoveringWorksAfterChecksInARowAndTheHold(t *testing.T) {
	p := DefaultParams()
	s := serverIn(t, &p, Recovering) // failed at 5 s, answered at 10 s: one good
	for i := 2; i <= p.RecoverChecks; i++ {
		s.record(&p, at(time.Duration(10+5*i)*time.Second), good(at(time.Duration(9+5*i)*time.Second)))
	}
	if s.state != Recovering {
		t.Fatalf("after %d good within the hold: %s, want recovering", p.RecoverChecks, s.state)
	}
	settled := at(5*time.Second + p.Settle)
	s.record(&p, settled, good(settled))
	if s.state != Working {
		t.Fatalf("after the hold: %s, want working", s.state)
	}
	if !s.failedAt.IsZero() || s.pause != 0 {
		t.Errorf("a working server keeps failedAt %v, pause %v", s.failedAt, s.pause)
	}
}

func TestRecoveringNeedsChecksInARowEvenAfterTheHold(t *testing.T) {
	p := DefaultParams()
	s := serverIn(t, &p, Recovering)
	late := at(time.Hour)
	s.record(&p, late, good(late)) // the second good in a row
	if s.state != Recovering {
		t.Fatalf("%d good results: %s, want recovering", s.streak, s.state)
	}
}

func TestDownPauseGrowsAndStartsOverWhenWorking(t *testing.T) {
	p := DefaultParams()
	s := serverIn(t, &p, Down)
	if s.pause != p.RetryPause {
		t.Fatalf("first pause %v, want %v", s.pause, p.RetryPause)
	}
	now := at(10 * time.Second)
	want := p.RetryPause
	for range 10 {
		now = now.Add(s.pause)
		s.record(&p, now, bad(now))
		want = min(2*want, p.RetryPauseMax)
		if s.pause != want || !s.retryAt.Equal(now.Add(want)) {
			t.Fatalf("pause %v retry %v, want %v", s.pause, s.retryAt.Sub(now), want)
		}
	}
	// Recovering and failing again: the pause goes on growing.
	s.pause = p.RetryPause
	now = now.Add(time.Minute)
	s.record(&p, now, good(now))
	s.record(&p, now.Add(time.Second), bad(now.Add(time.Second)))
	if s.state != Down || s.pause != 2*p.RetryPause {
		t.Errorf("recovering then bad: %s pause %v, want down %v", s.state, s.pause, 2*p.RetryPause)
	}
	// Working again: the next failure starts over.
	s = serverIn(t, &p, Recovering)
	for i := range p.RecoverChecks {
		now := at(time.Hour + time.Duration(i)*time.Second)
		s.record(&p, now, good(now))
	}
	if s.state != Working {
		t.Fatalf("not working: %s", s.state)
	}
	now = at(2 * time.Hour)
	s.record(&p, now, bad(now))
	s.record(&p, now.Add(time.Second), bad(now.Add(time.Second)))
	if s.pause != p.RetryPause {
		t.Errorf("pause after working again %v, want %v", s.pause, p.RetryPause)
	}
}

func TestBadResultStartedBeforeTheLastChangeIsIgnored(t *testing.T) {
	p := DefaultParams()
	s := serverIn(t, &p, Doubtful) // doubtful since 10 s
	s.record(&p, at(11*time.Second), bad(at(9*time.Second)))
	if s.state != Doubtful {
		t.Errorf("a dial started before the doubt confirmed the failure: %s", s.state)
	}
	s.record(&p, at(12*time.Second), bad(at(10*time.Second)))
	if s.state != Down {
		t.Errorf("a check started with the doubt: %s, want down", s.state)
	}
	pause := s.pause
	s.record(&p, at(13*time.Second), bad(at(11*time.Second)))
	if s.pause != pause {
		t.Errorf("a failure started before the last one grew the pause: %v, want %v", s.pause, pause)
	}
}

func TestGoodResultCountsWhenEverItStarted(t *testing.T) {
	p := DefaultParams()
	s := serverIn(t, &p, Down)
	s.record(&p, at(20*time.Second), good(at(time.Second)))
	if s.state != Recovering {
		t.Errorf("an answer is an answer: %s, want recovering", s.state)
	}
}

func TestLatencyIsSmoothedAndUntestedKeepsTheOneFromBefore(t *testing.T) {
	p := DefaultParams()
	s := &server{tag: "s", latency: 300 * time.Millisecond, changedAt: t0}
	s.record(&p, at(time.Second), result{good: true, latency: 100 * time.Millisecond, started: t0})
	if s.latency != 100*time.Millisecond {
		t.Errorf("the first check of the network: %v, want 100ms", s.latency)
	}
	s.record(&p, at(2*time.Second), result{good: true, latency: 500 * time.Millisecond, started: at(time.Second)})
	if s.latency != 200*time.Millisecond {
		t.Errorf("smoothed: %v, want 200ms", s.latency)
	}
	s.record(&p, at(3*time.Second), result{good: true, started: at(2 * time.Second)}) // traffic: no latency
	if s.latency != 200*time.Millisecond {
		t.Errorf("traffic changed the latency: %v", s.latency)
	}
	s.reset(at(4 * time.Second))
	if s.state != Untested || s.latency != 200*time.Millisecond || !s.lastGood.IsZero() {
		t.Errorf("reset: %s %v %v", s.state, s.latency, s.lastGood)
	}
}

func TestSteadyNeedsTheHoldAfterTheLastBadResult(t *testing.T) {
	p := DefaultParams()
	s := serverIn(t, &p, Working)
	if s.steady(&p, at(10*time.Second)) {
		t.Error("one good result is steady")
	}
	for i := 2; i <= p.RecoverChecks; i++ {
		now := at(time.Duration(5+5*i) * time.Second)
		s.record(&p, now, good(now))
	}
	if !s.steady(&p, at(30*time.Second)) {
		t.Errorf("%d good results in a row and no failure are not steady", p.RecoverChecks)
	}
	s = serverIn(t, &p, Doubtful)
	for i := range p.RecoverChecks {
		now := at(time.Duration(15+i) * time.Second)
		s.record(&p, now, good(now))
	}
	if s.state != Working || s.steady(&p, at(20*time.Second)) {
		t.Errorf("doubtful then good: %s, steady within the hold", s.state)
	}
	if !s.steady(&p, at(10*time.Second+p.Settle)) {
		t.Error("not steady after the hold")
	}
}

func TestGoodResultEndsTheTakeBack(t *testing.T) {
	p := DefaultParams()
	s := serverIn(t, &p, Down)
	s.remember(at(20*time.Second), p.LossWindow)
	s.record(&p, at(20*time.Second), bad(at(20*time.Second)))
	s.record(&p, at(21*time.Second), good(at(21*time.Second)))
	if s.takeBack(at(22*time.Second), p.LossWindow) || s.state != Recovering {
		t.Errorf("the loss took back a failure the server answered after: %s", s.state)
	}
}

func TestTheFirstLatencyOfTheNetworkReplacesTheOneFromBefore(t *testing.T) {
	p := DefaultParams()
	s := &server{tag: "s", latency: 500 * time.Millisecond, changedAt: t0}
	s.record(&p, at(time.Second), result{good: true, started: t0}) // traffic first: no latency
	if s.state != Working || s.latency != 500*time.Millisecond {
		t.Fatalf("after traffic: %s %v", s.state, s.latency)
	}
	s.record(&p, at(2*time.Second), result{good: true, latency: 50 * time.Millisecond, started: at(time.Second)})
	if s.latency != 50*time.Millisecond {
		t.Errorf("the first check of the network: %v, want 50ms", s.latency)
	}
}
