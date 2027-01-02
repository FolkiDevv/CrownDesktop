package desktop

import (
	"context"
	"sync"
	"time"

	"ThroneCore/crown/api"
)

type crashRunKey struct{}

// The connection manager cancels a start context as soon as Connect
// returns. The owner session and its original consent live longer.
type profileCrashRun struct {
	lifetime, consent context.Context
	mu                sync.Mutex
	current           *coreCrashWatch
	report            chan *api.TelemetryReportCrashRequest
}

// Only the private, explicitly opted-in proxy stand may capture a tail.
// Never attach to a system proxy, TUN, ordinary peer or copied profile.
func (w *profileWindow) crashSession(ctx context.Context) context.Context {
	q := w.clientCrashFolder()
	if ctx.Err() != nil || q == nil {
		return ctx
	}
	// The enabled notification may still be waiting on the window loop.
	w.offerStandCrashes()
	grant := w.telemetry.CrashGrant()
	if grant == nil || q.consent == nil || q.consent != w.telemetry.RemoteConsent() {
		return ctx
	}
	select {
	case q.slots <- struct{}{}:
	default:
		return ctx
	}
	r := &profileCrashRun{lifetime: ctx, consent: q.consent, report: make(chan *api.TelemetryReportCrashRequest, 1)}
	// Serialize appends with the initial drain and earlier connections.
	// Never delay child Wait, disconnection or the renderer on file or RPC I/O.
	previous, done, slots := q.done, make(chan struct{}), q.slots
	q.done = done

	go func() {
		defer close(done)
		defer func() { <-slots }()
		<-previous
		var req *api.TelemetryReportCrashRequest
		select {
		case req = <-r.report:
		case <-r.consent.Done():
			return
		case <-ctx.Done():
			// Natural exit publishes before child.done. The window can have
			// already finished the connection by the time this worker runs.
			select {
			case req = <-r.report:
			default:
				return
			}
		}
		if r.consent.Err() != nil {
			return
		}
		if q.appendReport(r.consent, req) {
			q.drain(time.Now(), grant)
		}
	}()
	return context.WithValue(ctx, crashRunKey{}, r)
}

// Retries may reuse a generation. Only the current child owns a report.
func profileCrashWatch(ctx context.Context, generation uint64) *coreCrashWatch {
	r, _ := ctx.Value(crashRunKey{}).(*profileCrashRun)
	if r == nil || generation == 0 || ctx.Err() != nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.current.stop()
	var watch *coreCrashWatch
	watch = newCoreCrashWatch(generation, r.lifetime, r.consent, func(req *api.TelemetryReportCrashRequest) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.current == watch && r.consent.Err() == nil && r.lifetime.Err() == nil {
			select {
			case r.report <- req:
			default:
			}
		}
	}, time.Now)
	r.current = watch
	return watch
}
