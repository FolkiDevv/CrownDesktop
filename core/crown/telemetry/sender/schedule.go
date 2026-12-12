package sender

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"
)

// The schedule in place of WorkManager (telemetry D6, TelemetryWork.kt and SendPolicy.kt of FolkiDevv/Crown): an attempt
// every hour while the core runs; after a failed one other than the hourly one, single retries after 1, 2, 4, 8, 16 and 32 minutes, then hourly
// again; and attempts for causes. No cause cuts a Retry-After pause short.

const (
	// Period is the pause between the regular attempts.
	Period = time.Hour
	// FirstDelay is the first attempt after the sender starts: the desktop core lives as long as the client, often
	// less than an hour, so the first one does not wait for the whole period.
	FirstDelay = time.Minute
	// MaxRetries is the steps of the ladder 1, 2, 4, 8, 16, 32 minutes.
	MaxRetries = 6
	// QueueTrigger: this many queued events start an attempt (at most once a minute, never in a retry pause).
	QueueTrigger = 500
	// ExitTimeout bounds the attempt of a client that closes.
	ExitTimeout = 5 * time.Second
)

// The trigger reasons of CrownTelemetryTrigger.
const (
	ReasonForeground   = "foreground"
	ReasonSubscription = "subscription"
	ReasonExit         = "exit"
)

// kickKind is what a cause may do to the schedule (SendTrigger of Kotlin).
type kickKind int

const (
	// kickQueue: 500 events queued. Never in a retry pause: a failing server is not woken every minute.
	kickQueue kickKind = iota
	// kickDue: an attempt is due now (foreground, an own subscription, a log to send): it replaces a retry pause.
	kickDue
	// kickRestart: the farewell starts; as kickDue, after the attempt running.
	kickRestart
)

type kick struct {
	kind   kickKind
	reason string
}

type schedule struct {
	once  sync.Once
	kicks chan kick

	access sync.Mutex
	// retries is the step of the ladder: 0 while no retry pause runs.
	retries int
	// lastQueueKick: the last trigger of 500 events taken.
	lastQueueKick time.Time
}

func (sc *schedule) init() { sc.kicks = make(chan kick, 8) }

// kick hands a cause to the schedule without waiting; a full channel drops it (a burst of causes needs one attempt).
// A queue cause waits only alone, so a burst of events never fills the channel ahead of a due cause.
func (sc *schedule) kick(kind kickKind, reason string) {
	if kind == kickQueue && len(sc.kicks) > 0 {
		return
	}
	select {
	case sc.kicks <- kick{kind, reason}:
	default:
	}
}

// Start starts the schedule once: the core calls it with the client's first SetDevice.
func (s *Sender) Start() {
	s.schedule.once.Do(func() { go s.loop(context.Background(), s.attempt) })
}

// loop runs the attempts, one at a time, until ctx ends.
func (s *Sender) loop(ctx context.Context, attempt func(context.Context, string) report) {
	timer := time.NewTimer(FirstDelay)
	defer timer.Stop()
	first := true
	for {
		var reason string
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			reason = s.timerReason(first)
		case k := <-s.schedule.kicks:
			if !s.admit(k) {
				continue
			}
			reason = k.reason
		}
		// Only the attempt that comes first stands for the one-time run of «telemetry on».
		first = false
		r := attempt(ctx, reason)
		timer.Reset(s.delayAfter(r, reason == reasonPeriodic))
	}
}

// reasonPeriodic is the hourly attempt; reasonStart the first one after the sender starts, which stands for the
// one-time run of Kotlin's «telemetry on» and so may start the ladder.
const (
	reasonPeriodic = "periodic"
	reasonStart    = "start"
)

func (s *Sender) timerReason(first bool) string {
	s.schedule.access.Lock()
	defer s.schedule.access.Unlock()
	if s.schedule.retries > 0 {
		return "retry " + strconv.Itoa(s.schedule.retries)
	}
	if first {
		return reasonStart
	}
	return reasonPeriodic
}

// admit decides whether a cause starts an attempt now.
func (s *Sender) admit(k kick) bool {
	now := s.now()
	if s.mustWait(now) || !s.t.Enabled() && !s.farewellPending() {
		return false
	}
	sc := &s.schedule
	sc.access.Lock()
	defer sc.access.Unlock()
	if k.kind == kickQueue {
		if sc.retries > 0 || !sc.lastQueueKick.IsZero() && now.Sub(sc.lastQueueKick) < time.Minute && !now.Before(sc.lastQueueKick) {
			return false
		}
		sc.lastQueueKick = now
		return true
	}
	// A cause that is due replaces the retry pause: its own ladder starts if it fails.
	sc.retries = 0
	return true
}

// delayAfter is the pause before the next timed attempt. A failed hourly attempt starts no ladder: as Kotlin's
// periodic job (TelemetryWork.kt), it waits for the next hour.
func (s *Sender) delayAfter(r report, periodic bool) time.Duration {
	sc := &s.schedule
	sc.access.Lock()
	defer sc.access.Unlock()
	if r.next == retry && !periodic && sc.retries < MaxRetries {
		d := time.Minute << sc.retries
		sc.retries++
		return d
	}
	sc.retries = 0
	now := s.now()
	if until := s.notBefore(now); !until.IsZero() {
		return min(until.Sub(now), Period)
	}
	return Period
}

// onQueued is the queue hook: 500 events start an attempt.
func (s *Sender) onQueued(pending int) {
	if pending >= QueueTrigger {
		s.schedule.kick(kickQueue, "queue")
	}
}

var errReason = errors.New("telemetry: unknown trigger reason")

// Trigger answers CrownTelemetryTrigger: foreground (not within a minute of the last attempt), subscription, or exit
// (a short attempt now, at most ExitTimeout, answered when it ends).
func (s *Sender) Trigger(ctx context.Context, reason string) error {
	switch reason {
	case ReasonForeground:
		if !s.foregroundDue(s.now()) {
			return nil
		}
		s.Start()
		s.schedule.kick(kickDue, reason)
	case ReasonSubscription:
		s.Start()
		s.schedule.kick(kickDue, reason)
	case ReasonExit:
		if s.mustWait(s.now()) || !s.t.Enabled() && !s.farewellPending() {
			return nil
		}
		ctx, cancel := context.WithTimeout(ctx, ExitTimeout)
		defer cancel()
		s.attempt(ctx, reason)
	default:
		return errReason
	}
	return nil
}

// foregroundDue: no attempt within ForegroundGap of now (a clock that went back counts as long ago).
func (s *Sender) foregroundDue(now time.Time) bool {
	s.access.Lock()
	last := s.st.LastAttemptT
	s.access.Unlock()
	n := now.UnixMilli()
	return last == 0 || n-last > ForegroundGap.Milliseconds() || n < last
}
