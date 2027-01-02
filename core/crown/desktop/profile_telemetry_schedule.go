package desktop

import "time"

// Match TelemetrySnapshot's initial delay, quiet period and periodic checks.
// Only the verified synthetic stand has this schedule. A renderer replacement
// must not start another worker or reset an existing deadline.
const (
	snapshotFirst  = 20 * time.Second
	snapshotSettle = 5 * time.Second
	snapshotRetry  = 5 * time.Minute
)

type snapshotSchedule struct {
	origin   <-chan int
	revision int64
	prefs    interfaceSettings
	due      <-chan time.Time
	result   <-chan bool
	again    bool
}

func (w *profileWindow) snapshotEvents(origin <-chan int) (<-chan time.Time, <-chan bool) {
	if w.stand == nil {
		return nil, nil
	}
	s := &w.stand.snapshot
	if origin == nil || !w.stand.registered || w.stand.group == 0 || w.peer != nil {
		*s = snapshotSchedule{}
		return nil, nil
	}
	if s.origin != origin {
		*s = snapshotSchedule{origin: origin, revision: w.list.generation, prefs: w.preferences.current, due: time.After(snapshotFirst)}
	} else if s.revision != w.list.generation || s.prefs != w.preferences.current {
		s.revision, s.prefs = w.list.generation, w.preferences.current
		if s.result != nil {
			s.again = true
		} else {
			s.due = time.After(snapshotSettle)
		}
	}
	return s.due, s.result
}

// Capture only settled owner state. Never pass the window or its database
// to the worker. QueueSettings rechecks the originating consent under lock.
func (w *profileWindow) offerStandSnapshot() {
	s := &w.stand.snapshot
	s.due = nil
	if input, ok := w.standSnapshot(); ok {
		s.result = w.telemetry.QueueSettings(s.origin, input)
	}
	if s.result == nil {
		s.due = time.After(snapshotRetry)
	}
}

func (s *snapshotSchedule) finished(ok bool) {
	s.result = nil
	switch {
	case s.again:
		s.again = false
		s.due = time.After(snapshotSettle)
	case ok:
		s.due = time.After(time.Hour)
	default:
		s.due = time.After(snapshotRetry)
	}
}
