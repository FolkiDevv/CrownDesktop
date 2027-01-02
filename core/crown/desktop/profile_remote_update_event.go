package desktop

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

// Keep the outcome separate from the remote command result. A refresh
// that reached the provider may fail even though the command ran.
type standUpdateEvent struct {
	started time.Time
	fields  updateFields
}

type updateFields struct {
	Sub       string `json:"sub"`
	Trigger   string `json:"trigger"`
	Outcome   string `json:"outcome"`
	Duration  int64  `json:"duration_ms"`
	Received  *int   `json:"received,omitempty"`
	Admitted  *int   `json:"admitted,omitempty"`
	ErrorKind string `json:"error_kind,omitempty"`
}

func newStandUpdateEvent() *standUpdateEvent {
	return &standUpdateEvent{started: time.Now()}
}

func standSubHash() string {
	return telemetry.SubHash(telemetry.ShortUUID(standSubscription))
}

// Only aggregate values cross the worker boundary. In particular do not
// retain Report, which includes names from the provider.
func (e *standUpdateEvent) observe(report subscription.Report) {
	if e == nil || e.started.IsZero() || report.Failure == subscription.FailCanceled {
		return
	}
	f := updateFields{Sub: standSubHash(), Trigger: "remote", Duration: time.Since(e.started).Milliseconds()}
	n := report.Received
	switch {
	case report.Failure != "":
		f.Outcome = "fetch_failed"
		switch report.Failure {
		case subscription.FailTimeout:
			f.ErrorKind = "timeout"
		case subscription.FailWebPage:
			f.ErrorKind = "web_page"
		case subscription.FailTooLarge:
			f.ErrorKind = "too_large"
		case subscription.FailStatus:
			if report.Status >= 100 && report.Status <= 599 && (report.Status < 200 || report.Status >= 300) {
				f.ErrorKind = "http_" + strconv.Itoa(report.Status)
			} else {
				f.ErrorKind = "other"
			}
		default:
			f.ErrorKind = "other"
		}
	case report.Applied && report.Notice == "" && n > 0:
		// The Go updater adopts the whole parsed list on successful replacement.
		f.Outcome, f.Received, f.Admitted = "ok", &n, &n
	case n > 0:
		zero := 0
		f.Outcome, f.Received, f.Admitted = "filtered_all", &n, &zero
	default:
		f.Outcome, f.Received = "empty", &n
	}
	e.fields = f
}

// Only accept canonical fields generated for this exact private group.
// In particular an unknown field, a repeated key or a free-form reason
// must never turn the Record method into a general event channel.
func validStandUpdate(raw string) bool {
	var f updateFields
	if len(raw) > 384 || json.Unmarshal([]byte(raw), &f) != nil || f.Trigger != "remote" || f.Sub != standSubHash() || f.Duration < 0 {
		return false
	}
	encoded, err := json.Marshal(f)
	if err != nil || string(encoded) != raw {
		return false
	}
	if f.Outcome == "fetch_failed" {
		if f.Received != nil || f.Admitted != nil {
			return false
		}
		switch f.ErrorKind {
		case "other", "timeout", "too_large", "web_page":
			return true
		}
		if len(f.ErrorKind) != 8 || f.ErrorKind[:5] != "http_" {
			return false
		}
		code, err := strconv.Atoi(f.ErrorKind[5:])
		return err == nil && code >= 100 && code <= 599 && (code < 200 || code >= 300)
	}
	if f.ErrorKind != "" || f.Received == nil {
		return false
	}
	switch f.Outcome {
	case "ok":
		return *f.Received > 0 && f.Admitted != nil && *f.Admitted == *f.Received
	case "filtered_all":
		return *f.Received > 0 && f.Admitted != nil && *f.Admitted == 0
	case "empty":
		return *f.Received == 0 && f.Admitted == nil
	}
	return false
}

// Run on the service worker after the owner has published the result.
// Never retry a fetch because the telemetry queue was busy or unavailable.
func (a *standApplier) recordUpdate(ctx context.Context, e *standUpdateEvent) {
	if e == nil || a.pipe == nil || ctx.Err() != nil || a.consent == nil || a.consent.Err() != nil || !telemetry.IsOwn(standSubscription, telemetry.Std().Config().DomainHashes) {
		return
	}
	raw, err := json.Marshal(e.fields)
	if err != nil || !validStandUpdate(string(raw)) || !a.client.ConfirmRemote(a.consent) || ctx.Err() != nil {
		return
	}
	op, cancel := context.WithTimeout(a.consent, 5*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	req := &api.TelemetryRecordRequest{Type: "subscription_update", FieldsJson: string(raw)}
	_ = a.pipe.call(op, "CrownTelemetryRecord", req, &api.TelemetryRecordResponse{})
}
