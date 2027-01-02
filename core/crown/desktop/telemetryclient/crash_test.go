package telemetryclient

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/api"
	desktop "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
	"google.golang.org/protobuf/proto"
)

const crashTestID = "0123456789abcdef0123456789abcdef"

func crashSample() *api.TelemetryReportCrashRequest {
	return &api.TelemetryReportCrashRequest{Source: "core_stderr", Payload: []byte("synthetic"), ExitCode: 2, UptimeS: 7}
}

type crashFiles struct {
	desktop.Files
	fail atomic.Bool
}

func (f *crashFiles) Save(name string, data []byte) error {
	if name == desktop.StateFile && f.fail.Load() {
		return errBlocked
	}
	return f.Files.Save(name, data)
}

// The regular stand rejects crash reports. Only the dedicated callback
// sees one. The real client and service still perform registration and saves.
func crashClient(t *testing.T, send Call, export func(context.Context)) (*Client, *crashFiles) {
	t.Helper()
	s := &stand{t: t, device: telemetry.NewAt(config(), time.Now, func() int64 { return 100 }, func() telemetry.NetContext { return telemetry.NetContext{} })}
	call := func(ctx context.Context, method string, in, out proto.Message) error {
		if req, ok := in.(*api.TelemetryExportStateRequest); ok && req.KnownRevision == -1 && req.WaitMs == 0 && export != nil {
			export(ctx)
		}
		return s.call(ctx, method, in, out)
	}
	files := &crashFiles{Files: standFiles(t)}
	c := newClient(t.Context(), Options{IsolatedStand: true, Call: call, Crash: send, Files: files, Device: telemetry.Device{AppVersion: "1.0.0-pre.3"}, Subscriptions: []telemetry.Subscription{own}}, config())
	t.Cleanup(c.Close)
	return c, files
}

func TestClientCrashSavedConsent(t *testing.T) {
	disabled, _ := crashClient(t, nil, nil)
	waitFor(t, disabled, func(v View) bool { return v.Runner })
	if disabled.CrashGrant() != nil {
		t.Fatal("ordinary channel granted crash reporting")
	}

	started, release := make(chan struct{}), make(chan struct{})
	var exports atomic.Int32
	calls := 0
	c, files := crashClient(t, func(ctx context.Context, method string, in, out proto.Message) error {
		if ctx.Err() != nil || method != "CrownTelemetryReportCrash" || !proto.Equal(in, crashSample()) {
			t.Fatal("unexpected report")
		}
		calls++
		in.(*api.TelemetryReportCrashRequest).Payload[0] = 'X'
		if calls == 1 {
			out.(*api.TelemetryReportCrashResponse).EventId = crashTestID
		}
		return nil
	}, func(ctx context.Context) {
		if exports.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
	})
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no initial export")
	}
	if !c.Registered() || c.CrashGrant() != nil {
		t.Fatal("grant before initial save")
	}
	close(release)
	waitFor(t, c, func(v View) bool { return v.Runner })
	grant := c.CrashGrant()
	if grant == nil {
		t.Fatal("missing standalone crash grant")
	}
	req := crashSample()
	files.fail.Store(true)
	if grant(req) || exports.Load() != 2 {
		t.Fatal("failed save acknowledged")
	}
	files.fail.Store(false)
	if !grant(req) || calls != 2 || exports.Load() != 3 || !proto.Equal(req, crashSample()) {
		t.Fatal("empty acknowledgement was lost or original payload changed")
	}
	if r, ok := c.Receipt(); !ok || r != (Receipt{}) || c.View().Alert != nil {
		t.Fatal("crash became an alert or button receipt")
	}
	c.Close()
	if c.CrashGrant() != nil || grant(req) || calls != 2 {
		t.Fatal("grant survived shutdown")
	}
}

func TestClientCrashBounds(t *testing.T) {
	id := crashTestID
	calls := 0
	c, _ := crashClient(t, func(_ context.Context, _ string, _, out proto.Message) error {
		calls++
		r := out.(*api.TelemetryReportCrashResponse)
		switch id {
		case "unknown":
			r.ProtoReflect().SetUnknown([]byte{0x78, 1})
		case "failed":
			return errBlocked
		default:
			r.EventId = id
		}
		return nil
	}, nil)
	waitFor(t, c, func(v View) bool { return v.Runner })
	report := c.CrashGrant()
	if report == nil {
		t.Fatal("missing grant")
	}
	unknown := crashSample()
	unknown.ProtoReflect().SetUnknown([]byte{0x78, 1})
	native := []byte(`{"v":1,"id":"9b2e4c6a-1d3f-4a5b-8c7d-000000000001","t":1,"uptime_s":5,"vn":"1.0","signal":11}`)
	for _, req := range []*api.TelemetryReportCrashRequest{
		nil, unknown, {Source: "core_stderr"}, {Source: "other", Payload: native},
		{Source: "core_stderr", ExitCode: 2, Payload: make([]byte, 65537)},
		{Source: "core_stderr", Payload: []byte("x"), ExitCode: 2, UptimeS: -1},
		{Source: "core_stderr", Payload: []byte("x"), ExitCode: 2, UptimeS: 1<<63 - 1},
		{Source: "native_record", Payload: []byte("{}")},
		{Source: "native_record", Payload: native, UptimeS: 5, ExitCode: 2}, {Source: "native_record", Payload: native, UptimeS: 4}, {Source: "core_stderr", Payload: []byte("x")},
	} {
		if report(req) {
			t.Fatal("invalid request acknowledged")
		}
	}
	if calls != 0 || !report(&api.TelemetryReportCrashRequest{Source: "native_record", Payload: native, UptimeS: 5}) ||
		!report(&api.TelemetryReportCrashRequest{Source: "core_stderr", ExitCode: 2, Payload: make([]byte, 65536)}) {
		t.Fatal("wrong request bounds")
	}
	for _, bad := range []string{"unknown", "failed", strings.ToUpper(crashTestID), crashTestID[1:], crashTestID + "0", "g" + crashTestID[1:]} {
		id = bad
		if report(crashSample()) {
			t.Fatal("invalid acknowledgement")
		}
	}
}

func TestClientCrashRejoin(t *testing.T) {
	for _, phase := range []string{"report", "export"} {
		t.Run(phase, func(t *testing.T) {
			started := make(chan struct{})
			var exports, calls atomic.Int32
			c, _ := crashClient(t, func(ctx context.Context, _ string, _, out proto.Message) error {
				if calls.Add(1) == 1 && phase == "report" {
					close(started)
					<-ctx.Done()
				}
				out.(*api.TelemetryReportCrashResponse).EventId = crashTestID
				return nil
			}, func(ctx context.Context) {
				if exports.Add(1) == 2 && phase == "export" {
					close(started)
					<-ctx.Done()
				}
			})
			waitFor(t, c, func(v View) bool { return v.Runner })
			old := c.CrashGrant()
			if old == nil {
				t.Fatal("missing initial grant")
			}
			done := make(chan bool, 1)
			go func() { done <- old(crashSample()) }()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("no pending operation")
			}
			c.SubscriptionsChanged(nil)
			if c.CrashGrant() != nil {
				t.Fatal("grant during withdrawal")
			}
			c.SubscriptionsChanged([]telemetry.Subscription{own})
			select {
			case accepted := <-done:
				if accepted {
					t.Fatal("late success crossed revocation")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("withdrawal did not cancel request")
			}
			waitFor(t, c, func(v View) bool { return v.Runner })
			fresh := c.CrashGrant()
			if old(crashSample()) || fresh == nil || !fresh(crashSample()) || calls.Load() != 2 {
				t.Fatal("wrong grant after rejoin")
			}
		})
	}
}
