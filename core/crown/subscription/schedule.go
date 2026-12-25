package subscription

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	// DefaultInterval is used when neither the user nor the provider sets one.
	DefaultInterval = 12 * time.Hour
	// RetryAfter is the wait after a failed attempt, never longer than the group's interval.
	RetryAfter = 30 * time.Minute
)

// Interval is a group's update interval: the user's, else the provider's profile-update-interval, else def.
func Interval(g Group, def time.Duration) time.Duration {
	switch {
	case g.IntervalHours > 0:
		return time.Duration(g.IntervalHours) * time.Hour
	case g.Info.IntervalHours > 0:
		return time.Duration(g.Info.IntervalHours) * time.Hour
	case def > 0:
		return def
	}
	return DefaultInterval
}

// NextUpdate is when a group is due: right away if it was never fetched, after RetryAfter if the last attempt failed,
// else one interval after the last applied update.
func NextUpdate(g Group, def time.Duration) time.Time {
	interval := Interval(g, def)
	if !g.TriedAt.IsZero() && g.TriedAt.After(g.UpdatedAt) {
		return g.TriedAt.Add(min(RetryAfter, interval))
	}
	if g.UpdatedAt.IsZero() {
		return time.Time{}
	}
	return g.UpdatedAt.Add(interval)
}

// Due lists the groups due at now, the most overdue first.
func Due(groups []Group, now time.Time, def time.Duration) []int64 {
	type due struct {
		id int64
		at time.Time
	}
	var list []due
	for _, g := range groups {
		if g.Own {
			continue
		}
		if at := NextUpdate(g, def); !at.After(now) {
			list = append(list, due{g.ID, at})
		}
	}
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].at.Before(list[j-1].at); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	ids := make([]int64, len(list))
	for i, d := range list {
		ids[i] = d.id
	}
	return ids
}

// Scheduler runs background updates: it sleeps until the next group is due, updates the due groups one by one, and
// wakes early on Kick (a group added, an interval changed, the network back).
type Scheduler struct {
	Updater *Updater
	// Default is the interval when neither the user nor the provider sets one; 0: DefaultInterval.
	Default time.Duration
	// Allowed says whether a background request may go out now (false during a connection change, under Kill Switch
	// without the tunnel). nil: always.
	Allowed func() bool
	// OnReport receives each update's report.
	OnReport func(Report)
	Now      func() time.Time
	// After is time.After; tests replace it.
	After func(time.Duration) <-chan time.Time

	once sync.Once
	kick chan struct{}
}

// idleWait bounds a sleep, so a clock change or a lost Kick is caught.
const idleWait = time.Hour

func (s *Scheduler) init() {
	s.once.Do(func() { s.kick = make(chan struct{}, 1) })
}

// Kick wakes the scheduler to look at the groups again.
func (s *Scheduler) Kick() {
	s.init()
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Scheduler) after(d time.Duration) <-chan time.Time {
	if s.After != nil {
		return s.After(d)
	}
	return time.After(d)
}

// RunOnce updates every group due now and returns how long to wait for the next one.
func (s *Scheduler) RunOnce(ctx context.Context) (time.Duration, error) {
	state, err := s.Updater.Store.Load(ctx)
	if err != nil {
		return RetryAfter, err
	}
	now := s.now()
	if s.Allowed == nil || s.Allowed() {
		for _, id := range Due(state.Groups, now, s.Default) {
			report, err := s.Updater.Update(ctx, id)
			if err != nil && !errors.Is(err, ErrNoGroup) {
				return RetryAfter, err
			}
			if err == nil && s.OnReport != nil {
				s.OnReport(report)
			}
		}
		if state, err = s.Updater.Store.Load(ctx); err != nil {
			return RetryAfter, err
		}
		now = s.now()
	}
	wait := idleWait
	for _, g := range state.Groups {
		if g.Own {
			continue
		}
		wait = min(wait, max(NextUpdate(g, s.Default).Sub(now), time.Minute))
	}
	return wait, nil
}

// Run loops until ctx ends.
func (s *Scheduler) Run(ctx context.Context) error {
	s.init()
	for {
		wait, err := s.RunOnce(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			wait = RetryAfter
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.kick:
		case <-s.after(wait):
		}
	}
}
