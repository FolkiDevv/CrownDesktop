package desktop

import (
	"context"
	"encoding/json"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/crash"
)

// An initial launch may precede the first saved registration. Only
// the private synthetic stand can enable the renderer exit contract.
func (w *profileWindow) clientCrashFolder() *standCrashFolder {
	s, l := w.stand, w.source.library
	if s == nil || s.crashes == nil || !s.registered || s.group <= 0 || w.peer != nil ||
		l == nil || l.options.allowPlan == nil || w.list.system || w.list.protection.Tun || w.telemetry == nil {
		return nil
	}
	q := s.crashes
	if q.withdrawn || q.epoch == 0 || q.files == nil || q.group != s.group || q.revision != w.list.generation {
		return nil
	}
	return q
}

// The folder is pinned to one saved consent for its entire life. A new
// consent cannot adopt a process from a previous registration.
func (w *profileWindow) clientReport(ctx context.Context, started time.Time, renderer *ui) (*standCrashFolder, *api.TelemetryReportCrashRequest) {
	q := w.clientCrashFolder()
	now := time.Now()
	if q == nil || ctx.Err() != nil || started.IsZero() || started.After(now) ||
		q.consent == nil || q.consent.Err() != nil || q.consent != w.telemetry.RemoteConsent() {
		return nil, nil
	}
	var frames []crash.Frame
	if renderer != nil {
		if !renderer.rendererPanicked() {
			return nil, nil
		}
		frames = renderer.stderr.frames()
	}
	uptime := int64(now.Sub(started) / time.Second)
	payload, err := json.Marshal(struct {
		V           int           `json:"v"`
		ID          string        `json:"id"`
		T           int64         `json:"t"`
		Uptime      int64         `json:"uptime_s"`
		Version     string        `json:"vn"`
		Abort       bool          `json:"abort,omitempty"`
		Coordinator bool          `json:"coordinator_panic,omitempty"`
		Frames      []crash.Frame `json:"frames,omitempty"`
	}{1, telemetry.NewID(), now.UnixMilli(), uptime, standDeviceVersion, renderer != nil, renderer == nil, frames})
	if err != nil {
		return nil, nil
	}
	return q, &api.TelemetryReportCrashRequest{Source: "native_record", UptimeS: uptime, Payload: payload}
}

// A process can die while a proxy session is still running. Wait for
// neither that session nor an RPC to append the report.
func (w *profileWindow) finishRenderer(ctx context.Context, u *ui, started time.Time, greeted, lost bool) {
	if !greeted || !lost || u == nil {
		return
	}
	q, req := w.clientReport(ctx, started, u)
	if q == nil {
		return
	}
	grant := w.telemetry.CrashGrant()
	consent := q.consent
	if grant == nil || consent != w.telemetry.RemoteConsent() {
		return
	}
	select {
	case q.slots <- struct{}{}:
	default:
		return
	}
	previous, done := q.clientDone, make(chan struct{})
	q.clientDone = done
	go func() {
		defer close(done)
		defer func() { <-q.slots }()
		if previous != nil {
			<-previous
		}
		if q.appendReport(consent, req) {
			q.drain(time.Now(), grant)
		}
	}()
}

// Deferred only on the private owner's event loop. Preserve the original
// panic even if the store fails. Do not start an RPC during unwinding.
func (w *profileWindow) coordinatorExit(ctx context.Context, started time.Time) {
	cause := recover()
	if cause == nil {
		return
	}
	defer func() { _ = recover(); panic(cause) }()
	q, req := w.clientReport(ctx, started, nil)
	if q != nil {
		q.appendReport(q.consent, req)
	}
}
