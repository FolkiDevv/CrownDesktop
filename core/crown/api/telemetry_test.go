package api

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Every method is filled (#100 was the last): none answers TelemetryNotReady, and each refuses a malformed request.
func TestTelemetryMethodsAreFilled(t *testing.T) {
	handlers := Handlers()
	telemetry := telemetryHandlers()
	if len(telemetry) != 13 {
		t.Fatalf("telemetry handlers: %v", telemetry)
	}
	for name := range telemetry {
		if !strings.HasPrefix(name, "CrownTelemetry") {
			t.Fatalf("%s is not a CrownTelemetry method", name)
		}
		handler, found := handlers[name]
		if !found {
			t.Fatalf("Handlers has no %s", name)
		}
		if _, err := handler(context.Background(), []byte{0xff}); err == nil || errors.Is(err, TelemetryNotReady) {
			t.Fatalf("%s took a malformed request: %v", name, err)
		}
		// An empty payload is a valid request of every method.
		if _, err := handler(context.Background(), nil); errors.Is(err, TelemetryNotReady) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if TelemetryNotReady.Error() != "telemetry: not ready" {
		t.Fatal(TelemetryNotReady)
	}
}

// Without the backend's address in the build (as in tests) SetDevice keeps telemetry off, and the errors of the
// filled methods never carry what the client sent.
func TestTelemetryWithoutABackendIsOff(t *testing.T) {
	const secret = "https://secret-host.example.org/AbCd1234"
	response := &TelemetrySetDeviceResponse{}
	if err := call(t, "CrownTelemetrySetDevice", &TelemetrySetDeviceRequest{
		Subscriptions: []*TelemetrySubscription{{Url: secret, Hwid: "HWID000000001"}}, AppVersion: "1.0.0-pre.1",
	}, response); err != nil || response.Enabled {
		t.Fatalf("enabled %v, %v", response.Enabled, err)
	}
	if err := call(t, "CrownTelemetryRunner", &TelemetryRunnerRequest{Score: 42}, &TelemetryRunnerBoard{}); err == nil {
		t.Fatal("runner accepted a score with telemetry off")
	}
	record := &TelemetryRecordResponse{}
	if err := call(t, "CrownTelemetryRecord", &TelemetryRecordRequest{Type: "subscription_update", FieldsJson: `{}`}, record); err != nil || record.Queued {
		t.Fatalf("queued %v, %v", record.Queued, err)
	}
	err := call(t, "CrownTelemetryRecord", &TelemetryRecordRequest{Type: secret, FieldsJson: secret}, &TelemetryRecordResponse{})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("record of a bad type: %v", err)
	}
	err = call(t, "CrownTelemetrySetDevice", &TelemetrySetDeviceRequest{Model: strings.Repeat(secret, 9)}, &TelemetrySetDeviceResponse{})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("an oversized model: %v", err)
	}
	state := &TelemetryState{}
	if err := call(t, "CrownTelemetryExportState", &TelemetryExportStateRequest{}, state); err != nil || len(state.State) != 0 {
		t.Fatalf("state %d bytes, %v", len(state.State), err)
	}
	status := &TelemetryStatus{}
	if err := call(t, "CrownTelemetryStatus", &TelemetryStatusRequest{}, status); err != nil || status.Enabled || status.PendingEvents != 0 {
		t.Fatalf("status %v, %v", status, err)
	}
}

// Without a backend the methods of sending (#100) answer at once: no log goes, no change waits, a trigger is a no-op
// and an unknown one an error that does not echo it.
func TestTelemetrySendingWithoutABackend(t *testing.T) {
	const secret = "https://secret-host.example.org/AbCd1234"
	sent := &TelemetrySendLogResponse{}
	if err := call(t, "CrownTelemetrySendLog", &TelemetrySendLogRequest{Reason: "button", LogText: []byte(secret)}, sent); err != nil || sent.Outcome != "unavailable" || sent.LogId != "" || sent.Number != "" {
		t.Fatalf("send log %v, %v", sent, err)
	}
	if err := call(t, "CrownTelemetrySendLog", &TelemetrySendLogRequest{Reason: secret}, &TelemetrySendLogResponse{}); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("a bad reason: %v", err)
	}
	if err := call(t, "CrownTelemetryTrigger", &TelemetryTriggerRequest{Reason: "foreground"}, &TelemetryTriggerResponse{}); err != nil {
		t.Fatal(err)
	}
	if err := call(t, "CrownTelemetryTrigger", &TelemetryTriggerRequest{Reason: "exit"}, &TelemetryTriggerResponse{}); err != nil {
		t.Fatal(err)
	}
	if err := call(t, "CrownTelemetryTrigger", &TelemetryTriggerRequest{Reason: secret}, &TelemetryTriggerResponse{}); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("a bad trigger: %v", err)
	}
	changes := &TelemetryRemoteChanges{}
	if err := call(t, "CrownTelemetryRemoteChanges", &TelemetryRemoteChangesRequest{KnownRevision: -1}, changes); err != nil || len(changes.Changes) != 0 || changes.LogRequested {
		t.Fatalf("changes %v, %v", changes, err)
	}
	if err := call(t, "CrownTelemetryRemoteChangeResult", &TelemetryRemoteChangeResultRequest{ChangeId: "6f1e0c52-0b4e-4f6a-9d55-1d2b3c4d5e6f", Status: "applied"}, &TelemetryRemoteChangeResultResponse{}); err != nil {
		t.Fatalf("a result of an unknown change: %v", err)
	}
	if err := call(t, "CrownTelemetryRemoteChangeResult", &TelemetryRemoteChangeResultRequest{ChangeId: "x", Status: secret}, &TelemetryRemoteChangeResultResponse{}); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("a bad status: %v", err)
	}
	history := &TelemetryRemoteHistory{}
	if err := call(t, "CrownTelemetryRemoteHistory", &TelemetryRemoteHistoryRequest{}, history); err != nil || len(history.Entries) != 0 {
		t.Fatalf("history %v, %v", history, err)
	}
}

func TestForeignVPN(t *testing.T) {
	for _, c := range []struct {
		up       int
		crownTun bool
		want     bool
	}{{0, false, false}, {1, true, false}, {1, false, true}, {2, true, true}, {0, true, false}} {
		if got := foreignVPN(c.up, c.crownTun); got != c.want {
			t.Errorf("foreignVPN(%d, %v) = %v", c.up, c.crownTun, got)
		}
	}
}
