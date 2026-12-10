package api

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestTelemetryMethodsAnswerNotReadyUntilFilled(t *testing.T) {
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
		// An empty payload is a valid request of every method.
		if _, err := handler(context.Background(), nil); !errors.Is(err, TelemetryNotReady) {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := handler(context.Background(), []byte{0xff}); err == nil || errors.Is(err, TelemetryNotReady) {
			t.Fatalf("%s took a malformed request: %v", name, err)
		}
	}
	if TelemetryNotReady.Error() != "telemetry: not ready" {
		t.Fatal(TelemetryNotReady)
	}
}
