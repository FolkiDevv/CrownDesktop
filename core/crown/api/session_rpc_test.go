package api_test

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/auto"
	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/prober"
	"ThroneCore/crown/regime"
	"ThroneCore/gen"

	"google.golang.org/protobuf/proto"
)

// The «Авто» session through the core's socket, with the real watcher (core/crown/auto) on a fake physical network
// whose checks find what the test says: the client starts the session, reads the verdict, switches the traffic mode
// of the running core without a restart, and Stop ends the session.

// testNetwork is one physical network that never changes.
type testNetwork struct{}

func (testNetwork) Current() netwatch.Network {
	return netwatch.Network{Handle: 1, Name: "test", Index: 1}
}
func (testNetwork) Subscribe(func(netwatch.Event)) func() { return func() {} }
func (testNetwork) Cellular(netwatch.Handle) bool         { return false }

// journal keeps the watcher's lines.
type journal struct {
	mu    sync.Mutex
	lines []string
}

func (j *journal) logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	log.Print(line)
	j.mu.Lock()
	defer j.mu.Unlock()
	j.lines = append(j.lines, line)
}

func (j *journal) all() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.lines)
}

// useWatcher makes a real watcher the core's for the test; every check of its network finds found.
func useWatcher(t *testing.T, found regime.Regime) (*auto.Watcher, *journal) {
	t.Helper()
	var result prober.Result
	reachable, timeout := regime.Reachable, regime.Timeout
	switch found {
	case regime.Whitelist:
		result = prober.Result{Allowed: []regime.ProbeOutcome{reachable, reachable}, Blocked: []regime.ProbeOutcome{timeout, timeout}}
	case regime.Normal:
		result = prober.Result{Allowed: []regime.ProbeOutcome{reachable, reachable}, Blocked: []regime.ProbeOutcome{reachable, reachable}}
	default:
		t.Fatalf("no check finds %s", found)
	}
	j := &journal{}
	w := auto.New(auto.Options{
		Network: testNetwork{},
		Probe: func(context.Context, netwatch.Handle, uint32, checkconfig.Config) prober.Result {
			return result
		},
		Config: func() checkconfig.Config { return api.CheckConfig() },
		Logf:   j.logf,
	})
	previous := api.SetWatcher(w)
	t.Cleanup(func() {
		w.Detach()
		w.StopSession()
		api.SetWatcher(previous)
	})
	return w, j
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (c *client) state(t *testing.T, request *api.QueryAutoStateRequest) *api.AutoState {
	t.Helper()
	var state api.AutoState
	if err := c.call(t, "CrownQueryAutoState", request, &state); err != nil {
		t.Fatal(err)
	}
	return &state
}

// follow long-polls the state, as a client thread would, until condition holds.
func (c *client) follow(t *testing.T, condition func(*api.AutoState) bool) *api.AutoState {
	t.Helper()
	state := c.state(t, &api.QueryAutoStateRequest{})
	deadline := time.Now().Add(10 * time.Second)
	for !condition(state) {
		if time.Now().After(deadline) {
			t.Fatalf("the state never came: %v", state)
		}
		state = c.state(t, &api.QueryAutoStateRequest{KnownRevision: state.GetRevision(), WaitMs: 2000})
	}
	return state
}

func (c *client) setSession(t *testing.T, active bool) {
	t.Helper()
	if err := c.call(t, "CrownSetSession", &api.SetSessionRequest{Active: active}, &api.SetSessionResponse{}); err != nil {
		t.Fatal(err)
	}
}

func (c *client) setMode(t *testing.T, mode string, revision int64) {
	t.Helper()
	request := &api.SetTrafficModeRequest{Mode: mode, Revision: revision}
	if err := c.call(t, "CrownSetTrafficMode", request, &api.SetTrafficModeResponse{}); err != nil {
		t.Fatal(err)
	}
}

func (c *client) stop(t *testing.T) {
	t.Helper()
	var response gen.ErrorResp
	if err := c.call(t, "Stop", &gen.EmptyReq{}, &response); err != nil {
		t.Fatal(err)
	}
	if response.GetError() != "" {
		t.Fatal(response.GetError())
	}
}

// The whole session: «Подключение» checks the network before the core starts, the core starts in the mode the
// verdict asks for, the traffic mode switches the running core's rules both ways without a restart, a check asked for
// with a hostile reason stays one line of the journal, and Stop ends the session.
func TestAutoSessionThroughTheSocket(t *testing.T) {
	setSession(t, "Rule")
	_, j := useWatcher(t, regime.Whitelist)
	c := serve(t)

	c.setMode(t, "auto", 1)
	c.setSession(t, true)
	state := c.follow(t, func(s *api.AutoState) bool { return s.GetVerdict() != "" && !s.GetChecking() })
	if !state.GetSession() || state.GetNetwork() != 1 || state.GetVerdict() != "whitelist" ||
		state.GetWantedMode() != "whitelist" || state.GetWhitelistRules() || state.GetVerdictAtMs() == 0 ||
		state.GetLastCheckReason() != "session started" || state.GetNetworkSinceMs() == 0 {
		t.Fatalf("connecting: %v", state)
	}

	request := overlayRequest()
	request.AutoSelectorTag = "Авто"
	c.prepare(t, request)
	port, err := c.start(t)
	if err != "" {
		t.Fatal(err)
	}
	if outbound, index := c.route(t, "profile.example", "203.0.113.5"); outbound != "proxy" || index != 2 {
		t.Fatalf("started in whitelist: %s by rule %d", outbound, index)
	}
	if state = c.state(t, &api.QueryAutoStateRequest{}); !state.GetWhitelistRules() {
		t.Fatalf("the core runs: %v", state)
	}

	// «Умный»: the profile routes again, on the same core.
	c.setMode(t, "smart", 2)
	if outbound, index := c.route(t, "profile.example", "203.0.113.5"); outbound != "direct" || index != 3 {
		t.Fatalf("after «Умный»: %s by rule %d", outbound, index)
	}
	if state = c.state(t, &api.QueryAutoStateRequest{}); state.GetWhitelistRules() || state.GetWantedMode() != "Rule" {
		t.Fatalf("after «Умный»: %v", state)
	}
	// Back to «Авто»: the whitelist rules again, still the same core.
	c.setMode(t, "auto", 3)
	if outbound, index := c.route(t, "profile.example", "203.0.113.5"); outbound != "proxy" || index != 2 {
		t.Fatalf("back in «Авто»: %s by rule %d", outbound, index)
	}
	if !listening(port) {
		t.Fatal("the mode switch restarted the core")
	}
	restarts := 0
	for _, line := range j.all() {
		if strings.HasPrefix(line, "crown auto: core started") {
			restarts++
		}
	}
	if restarts != 1 {
		t.Fatalf("the core started %d times", restarts)
	}

	before := c.state(t, &api.QueryAutoStateRequest{}).GetLastCheckAtMs()
	reason := "user chose «Авто»\ncrown auto: forged line"
	if err := c.call(t, "CrownCheckNetwork", &api.CheckNetworkRequest{Reason: reason}, &api.CheckNetworkResponse{}); err != nil {
		t.Fatal(err)
	}
	state = c.follow(t, func(s *api.AutoState) bool { return s.GetLastCheckAtMs() != before && !s.GetChecking() })
	if want := `client: "user chose «Авто»\ncrown auto: forged line"`; state.GetLastCheckReason() != want {
		t.Fatalf("reason %q", state.GetLastCheckReason())
	}
	for _, line := range j.all() {
		if strings.ContainsAny(line, "\r\n") {
			t.Fatalf("a journal line breaks: %q", line)
		}
	}

	c.stop(t)
	if state = c.state(t, &api.QueryAutoStateRequest{}); state.GetSession() || state.GetWhitelistRules() || state.GetChecking() {
		t.Fatalf("after Stop: %v", state)
	}
}

// Stop ends the session even without a core: the client may have gone to «Подключение» and never got to Start.
func TestStopEndsTheSession(t *testing.T) {
	setSession(t, "Rule")
	useWatcher(t, regime.Normal)
	c := serve(t)
	c.setSession(t, true)
	if state := c.state(t, &api.QueryAutoStateRequest{}); !state.GetSession() {
		t.Fatalf("after CrownSetSession: %v", state)
	}
	c.stop(t)
	if state := c.state(t, &api.QueryAutoStateRequest{}); state.GetSession() {
		t.Fatalf("after Stop: %v", state)
	}
}

// A Start that fails ends the session; the client's CrownSetSession(false) after it changes nothing.
func TestFailedStartEndsTheSession(t *testing.T) {
	setSession(t, "Rule")
	useWatcher(t, regime.Normal)
	c := serve(t)
	c.setSession(t, true)
	var response gen.ErrorResp
	err := c.call(t, "Start", &gen.LoadConfigReq{
		CoreConfig:       proto.String("{not a config"),
		NeedExtraProcess: proto.Bool(false),
		NeedXray:         proto.Bool(false),
	}, &response)
	if err != nil || response.GetError() == "" {
		t.Fatalf("Start of a broken config: %v, %q", err, response.GetError())
	}
	if state := c.state(t, &api.QueryAutoStateRequest{}); state.GetSession() {
		t.Fatalf("after the failed Start: %v", state)
	}
	before := c.state(t, &api.QueryAutoStateRequest{})
	c.setSession(t, false)
	if after := c.state(t, &api.QueryAutoStateRequest{}); after.GetSession() || after.GetRevision() != before.GetRevision() {
		t.Fatalf("CrownSetSession(false) after the failed Start: %v, before %v", after, before)
	}
}

// A Start refused because a core runs keeps that core's session.
func TestRefusedStartKeepsTheSession(t *testing.T) {
	setSession(t, "Rule")
	useWatcher(t, regime.Normal)
	c := serve(t)
	c.setSession(t, true)
	if _, err := c.start(t); err != "" {
		t.Fatal(err)
	}
	if _, err := c.start(t); !strings.Contains(err, "already started") {
		t.Fatalf("second Start: %q", err)
	}
	if state := c.state(t, &api.QueryAutoStateRequest{}); !state.GetSession() {
		t.Fatalf("the refused Start ended the session: %v", state)
	}
}
