package desktop

import (
	"context"
	"testing"

	"ThroneCore/crown/telemetry"
)

// This test never returns a binding, allocates a process or opens a socket.
// A changed build must be rejected before the launcher gets control.
func TestStandSessionBuild(t *testing.T) {
	w := clientFixture(t, telemetryOwnerDir(t))
	cfg := telemetry.Std().Config()
	const address = "https://127.0.0.1:4141"
	vector := telemetry.ParseConfig(address, telemetry.DomainHash("127.0.0.1"), "t1:Fa6iJsMWIvAlDibVT3nBVH8jUMf1faCZAWdHDh8RPGs")
	if len(vector.Keys) != 1 {
		t.Fatal("missing test key")
	}
	key := vector.Keys[0]
	wrong := key
	wrong.Key = append([]byte(nil), wrong.Key...)
	wrong.Key[0] ^= 1
	if standKeyMatches(vector.Keys, nil) || standKeyMatches(nil, &key) || standKeyMatches(vector.Keys, &wrong) ||
		standKeyMatches([]telemetry.Key{key, key}, &key) || !standKeyMatches(vector.Keys, &key) || !standKeyMatches(nil, nil) {
		t.Fatal("incorrect launch grant")
	}
	l := w.source.library
	calls := 0
	l.telemetryStand = func(context.Context) (*telemetryStandBinding, error) { calls++; return nil, errTelemetryPipe }
	if cfg.URL == address && len(cfg.Keys) == 1 && len(cfg.DomainHashes) == 1 && cfg.DomainHashes[0] == vector.DomainHashes[0] && cfg.Keys[0].Kid == key.Kid && string(cfg.Keys[0].Key) == string(key.Key) {
		w.openTelemetryStand(t.Context())
		if calls != 0 {
			t.Fatal("key authorized ordinary stand")
		}
		l.standChangeKey = &wrong
		w.openTelemetryStand(t.Context())
		if calls != 0 {
			t.Fatal("different key reached launcher")
		}
		l.standChangeKey = &key
		w.openTelemetryStand(t.Context())
		if calls != 1 || w.stand != nil {
			t.Fatal("incorrect signed launcher transition")
		}
		t.Log("matched explicit stand key only")
	} else if len(cfg.Keys) == 0 {
		l.standChangeKey = &key
		w.openTelemetryStand(t.Context())
		if calls != 0 || w.stand != nil {
			t.Fatal("stand launched without a matched build")
		}
	}
}
