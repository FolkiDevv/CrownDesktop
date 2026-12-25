package telemetry

import (
	"context"
	"time"

	ctel "ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/sender"
)

// Core is what the service needs of the telemetry of one core process: the calls CrownTelemetry* of
// core/crown/api, in Go. The wiring of the coordinator gives an adapter over its channel to ThroneCore; Local serves
// the same calls in this process (tests, a coordinator that runs telemetry itself).
type Core interface {
	RestoreState(data []byte) error
	ExportState(ctx context.Context, known int64, wait time.Duration) (int64, []byte, error)
	SetDevice(subs []ctel.Subscription, device ctel.Device) (bool, error)
	RemoteChanges(ctx context.Context, known int64, wait time.Duration) (sender.RemoteChanges, error)
	RemoteChangeResult(result sender.RemoteResult) error
	SendLog(ctx context.Context, request sender.LogRequest) (sender.LogResult, error)
	Record(eventType string, fields []byte) (bool, error)
}

// Local is Core over a telemetry and its sender in this process.
type Local struct {
	T *ctel.Telemetry
	S *sender.Sender
}

func (l Local) RestoreState(data []byte) error { return l.T.RestoreState(data) }

func (l Local) ExportState(ctx context.Context, known int64, wait time.Duration) (int64, []byte, error) {
	return l.T.ExportState(ctx, known, wait)
}

func (l Local) SetDevice(subs []ctel.Subscription, device ctel.Device) (bool, error) {
	l.S.SetSubscriptions(subs)
	return l.T.SetDevice(subs, device), nil
}

func (l Local) RemoteChanges(ctx context.Context, known int64, wait time.Duration) (sender.RemoteChanges, error) {
	return l.S.RemoteChanges(ctx, known, wait)
}

func (l Local) RemoteChangeResult(result sender.RemoteResult) error {
	return l.S.RemoteChangeResult(result)
}

func (l Local) SendLog(ctx context.Context, request sender.LogRequest) (sender.LogResult, error) {
	return l.S.SendLog(ctx, request)
}

func (l Local) Record(eventType string, fields []byte) (bool, error) {
	return l.T.Record(eventType, fields)
}
