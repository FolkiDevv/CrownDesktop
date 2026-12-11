package api

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The methods whose tasks are not merged yet (#99, #100) answer TelemetryNotReady; every method refuses a malformed
// request.
func TestTelemetryMethodsAnswerNotReadyUntilFilled(t *testing.T) {
	notReady := map[string]bool{
		"CrownTelemetryTrigger": true, "CrownTelemetryRemoteChanges": true, "CrownTelemetryRemoteChangeResult": true,
		"CrownTelemetryRemoteHistory": true, "CrownTelemetrySendLog": true, "CrownTelemetryReportCrash": true,
	}
	handlers := Handlers()
	telemetry := telemetryHandlers()
	if len(telemetry) != 12 {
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
		if !notReady[name] {
			continue
		}
		// An empty payload is a valid request of every method.
		if _, err := handler(context.Background(), nil); !errors.Is(err, TelemetryNotReady) {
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
