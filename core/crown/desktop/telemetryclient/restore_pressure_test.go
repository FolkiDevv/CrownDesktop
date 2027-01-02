package telemetryclient

import (
	"context"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/api"
	desktop "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
	"google.golang.org/protobuf/proto"
)

// A withheld restore reply must not stall withdrawal, status reads or
// shutdown. Each sign denotes a complete synthetic roster from the owner.
func TestCompatRestorePressure(t *testing.T) {
	for _, tc := range []struct {
		name, changes, final string
		saved, initial       bool
	}{
		{"new", "", "enabled", false, true},
		{"new-withdraw", "-", "off", false, true},
		{"resume", "", "enabled", true, true},
		{"withdraw", "-", "farewell", true, true},
		{"rejoin", "-+", "enabled", true, true},
		{"full", "+++++++-", "farewell", true, true},
		{"overflow", "++++++++-", "cancel", true, true},
		{"close", "-", "close", true, true},
		{"bad-state", "", "invalid", true, true},
		{"off-grant", "+", "enabled", false, false},
		{"off-grant-withdraw", "+-", "off", false, false},
		{"off-burst", "+-+-+-+-", "off", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			device := func() *telemetry.Telemetry {
				return telemetry.NewAt(config(), time.Now, func() int64 { return 100 }, func() telemetry.NetContext { return telemetry.NetContext{} })
			}
			files := standFiles(t)
			roster := []telemetry.Subscription{own}
			if tc.saved {
				old := device()
				if !old.SetDevice(roster, telemetry.Device{}) {
					t.Fatal("setup")
				}
				_, data, err := old.ExportState(ctx, 0, 0)
				if tc.final == "invalid" {
					data = []byte("bad state")
				}
				if err != nil || files.Save(desktop.StateFile, data) != nil || files.Save(consentFile, []byte(active)) != nil {
					t.Fatal("state")
				}
			}
			if !tc.initial {
				roster = nil
			}
			s := &stand{t: t, device: device()}
			var trace []bool
			withdrawals := 0
			s.device.SetHooks(func(v telemetry.Transition) {
				if v == telemetry.TurnedOff {
					withdrawals++
					s.farewell.Store(true)
				}
			}, nil)
			held, reply := make(chan struct{}), make(chan struct{})
			call := func(ctx context.Context, method string, in, out proto.Message) error {
				if r, ok := in.(*api.TelemetrySetDeviceRequest); ok {
					trace = append(trace, len(r.Subscriptions) != 0)
				}
				err := s.call(ctx, method, in, out)
				if _, ok := in.(*api.TelemetryRestoreStateRequest); ok {
					close(held)
					select {
					case <-reply:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return err
			}
			c := newClient(ctx, Options{IsolatedStand: true, Call: call, Files: files, Device: telemetry.Device{AppVersion: "1.0.0"}, Subscriptions: roster}, config())
			bounded := func(name string, fn func()) {
				t.Helper()
				done := make(chan struct{})
				go func() { defer close(done); fn() }()
				select {
				case <-done:
				case <-time.After(1500 * time.Millisecond):
					t.Fatal("blocked", name)
				}
			}
			select {
			case <-held:
			case <-time.After(2 * time.Second):
				t.Fatal("restore")
			}
			if c.Registered() || s.device.DeviceSet() || s.device.Enabled() {
				t.Fatal("restore opened access")
			}
			bounded("owner updates", func() {
				for _, v := range tc.changes {
					var next []telemetry.Subscription
					if v == '+' {
						next = []telemetry.Subscription{own}
					}
					c.SubscriptionsChanged(next)
					if c.View().Runner || c.RunScores() != nil || c.StopAfterWithdrawal() {
						t.Error("early access")
					}
				}
			})
			if tc.final != "close" {
				if tc.final == "cancel" {
					select {
					case <-c.Done():
					case <-time.After(time.Second):
						t.Fatal("overflow did not retire client")
					}
				}
				close(reply)
				if tc.final == "invalid" || tc.final == "cancel" {
					select {
					case <-c.Done():
					case <-time.After(time.Second):
						t.Fatal("not stopped")
					}
				} else {
					view := waitFor(t, c, func(v View) bool { return v.Mode == tc.final || tc.final == "off" && v.Mode == "farewell" })
					if view.Mode != tc.final {
						t.Error("unexpected farewell for a grant withdrawn before registration")
					}
					if !c.Registered() || c.View().Runner != (tc.final == "enabled") {
						t.Error("registration")
					}
				}
			}
			bounded("shutdown", c.Close)
			t.Logf("TRACE case=%s registrations=%v withdrawals=%d", tc.name, trace, withdrawals)
			if c.Registered() || c.RunScores() != nil || c.View().Runner {
				t.Fatal("owner stayed active")
			}
			switch tc.final {
			case "close", "cancel", "invalid":
				if len(trace) != 0 || withdrawals != 0 || s.device.DeviceSet() {
					t.Fatal("dispatch after loss")
				}
			case "farewell":
				if !slices.Equal(trace, []bool{false}) || withdrawals != 1 {
					t.Fatal("withdrawal")
				}
			case "enabled":
				if tc.name == "rejoin" {
					if !slices.Equal(trace, []bool{false, true}) || withdrawals != 1 {
						t.Fatal("rejoin order")
					}
				} else if tc.name == "off-grant" {
					if !slices.Equal(trace, []bool{false, true}) || withdrawals != 0 {
						t.Fatal("lost fresh grant")
					}
				} else if !slices.Equal(trace, []bool{true}) || withdrawals != 0 {
					t.Fatal("first device")
				}
			case "off":
				if len(trace) == 0 || slices.Contains(trace, true) || withdrawals != 0 {
					t.Fatal("withdrawn grant was dispatched")
				}
			}
		})
	}
}
