// Package telemetryclient bridges the private desktop owner and one ThroneCore.
// No UI command can supply a backend, a device, profile data, or log contents.
package telemetryclient

import (
	"context"
	"errors"
	"sync"
	"time"

	"ThroneCore/crown/api"
	desktop "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/sender"
	"google.golang.org/protobuf/proto"
)

// Call must multiplex concurrent requests to one verified, disposable stand
// core. Cancellation must discard late responses and stop the child when its
// owner exits. The VPN's sequential socket is not such a transport.
type Call func(context.Context, string, proto.Message, proto.Message) error

type core struct {
	ctx        context.Context
	call       Call
	ready      chan struct{}
	registered sync.Once
	journal    consentJournal
}

var _ desktop.Core = (*core)(nil)
var errBlocked = errors.New("desktop telemetry is blocked")

func (c *core) request(ctx context.Context, method string, in, out proto.Message, wait time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, wait+5*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return c.call(ctx, "CrownTelemetry"+method, in, out)
}

func (c *core) RestoreState(data []byte) error {
	return c.request(c.ctx, "RestoreState", &api.TelemetryRestoreStateRequest{State: data}, &api.TelemetryRestoreStateResponse{}, 0)
}

func (c *core) ExportState(ctx context.Context, known int64, wait time.Duration) (int64, []byte, error) {
	var out api.TelemetryState
	err := c.request(ctx, "ExportState", &api.TelemetryExportStateRequest{KnownRevision: known, WaitMs: int32(wait.Milliseconds())}, &out, wait)
	if len(out.State) > 8<<20 {
		return 0, nil, errBlocked
	}
	return out.Revision, out.State, err
}

func (c *core) SetDevice(subs []telemetry.Subscription, device telemetry.Device) (bool, error) {
	req := &api.TelemetrySetDeviceRequest{AppVersion: device.AppVersion, OsVersion: device.OSVersion, Model: device.Model}
	for _, s := range subs {
		req.Subscriptions = append(req.Subscriptions, &api.TelemetrySubscription{Url: s.URL, Hwid: s.HWID})
	}
	if err := c.journal.before(c.ctx, subs); err != nil {
		return false, err
	}
	var out api.TelemetrySetDeviceResponse
	err := c.request(c.ctx, "SetDevice", req, &out, 0)
	if err == nil {
		c.registered.Do(func() { close(c.ready) })
	}
	return out.Enabled, err
}

// The ordinary adapter has no remote grant. Only an explicit private
// remoteSession can receive and answer checked changes.
// Leave pending changes and renewed log requests in the core. Never claim
// success, run an action, or mutate the reviewed replay ledger here.
func (c *core) RemoteChanges(ctx context.Context, known int64, wait time.Duration) (sender.RemoteChanges, error) {
	var out api.TelemetryRemoteChanges
	err := c.request(ctx, "RemoteChanges", &api.TelemetryRemoteChangesRequest{KnownRevision: known, WaitMs: int32(wait.Milliseconds())}, &out, wait)
	if err != nil || len(out.Changes) > 0 || out.LogRequested || out.LogRequestChangeId != "" {
		return sender.RemoteChanges{}, errBlocked
	}
	return sender.RemoteChanges{Revision: out.Revision}, nil
}

func (*core) RemoteChangeResult(sender.RemoteResult) error { return errBlocked }

func (c *core) Record(kind string, fields []byte) (bool, error) {
	var out api.TelemetryRecordResponse
	err := c.request(c.ctx, "Record", &api.TelemetryRecordRequest{Type: kind, FieldsJson: string(fields)}, &out, 0)
	return out.Queued, err
}

func (c *core) SendLog(ctx context.Context, r sender.LogRequest) (sender.LogResult, error) {
	if r.Reason != "button" || len(r.Log) == 0 || len(r.Log) > 3<<20 || len(r.Profiles) == 0 {
		return sender.LogResult{}, errBlocked
	}
	var out api.TelemetrySendLogResponse
	wait := sender.MaxLogWait
	err := c.request(ctx, "SendLog", &api.TelemetrySendLogRequest{Reason: r.Reason, LogText: r.Log, Profiles: r.Profiles, WaitMs: int32(wait.Milliseconds())}, &out, wait)
	return sender.LogResult{Number: out.Number, Outcome: out.Outcome}, err
}

func (c *core) status(ctx context.Context) (*api.TelemetryStatus, error) {
	var out api.TelemetryStatus
	err := c.request(ctx, "Status", &api.TelemetryStatusRequest{}, &out, 0)
	return &out, err
}

func (c *core) history(ctx context.Context) ([]*api.TelemetryRemoteHistoryEntry, error) {
	var out api.TelemetryRemoteHistory
	err := c.request(ctx, "RemoteHistory", &api.TelemetryRemoteHistoryRequest{}, &out, 0)
	return out.Entries, err
}

func (c *core) runner(ctx context.Context, score int32, name string) (*Board, error) {
	var out api.TelemetryRunnerBoard
	err := c.request(ctx, "Runner", &api.TelemetryRunnerRequest{Score: score, Nickname: name}, &out, sender.RunnerTimeout)
	if err != nil {
		return nil, err
	}
	return checkedBoard(&out)
}
