package sender

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// scheduled runs the schedule's loop in a synctest bubble with a fake attempt: each attempt takes the next report of
// script (the last one repeats) and is noted with its moment since the start.
type scheduled struct {
	t     *testing.T
	s     *Sender
	start time.Time

	access  sync.Mutex
	at      []time.Duration
	reasons []string
	script  []func() report
}

func newScheduled(t *testing.T, script ...func() report) (*scheduled, context.CancelFunc) {
	tm := newTelemetry(t, time.Now)
	s := New(tm, Options{})
	s.schedule.once.Do(func() {})
	setDevice(tm, ownURL)
	drainKicks(s)
	sc := &scheduled{t: t, s: s, start: time.Now(), script: script}
	ctx, cancel := context.WithCancel(context.Background())
	go s.loop(ctx, sc.attempt)
	return sc, cancel
}

func (sc *scheduled) attempt(_ context.Context, reason string) report {
	sc.access.Lock()
	sc.at = append(sc.at, time.Since(sc.start))
	sc.reasons = append(sc.reasons, reason)
	step := sc.script[0]
	if len(sc.script) > 1 {
		sc.script = sc.script[1:]
	}
	sc.access.Unlock()
	return step()
}

func (sc *scheduled) moments() []time.Duration {
	sc.access.Lock()
	defer sc.access.Unlock()
	return append([]time.Duration(nil), sc.at...)
}

func (sc *scheduled) lastReason() string {
	sc.access.Lock()
	defer sc.access.Unlock()
	if len(sc.reasons) == 0 {
		return ""
	}
	return sc.reasons[len(sc.reasons)-1]
}

func failed() report { return report{next: retry, outcome: OutcomeUnreachable} }
func sent() report   { return report{next: done, outcome: OutcomeDelivered} }

func minutes(list ...int) []time.Duration {
	out := make([]time.Duration, len(list))
	for i, m := range list {
		out[i] = time.Duration(m) * time.Minute
	}
	return out
}

// The first attempt a minute after the start; after failures single retries after 1, 2, 4, 8, 16 and 32 minutes, then
// the hour again, and a failed hourly attempt climbs no ladder; after a success the hour.
func TestTheLadder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sc, cancel := newScheduled(t, failed, failed, failed, failed, failed, failed, failed, failed, sent)
		defer cancel()
		time.Sleep(4*time.Hour + 5*time.Minute)
		// 1 → +1 2 → +2 4 → +4 8 → +8 16 → +16 32 → +32 64 → (6 retries done) +60 124, hourly failed → +60 184,
		// sent → +60 244.
		if got, want := sc.moments(), minutes(1, 2, 4, 8, 16, 32, 64, 124, 184, 244); !reflect.DeepEqual(got, want) {
			t.Fatalf("attempts at %v, want %v", got, want)
		}
		if sc.lastReason() != "periodic" {
			t.Fatal(sc.lastReason())
		}
	})
}

// A cause that is due (foreground, subscription) replaces a retry pause; 500 queued events never wake a failing server
// in one, and start an attempt at most once a minute otherwise.
func TestCausesAndTheRetryPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sc, cancel := newScheduled(t, failed, sent)
		defer cancel()
		time.Sleep(time.Minute + time.Second) // the first attempt failed: a retry pause of a minute runs
		sc.s.onQueued(QueueTrigger)
		synctest.Wait()
		if got := len(sc.moments()); got != 1 {
			t.Fatalf("the queue woke a retry pause: %d attempts", got)
		}
		if err := sc.s.Trigger(context.Background(), ReasonSubscription); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := sc.moments(); len(got) != 2 || got[1] != time.Minute+time.Second || sc.lastReason() != ReasonSubscription {
			t.Fatalf("attempts at %v (%s)", got, sc.lastReason())
		}
		// No retry pause now: the queue starts one, but not twice within a minute.
		sc.s.onQueued(QueueTrigger)
		synctest.Wait()
		sc.s.onQueued(QueueTrigger + 1)
		synctest.Wait()
		if got := len(sc.moments()); got != 3 || sc.lastReason() != "queue" {
			t.Fatalf("%d attempts (%s)", got, sc.lastReason())
		}
		time.Sleep(time.Minute + time.Second)
		sc.s.onQueued(QueueTrigger)
		synctest.Wait()
		if got := len(sc.moments()); got != 4 {
			t.Fatalf("%d attempts", got)
		}
		sc.s.onQueued(QueueTrigger - 1)
		synctest.Wait()
		if got := len(sc.moments()); got != 4 {
			t.Fatalf("499 events started an attempt: %d", got)
		}
	})
}

// No cause cuts a Retry-After pause short: the next attempt goes when it ends.
func TestRetryAfterHoldsOverCauses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ready := make(chan struct{})
		var s *Sender
		waitTen := func() report {
			<-ready
			s.access.Lock()
			s.st.NotBefore = time.Now().Add(10 * time.Minute).UnixMilli()
			s.access.Unlock()
			return report{next: done, outcome: OutcomeWaiting}
		}
		sc, cancel := newScheduled(t, waitTen, sent)
		s = sc.s
		close(ready)
		defer cancel()
		time.Sleep(2 * time.Minute)
		for _, reason := range []string{ReasonForeground, ReasonSubscription} {
			if err := s.Trigger(context.Background(), reason); err != nil {
				t.Fatal(err)
			}
		}
		s.onQueued(QueueTrigger)
		// The exit attempt does not go either (it would run the real attempt).
		if err := s.Trigger(context.Background(), ReasonExit); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if got := len(sc.moments()); got != 1 {
			t.Fatalf("a cause cut Retry-After short: %v", sc.moments())
		}
		time.Sleep(9*time.Minute + time.Second)
		if got, want := sc.moments(), minutes(1, 11); !reflect.DeepEqual(got, want) {
			t.Fatalf("attempts at %v, want %v", got, want)
		}
	})
}

// Foreground starts an attempt only over a minute after the last one.
func TestForegroundAtMostOnceAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ready := make(chan struct{})
		var s *Sender
		attempted := func() report {
			<-ready
			s.access.Lock()
			s.st.LastAttemptT = time.Now().UnixMilli()
			s.access.Unlock()
			return sent()
		}
		sc, cancel := newScheduled(t, attempted)
		s = sc.s
		close(ready)
		defer cancel()
		time.Sleep(time.Minute + 30*time.Second) // the first attempt went at 1 min
		s.Trigger(context.Background(), ReasonForeground)
		synctest.Wait()
		if got := len(sc.moments()); got != 1 {
			t.Fatalf("foreground within a minute: %d attempts", got)
		}
		time.Sleep(31 * time.Second)
		s.Trigger(context.Background(), ReasonForeground)
		synctest.Wait()
		if got := sc.moments(); len(got) != 2 || sc.lastReason() != ReasonForeground {
			t.Fatalf("attempts at %v", got)
		}
		if err := s.Trigger(context.Background(), "sometimes"); err != errReason {
			t.Fatal(err)
		}
	})
}

// Telemetry off without a farewell: no cause starts an attempt.
func TestCausesWhileOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sc, cancel := newScheduled(t, sent)
		defer cancel()
		setDevice(sc.s.t, foreignURL)
		synctest.Wait() // the farewell this started makes its attempt
		sc.s.endFarewell()
		before := len(sc.moments())
		sc.s.Trigger(context.Background(), ReasonSubscription)
		synctest.Wait() // the queue's cause is dropped while another one waits
		sc.s.onQueued(QueueTrigger)
		synctest.Wait()
		if got := len(sc.moments()); got != before {
			t.Fatalf("%d attempts", got)
		}
	})
}
