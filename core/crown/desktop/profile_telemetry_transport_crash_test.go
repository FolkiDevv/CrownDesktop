package desktop

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"ThroneCore/crown/api"
	"ThroneCore/crown/telemetry/crash"
	"google.golang.org/protobuf/proto"
)

const pipeCrashEvent = "0123456789abcdef0123456789abcdef"

func pipeCrashNative() *api.TelemetryReportCrashRequest {
	return &api.TelemetryReportCrashRequest{Source: "native_record", UptimeS: 7, Payload: []byte("{\"v\":1,\"id\":\"12345678-1234-4321-8123-a123456789ab\",\"t\":1234567890000,\"uptime_s\":7,\"vn\":\"1.0.0\",\"signal\":11}")}
}

func pipeCrashCore() *api.TelemetryReportCrashRequest {
	return &api.TelemetryReportCrashRequest{Source: "core_stderr", ExitCode: 2, UptimeS: 17, Payload: []byte("panic: synthetic\n")}
}

func (f *telemetryPair) beginStandCrash(ctx context.Context, in *api.TelemetryReportCrashRequest, out *api.TelemetryReportCrashResponse) <-chan error {
	done := make(chan error, 1)
	go func() { done <- f.callCrash(ctx, standCrashRPC, in, out) }()
	return done
}

func TestStandCrashPipePrivateGrant(t *testing.T) {
	f := telemetryEndpoints(t)
	other := telemetryEndpoints(t)
	req, out := pipeCrashNative(), &api.TelemetryReportCrashResponse{}
	ctx := t.Context()
	if _, ok := telemetryMethods[standCrashRPC]; ok {
		t.Fatal("crash in ordinary methods")
	}
	if _, ok := standRemoteMethod(standCrashRPC); ok {
		t.Fatal("crash in remote methods")
	}
	for _, attempt := range []context.Context{
		ctx,
		context.WithValue(ctx, standRepairKey{f.telemetryPipe}, req),
		context.WithValue(ctx, standRemoteKey{}, standRemoteGrant{f.telemetryPipe, standCrashRPC, req}),
		context.WithValue(ctx, standCrashKey{other.telemetryPipe}, req),
		context.WithValue(ctx, standCrashKey{f.telemetryPipe}, proto.Clone(req)),
	} {
		if f.call(attempt, standCrashRPC, req, out) != errTelemetryPipe {
			t.Fatal("missing or borrowed grant")
		}
	}
	if f.callRemote(ctx, standCrashRPC, req, out) != errTelemetryPipe ||
		f.callCrash(ctx, statusRPC, &api.TelemetryStatusRequest{}, &api.TelemetryStatus{}) != errTelemetryPipe ||
		f.callCrash(ctx, standRepairRPC, req, out) != errTelemetryPipe ||
		f.callCrash(ctx, standCrashRPC, &api.TelemetryStatusRequest{}, out) != errTelemetryPipe ||
		f.callCrash(ctx, standCrashRPC, req, &api.TelemetryStatus{}) != errTelemetryPipe ||
		f.callCrash(ctx, standCrashRPC, req, (*api.TelemetryReportCrashResponse)(nil)) != errTelemetryPipe ||
		f.last != 1 || len(f.slots) != 0 {
		t.Fatal("wrong call reached the wire")
	}
}

func TestStandCrashPipeRoundTrip(t *testing.T) {
	f := telemetryEndpoints(t)
	native, core := pipeCrashNative(), pipeCrashCore()
	native.Payload = append(native.Payload, bytes.Repeat([]byte(" "), crash.MaxRecordBytes-len(native.Payload))...)
	core.Payload = append(core.Payload, bytes.Repeat([]byte("x"), crash.MaxRecordBytes-len(core.Payload))...)
	core.ExitCode = -1
	for _, req := range []*api.TelemetryReportCrashRequest{native, core} {
		for _, event := range []string{pipeCrashEvent, ""} {
			out := &api.TelemetryReportCrashResponse{EventId: "old"}
			done := f.beginStandCrash(t.Context(), req, out)
			id := f.request(t, standCrashRPC, req)
			f.reply(t, id, &api.TelemetryReportCrashResponse{EventId: event})
			if err := telemetryResult(t, done); err != nil || out.EventId != event {
				t.Fatal("wrong crash response", err)
			}
		}
	}
}

func TestStandCrashPipeRejectRequests(t *testing.T) {
	f := telemetryEndpoints(t)
	unknown := pipeCrashCore()
	unknown.ProtoReflect().SetUnknown([]byte{80, 1})
	oversized := bytes.Repeat([]byte("!"), crash.MaxRecordBytes+1)
	for i, req := range []*api.TelemetryReportCrashRequest{
		nil, unknown, {Source: "other", Payload: []byte("panic: synthetic")},
		{Source: "core_stderr", ExitCode: 2}, {Source: "core_stderr", ExitCode: 2, Payload: oversized},
		{Source: "core_stderr", Payload: []byte("panic: synthetic")},
		{Source: "core_stderr", ExitCode: 2, Payload: []byte("panic: synthetic"), UptimeS: -1},
		{Source: "core_stderr", ExitCode: 2, Payload: []byte("panic: synthetic"), UptimeS: 1<<63 - 1},
		{Source: "native_record", Payload: oversized},
		{Source: "native_record", Payload: []byte("{}")},
		{Source: "native_record", Payload: pipeCrashNative().Payload, ExitCode: 2, UptimeS: 7},
		{Source: "native_record", Payload: pipeCrashNative().Payload, UptimeS: 8},
	} {
		if f.callCrash(t.Context(), standCrashRPC, req, &api.TelemetryReportCrashResponse{}) != errTelemetryPipe || f.last != 1 || len(f.slots) != 0 {
			t.Fatalf("bad request %d reached the wire", i)
		}
	}
}

func TestStandCrashPipeBadFrames(t *testing.T) {
	for _, tc := range []struct {
		name string
		size uint32
		body []byte
	}{
		{"oversize", 35, nil},
		{"wrong field", 34, append([]byte{18, 32}, pipeCrashEvent...)},
		{"uppercase", 34, append([]byte{10, 32}, strings.ToUpper(pipeCrashEvent)...)},
		{"nonhex", 34, append([]byte{10, 32}, strings.Repeat("x", 32)...)},
		{"duplicate", 4, []byte{10, 0, 10, 0}},
		{"short", 3, []byte{10, 1, 'a'}},
		{"truncated", 3, []byte{10, 32, 'a'}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := telemetryEndpoints(t)
			req, out := pipeCrashCore(), &api.TelemetryReportCrashResponse{EventId: "old"}
			done := f.beginStandCrash(t.Context(), req, out)
			id := f.request(t, standCrashRPC, req)
			f.frame(t, id, 0, tc.size, tc.body)
			f.stopped(t)
			if telemetryResult(t, done) == nil || out.EventId != "old" {
				t.Fatal("bad frame published")
			}
		})
	}
}

func TestStandCrashPipeCancel(t *testing.T) {
	f := telemetryEndpoints(t)
	req, out := pipeCrashCore(), &api.TelemetryReportCrashResponse{EventId: "old"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(f.callCrash(ctx, standCrashRPC, req, out), context.Canceled) || f.last != 1 || f.ctx.Err() != nil {
		t.Fatal("pre-canceled request affected stream")
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := f.beginStandCrash(ctx, req, out)
	f.request(t, standCrashRPC, req)
	stop()
	if telemetryResult(t, done) == nil || out.EventId != "old" {
		t.Fatal("canceled crash published")
	}
	f.stopped(t)
}
