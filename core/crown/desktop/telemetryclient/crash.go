package telemetryclient

import (
	"bytes"
	"context"
	"regexp"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/telemetry/crash"
)

var crashEventID = regexp.MustCompile("^[0-9a-f]{32}$")

// CrashGrant pins one drain to one saved, enabled registration. The
// window must obtain a fresh grant after any change of the roster, even
// if the same subscription immediately returns. No report is retried here.
func (c *Client) CrashGrant() func(*api.TelemetryReportCrashRequest) bool {
	if c == nil || c.crash == nil || !c.Registered() || c.service == nil {
		return nil
	}
	// The enabled consent is published only after the first successful
	// SaveNow. It exists independently of the remote command transport.
	grant := c.RemoteConsent()
	if grant == nil {
		return nil
	}
	return func(req *api.TelemetryReportCrashRequest) bool {
		if grant.Err() != nil || !ValidCrashRequest(req) {
			return false
		}
		c.mu.Lock()
		if c.remoteConsentLocked() != grant {
			c.mu.Unlock()
			return false
		}
		c.wg.Add(1)
		c.mu.Unlock()
		defer c.wg.Done()
		in := &api.TelemetryReportCrashRequest{Source: req.Source, Payload: bytes.Clone(req.Payload), ExitCode: req.ExitCode, UptimeS: req.UptimeS}
		ctx, cancel := context.WithTimeout(grant, 5*time.Second)
		defer cancel()
		var out api.TelemetryReportCrashResponse
		if ctx.Err() != nil || c.crash(ctx, "CrownTelemetryReportCrash", in, &out) != nil || ctx.Err() != nil ||
			len(out.ProtoReflect().GetUnknown()) != 0 || out.EventId != "" && !crashEventID.MatchString(out.EventId) {
			return false
		}
		// An empty event ID is a valid acknowledgement, e.g. a duplicate.
		// The drain may delete a file only after the queued state is durable.
		return c.RemoteConsent() == grant && c.service.SaveNow(grant) == nil && c.RemoteConsent() == grant
	}
}

// ValidCrashRequest is shared by the private client and its transport.
// Neither accepts a clean exit as a core panic or mismatched native metadata.
func ValidCrashRequest(req *api.TelemetryReportCrashRequest) bool {
	if req == nil || len(req.ProtoReflect().GetUnknown()) != 0 || len(req.Payload) == 0 || len(req.Payload) > crash.MaxRecordBytes ||
		req.UptimeS < 0 || req.UptimeS > int64(time.Duration(1<<63-1)/time.Second) {
		return false
	}
	switch req.Source {
	case "native_record":
		record, err := crash.FromNativeRecord(req.Payload)
		return req.ExitCode == 0 && err == nil && req.UptimeS == record.Fields.UptimeS
	case "core_stderr":
		// A nonzero exit without a panic may still receive an empty ID.
		return req.ExitCode != 0
	}
	return false
}
