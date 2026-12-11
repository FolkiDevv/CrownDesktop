package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/auto"
	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/prober"
	"ThroneCore/crown/regime"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/connection"
	"ThroneCore/gen"

	"google.golang.org/protobuf/proto"
)

// The connection events through the core's socket (#101): a build with the telemetry backend, an own subscription,
// a Start on an own server, a change of the Network verdict and a Stop leave connect_attempt, regime_change and
// session_end in the queue, shaped as the contract's fixtures.

// The envelope's keys (contract EventCommon), which the telemetry package stamps.
var envelopeKeys = []string{"id", "seq", "type", "t", "mono", "boot", "process", "net"}

// useTelemetry gives the test a core built with the telemetry backend and the own host example.org.
func useTelemetry(t *testing.T) {
	t.Helper()
	telemetry.ResetForTest("https://t.example.org", "example.org")
	connection.Std().ResetForTest(100 * time.Millisecond)
	t.Cleanup(func() {
		telemetry.ResetForTest("", "")
		connection.Std().ResetForTest(connection.RestartGrace)
	})
}

// useChangingWatcher makes a real watcher the core's, with the telemetry's hook as the core's own: every check finds
// what found holds now.
func useChangingWatcher(t *testing.T, found *atomic.Value) {
	t.Helper()
	reachable, timeout := regime.Reachable, regime.Timeout
	j := &journal{}
	w := auto.New(auto.Options{
		Network: testNetwork{},
		Probe: func(context.Context, netwatch.Handle, uint32, checkconfig.Config) prober.Result {
			if found.Load().(regime.Regime) == regime.Whitelist {
				return prober.Result{Allowed: []regime.ProbeOutcome{reachable, reachable}, Blocked: []regime.ProbeOutcome{timeout, timeout}}
			}
			return prober.Result{Allowed: []regime.ProbeOutcome{reachable, reachable}, Blocked: []regime.ProbeOutcome{reachable, reachable}}
		},
		Config:         func() checkconfig.Config { return api.CheckConfig() },
		Logf:           j.logf,
		OnRegimeChange: connection.Std().RegimeChanged,
	})
	previous := api.SetWatcher(w)
	t.Cleanup(func() {
		w.Detach()
		w.StopSession()
		api.SetWatcher(previous)
	})
}

// queued are the bodies in the core's queue, oldest first.
func queued(t *testing.T) []map[string]any {
	t.Helper()
	var bodies []map[string]any
	for _, e := range telemetry.Std().Pending(1000, 1<<22) {
		var body map[string]any
		if err := json.Unmarshal(e.Body, &body); err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, body)
	}
	return bodies
}

func ofType(bodies []map[string]any, eventType string) []map[string]any {
	var out []map[string]any
	for _, body := range bodies {
		if body["type"] == eventType {
			out = append(out, body)
		}
	}
	return out
}

func kind(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case float64:
		return "number"
	case string:
		return "string"
	case bool:
		return "bool"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	}
	return "?"
}

// assertLikeFixture: body has the keys of the contract's fixture name, each of the same JSON kind, the values of exact
// equal to the fixture's, and the envelope of an event of the core.
func assertLikeFixture(t *testing.T, name string, body map[string]any, exact ...string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "telemetry", "testdata", "contract", "fixtures", "events", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture map[string]any
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	keys := func(object map[string]any) []string {
		var out []string
		for key := range object {
			out = append(out, key)
		}
		slices.Sort(out)
		return out
	}
	if !slices.Equal(keys(body), keys(fixture)) {
		t.Fatalf("%s: keys %v, the fixture's %v", name, keys(body), keys(fixture))
	}
	for key, want := range fixture {
		if slices.Contains(envelopeKeys, key) && key != "type" {
			continue
		}
		if kind(body[key]) != kind(want) {
			t.Fatalf("%s.%s: %v, the fixture's %v", name, key, body[key], want)
		}
	}
	for _, key := range exact {
		if !reflect.DeepEqual(body[key], fixture[key]) {
			t.Fatalf("%s.%s: %v, the fixture's %v", name, key, body[key], fixture[key])
		}
	}
	if body["process"] != telemetry.ProcessCore || body["boot"] != float64(-1) || kind(body["net"]) != "object" {
		t.Fatalf("%s: the envelope of a core event: %v", name, body)
	}
}

func TestConnectionEventsThroughTheSocket(t *testing.T) {
	useTelemetry(t)
	checkURL = silentServer(t)
	var found atomic.Value
	found.Store(regime.Normal)
	useChangingWatcher(t, &found)
	c := serve(t)

	device := &api.TelemetrySetDeviceResponse{}
	if err := c.call(t, "CrownTelemetrySetDevice", &api.TelemetrySetDeviceRequest{
		Subscriptions: []*api.TelemetrySubscription{
			{Url: "https://example.org/api/sub/Ab12Cd34", Hwid: "HWID000000000001"},
			{Url: "https://foreign.example.net/sub/zz", Hwid: "HWID000000000002"},
		},
		AppVersion: "1.0.0-pre.3",
	}, device); err != nil || !device.Enabled {
		t.Fatalf("telemetry on: %v, %v", device.Enabled, err)
	}

	c.setMode(t, "auto", 1)
	// The server of the connection is "proxy", an own server; pool-1 is foreign.
	c.prepare(t, &api.PrepareStartRequest{
		OwnServers: []*api.OwnServer{{Tag: "proxy", Name: "Test Server A"}, {Tag: "pool-0", Name: "Test Server B"}},
		ServerTag:  "proxy",
	})
	if _, err := c.start(t); err != "" {
		t.Fatal(err)
	}
	// «Подключение»: the session's first check finds a normal network; then the network turns to whitelists.
	c.setSession(t, true)
	c.follow(t, func(s *api.AutoState) bool { return s.GetVerdict() == "normal" && !s.GetChecking() })
	found.Store(regime.Whitelist)
	if err := c.call(t, "CrownCheckNetwork", &api.CheckNetworkRequest{Reason: "test"}, &api.CheckNetworkResponse{}); err != nil {
		t.Fatal(err)
	}
	c.follow(t, func(s *api.AutoState) bool { return s.GetVerdict() == "whitelist" && !s.GetChecking() })
	c.stop(t)
	// No Start of a restart follows: the session ends after the grace.
	waitFor(t, func() bool { return len(ofType(queued(t), connection.SessionEndType)) == 1 })

	bodies := queued(t)
	var types []string
	for _, body := range bodies {
		types = append(types, body["type"].(string))
	}
	want := []string{"regime_change", "regime_change", "connect_attempt", "session_end"}
	if !slices.Equal(types, want) {
		t.Fatalf("queued %v, want %v", types, want)
	}
	regimes := ofType(bodies, connection.RegimeChangeType)
	if regimes[0]["from"] != "none" || regimes[0]["to"] != "normal" {
		t.Fatalf("the first verdict: %v", regimes[0])
	}
	assertLikeFixture(t, "regime_change", regimes[1], "type", "from", "to")
	attempt := ofType(bodies, connection.ConnectAttemptType)[0]
	// No check of the connection within the window: first_ok_ms is null, as in the fixture.
	assertLikeFixture(t, "connect_attempt", attempt, "type", "outcome", "server", "restore", "first_ok_ms")
	if attempt["mode"] != "manual" {
		t.Fatalf("the mode of a Start on one server: %v", attempt)
	}
	end := ofType(bodies, connection.SessionEndType)[0]
	assertLikeFixture(t, "session_end", end, "type", "reason")
	if end["restarts"] != float64(0) {
		t.Fatalf("restarts: %v", end)
	}
	for _, body := range bodies {
		raw, _ := json.Marshal(body)
		for _, trace := range []string{"foreign.example.net", "pool-1", "127.0.0.1", "Ab12Cd34", "HWID"} {
			if strings.Contains(string(raw), trace) {
				t.Fatalf("%s leaked: %s", trace, raw)
			}
		}
	}
}

// A Start that fails is a connect_attempt by the error's kind; its text, which names the config, never leaves.
func TestAFailedStartThroughTheSocket(t *testing.T) {
	useTelemetry(t)
	setSession(t, "Rule")
	c := serve(t)
	device := &api.TelemetrySetDeviceResponse{}
	if err := c.call(t, "CrownTelemetrySetDevice", &api.TelemetrySetDeviceRequest{
		Subscriptions: []*api.TelemetrySubscription{{Url: "https://example.org/api/sub/Ab12Cd34", Hwid: "HWID000000000001"}},
		AppVersion:    "1.0.0-pre.3",
	}, device); err != nil || !device.Enabled {
		t.Fatalf("telemetry on: %v, %v", device.Enabled, err)
	}
	c.prepare(t, &api.PrepareStartRequest{OwnServers: []*api.OwnServer{{Tag: "proxy", Name: "Test Server A"}}, ServerTag: "proxy"})
	var response gen.ErrorResp
	if err := c.call(t, "Start", &gen.LoadConfigReq{
		CoreConfig:       proto.String(`{"outbounds": [{"type": "direct", "tag": "proxy"}], "secret-203.0.113.77": 1`),
		NeedExtraProcess: proto.Bool(false),
		NeedXray:         proto.Bool(false),
	}, &response); err != nil || response.GetError() == "" {
		t.Fatalf("Start of a broken config: %v, %q", err, response.GetError())
	}
	attempts := ofType(queued(t), connection.ConnectAttemptType)
	if len(attempts) != 1 {
		t.Fatalf("attempts %v", queued(t))
	}
	assertLikeFixture(t, "connect_attempt.failed", attempts[0], "type", "outcome", "server", "mode", "restore")
	if attempts[0]["error_kind"] != connection.StartErrorKind(errors.New(response.GetError())) {
		t.Fatalf("kind %v", attempts[0])
	}
	raw, _ := json.Marshal(attempts[0])
	if strings.Contains(string(raw), "203.0.113.77") || strings.Contains(string(raw), "secret") {
		t.Fatalf("the error's text leaked: %s", raw)
	}
	// The Stop after a failed Start ends no session.
	c.stop(t)
	time.Sleep(300 * time.Millisecond)
	if ends := ofType(queued(t), connection.SessionEndType); len(ends) != 0 {
		t.Fatalf("session_end of no session: %v", ends)
	}
}

// A session stopped in one core ends in the next one: the client stores the state, starts the next core after the
// grace is over, gives the state back and then its device; the session_end leaves once telemetry can queue it.
func TestAStoppedSessionEndsInTheNextCore(t *testing.T) {
	useTelemetry(t)
	connection.Std().ResetForTest(time.Hour)
	checkURL = silentServer(t)
	c := serve(t)
	setDevice := func() {
		device := &api.TelemetrySetDeviceResponse{}
		if err := c.call(t, "CrownTelemetrySetDevice", &api.TelemetrySetDeviceRequest{
			Subscriptions: []*api.TelemetrySubscription{{Url: "https://example.org/api/sub/Ab12Cd34", Hwid: "HWID000000000001"}},
			AppVersion:    "1.0.0-pre.3",
		}, device); err != nil || !device.Enabled {
			t.Fatalf("telemetry on: %v, %v", device.Enabled, err)
		}
	}
	setDevice()
	c.prepare(t, &api.PrepareStartRequest{OwnServers: []*api.OwnServer{{Tag: "proxy", Name: "Test Server A"}}, ServerTag: "proxy"})
	if _, err := c.start(t); err != "" {
		t.Fatal(err)
	}
	c.stop(t)
	state := &api.TelemetryState{}
	if err := c.call(t, "CrownTelemetryExportState", &api.TelemetryExportStateRequest{}, state); err != nil || len(state.State) == 0 {
		t.Fatalf("state %d bytes, %v", len(state.State), err)
	}

	// The next core process, started after the grace.
	grace := 300 * time.Millisecond
	telemetry.ResetForTest("https://t.example.org", "example.org")
	connection.Std().ResetForTest(grace)
	time.Sleep(2 * grace)
	if err := c.call(t, "CrownTelemetryRestoreState", &api.TelemetryRestoreStateRequest{State: state.State},
		&api.TelemetryRestoreStateResponse{}); err != nil {
		t.Fatal(err)
	}
	setDevice()
	waitFor(t, func() bool { return len(ofType(queued(t), connection.SessionEndType)) == 1 })
	assertLikeFixture(t, "session_end", ofType(queued(t), connection.SessionEndType)[0], "type", "reason")
}
