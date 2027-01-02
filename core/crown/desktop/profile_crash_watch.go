package desktop

import (
	"context"
	"io"
	"sync"
	"time"

	"ThroneCore/crown/api"
)

// One child, from start through Wait. The session outlives the connection
// attempt. Neither a replacement child nor renewed consent can reuse this
// writer. A disabled observer must still drain stderr successfully.
type coreCrashWatch struct {
	mu               sync.Mutex
	gen              uint64 // zero after stop, cancellation, or finish
	session, consent context.Context
	unwatch          [2]func() bool
	now              func() time.Time
	report           func(*api.TelemetryReportCrashRequest)
	armed            bool
	tail             coreCrashTail
}

var _ io.Writer = (*coreCrashWatch)(nil)

func newCoreCrashWatch(gen uint64, session, consent context.Context, report func(*api.TelemetryReportCrashRequest), now func() time.Time) *coreCrashWatch {
	if gen == 0 || session == nil || consent == nil || report == nil || now == nil || session.Err() != nil || consent.Err() != nil {
		return nil
	}
	w := &coreCrashWatch{gen: gen, session: session, consent: consent, report: report, now: now}
	w.tail.start(gen, now())
	// Cancellation may race construction, including between registrations.
	// Retire even an idle watch, without waiting for another read or Wait.
	w.mu.Lock()
	defer w.mu.Unlock()
	w.unwatch[0] = context.AfterFunc(session, w.stop)
	w.unwatch[1] = context.AfterFunc(consent, w.stop)
	if !w.liveLocked() {
		return nil
	}
	return w
}

func (w *coreCrashWatch) liveLocked() bool {
	if w.gen == 0 {
		return false
	}
	if w.session.Err() != nil || w.consent.Err() != nil {
		w.retireLocked()
		return false
	}
	return true
}

// Arm only after the owner's start, verification and probe succeeded.
// Uptime starts at construction, before the checks.
func (w *coreCrashWatch) arm() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.liveLocked() {
		w.armed = true
	}
}

func (w *coreCrashWatch) Write(p []byte) (int, error) {
	if w == nil || len(p) == 0 {
		return len(p), nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.liveLocked() {
		if w.armed {
			w.tail.feed(w.gen, p, w.now())
		} else {
			// Retain just the boundary bit. The first verified byte may
			// still be inside a line from the unverified process.
			w.tail.skip = p[len(p)-1] != '\n'
		}
	}
	return len(p), nil
}

func (w *coreCrashWatch) retireLocked() {
	if w.gen == 0 {
		return
	}
	w.gen = 0
	w.armed = false
	clear(w.tail.tail)
	w.tail = coreCrashTail{}
	w.session, w.consent = nil, nil
	w.report, w.now = nil, nil
	for i, stop := range w.unwatch {
		stop()
		w.unwatch[i] = nil
	}
}

// Call before requesting a deliberate shutdown or abandoning a failed start.
func (w *coreCrashWatch) stop() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.retireLocked()
}

// After Wait, transfer the report at most once to the owner's nonblocking
// callback. Do not retain bytes or hold the writer lock during the handoff.
func (w *coreCrashWatch) finish(code int32) {
	if w == nil {
		return
	}
	w.mu.Lock()
	var req *api.TelemetryReportCrashRequest
	if w.liveLocked() && w.armed {
		req = w.tail.exit(w.gen, code, w.now())
	}
	session, consent, report := w.session, w.consent, w.report
	w.retireLocked()
	w.mu.Unlock()
	if req != nil && session.Err() == nil && consent.Err() == nil {
		report(req)
	}
}
