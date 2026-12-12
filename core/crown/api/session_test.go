package api

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"ThroneCore/crown/auto"
	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/overlay"
	"ThroneCore/crown/regime"

	"google.golang.org/protobuf/proto"
)

// fakeWatcher records what the session asks of the watcher and answers State from what the test set.
type fakeWatcher struct {
	mu      sync.Mutex
	calls   []string
	mode    *regime.Mode
	rev     int64
	wlSrv   bool
	reasons []string
	running *auto.Running
	state   auto.State
	wanted  string
	since   time.Time
}

func (f *fakeWatcher) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeWatcher) StartSession() { f.record("StartSession") }
func (f *fakeWatcher) StopSession()  { f.record("StopSession") }
func (f *fakeWatcher) SetTrafficMode(mode *regime.Mode, revision int64, whitelistServerSelected bool) {
	f.record("SetTrafficMode")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mode, f.rev, f.wlSrv = mode, revision, whitelistServerSelected
}
func (f *fakeWatcher) RequestCheck(reason string) {
	f.record("RequestCheck")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reasons = append(f.reasons, reason)
}
func (f *fakeWatcher) State() auto.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}
func (f *fakeWatcher) setState(s auto.State) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state = s
}
func (f *fakeWatcher) Attach(r auto.Running) {
	f.record("Attach")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running = &r
}
func (f *fakeWatcher) Detach() { f.record("Detach") }
func (f *fakeWatcher) WantedMode() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.wanted
}
func (f *fakeWatcher) NetworkSince() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.since
}

func (f *fakeWatcher) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// useFake makes a fake the process's watcher for the test.
func useFake(t *testing.T) *fakeWatcher {
	t.Helper()
	fake := &fakeWatcher{wanted: overlay.ModeDefault}
	previous := SetWatcher(fake)
	t.Cleanup(func() { SetWatcher(previous) })
	return fake
}

func assertCalls(t *testing.T, fake *fakeWatcher, want ...string) {
	t.Helper()
	if got := fake.recorded(); !slices.Equal(got, want) {
		t.Fatalf("watcher calls %v, want %v", got, want)
	}
}

func TestSetSessionStartsAndEndsTheSession(t *testing.T) {
	fake := useFake(t)
	for _, active := range []bool{true, false} {
		if err := call(t, "CrownSetSession", &SetSessionRequest{Active: active}, &SetSessionResponse{}); err != nil {
			t.Fatal(err)
		}
	}
	assertCalls(t, fake, "StartSession", "StopSession")
}

func TestSetTrafficModeTellsTheWatcher(t *testing.T) {
	fake := useFake(t)
	for _, test := range []struct {
		mode string
		want *regime.Mode
	}{
		{"auto", new(regime.ModeAuto)},
		{"smart", new(regime.ModeSmart)},
		{"whitelist", new(regime.ModeWhitelist)},
		{"", nil},
	} {
		request := &SetTrafficModeRequest{Mode: test.mode, Revision: 42, WhitelistServerSelected: test.mode == "smart"}
		if err := call(t, "CrownSetTrafficMode", request, &SetTrafficModeResponse{}); err != nil {
			t.Fatal(err)
		}
		fake.mu.Lock()
		mode, revision, server := fake.mode, fake.rev, fake.wlSrv
		fake.mu.Unlock()
		if (mode == nil) != (test.want == nil) || mode != nil && *mode != *test.want {
			t.Fatalf("mode %q reached the watcher as %v", test.mode, mode)
		}
		if revision != 42 || server != (test.mode == "smart") {
			t.Fatalf("mode %q: revision %d, server for whitelists %v", test.mode, revision, server)
		}
	}
}

func TestSetTrafficModeRefusesAnUnknownMode(t *testing.T) {
	fake := useFake(t)
	err := call(t, "CrownSetTrafficMode", &SetTrafficModeRequest{Mode: "Auto"}, &SetTrafficModeResponse{})
	if err == nil || !strings.Contains(err.Error(), `"Auto"`) {
		t.Fatalf("error %v", err)
	}
	assertCalls(t, fake)
}

func TestCheckNetworkEscapesTheReason(t *testing.T) {
	fake := useFake(t)
	for _, reason := range []string{
		"пользователь выбрал «Авто»",
		"line\nforged: crown auto: rules of «Авто» Rule -> whitelist",
		strings.Repeat("я", 100),
	} {
		if err := call(t, "CrownCheckNetwork", &CheckNetworkRequest{Reason: reason}, &CheckNetworkResponse{}); err != nil {
			t.Fatal(err)
		}
	}
	fake.mu.Lock()
	reasons := slices.Clone(fake.reasons)
	fake.mu.Unlock()
	if reasons[0] != `client: "пользователь выбрал «Авто»"` {
		t.Fatalf("plain reason %s", reasons[0])
	}
	if strings.ContainsAny(reasons[1], "\n\r") || !strings.Contains(reasons[1], `line\nforged`) {
		t.Fatalf("a line break reached the journal: %s", reasons[1])
	}
	// 64 two-byte runes fit in 128 bytes; the cut is on a rune boundary.
	if want := `client: "` + strings.Repeat("я", 64) + `"`; reasons[2] != want {
		t.Fatalf("long reason %s", reasons[2])
	}
	assertCalls(t, fake, "RequestCheck", "RequestCheck", "RequestCheck")
}

func TestCheckNetworkCutsAReasonMidRune(t *testing.T) {
	// 127 bytes, then a two-byte rune across the limit: the half rune is dropped.
	reason := strings.Repeat("a", 127) + "я"
	if got, want := clientReason(reason), `client: "`+strings.Repeat("a", 127)+`"`; got != want {
		t.Fatalf("%s, want %s", got, want)
	}
}

func queryState(t *testing.T, request *QueryAutoStateRequest) *AutoState {
	t.Helper()
	var state AutoState
	if err := call(t, "CrownQueryAutoState", request, &state); err != nil {
		t.Fatal(err)
	}
	return &state
}

func TestQueryAutoStateGivesEveryFieldInUnixMs(t *testing.T) {
	fake := useFake(t)
	whitelist := regime.Whitelist
	verdictAt := time.UnixMilli(1_700_000_001_000)
	checkAt := time.UnixMilli(1_700_000_000_500)
	since := time.UnixMilli(1_700_000_000_000)
	fake.setState(auto.State{
		Session: true, Network: netwatch.Handle(3), Cellular: true,
		Verdict: &whitelist, VerdictAt: verdictAt,
		Held: true, WhitelistRules: true, WhitelistSelector: "proxy-whitelist", WantedMode: overlay.ModeWhitelist,
		Checking: true, LastCheckAt: checkAt, LastCheckReason: "network changed",
		NetworkSince: since, ZoneUse: regime.ZoneServer, Warn: true, NetworkUnusable: true, ConfigVersion: 9,
	})
	state := queryState(t, &QueryAutoStateRequest{})
	want := &AutoState{
		Revision: state.Revision, Session: true, Network: 3, Cellular: true,
		Verdict: "whitelist", VerdictAtMs: 1_700_000_001_000,
		Held: true, WhitelistRules: true, WhitelistSelector: "proxy-whitelist", WantedMode: "whitelist",
		Checking: true, LastCheckAtMs: 1_700_000_000_500, LastCheckReason: "network changed",
		NetworkSinceMs: 1_700_000_000_000, ZoneUse: "server", Warn: true, NetworkUnusable: true, ConfigVersion: 9,
	}
	if !equalState(state, want) {
		t.Fatalf("state %v, want %v", state, want)
	}
}

func TestQueryAutoStateOfNothingYet(t *testing.T) {
	fake := useFake(t)
	fake.setState(auto.State{WantedMode: overlay.ModeDefault, ConfigVersion: 2})
	state := queryState(t, &QueryAutoStateRequest{})
	if state.GetVerdict() != "" || state.GetVerdictAtMs() != 0 || state.GetLastCheckAtMs() != 0 ||
		state.GetNetworkSinceMs() != 0 || state.GetSession() || state.GetWantedMode() != "Rule" {
		t.Fatalf("state %v", state)
	}
}

// The revision stays while the state does and changes with any field.
func TestQueryAutoStateRevision(t *testing.T) {
	fake := useFake(t)
	first := queryState(t, &QueryAutoStateRequest{})
	if again := queryState(t, &QueryAutoStateRequest{}); again.Revision != first.Revision {
		t.Fatalf("the same state got revisions %d and %d", first.Revision, again.Revision)
	}
	fake.setState(auto.State{Checking: true})
	changed := queryState(t, &QueryAutoStateRequest{})
	if changed.Revision == first.Revision || !changed.Checking {
		t.Fatalf("after a change: %v (revision before %d)", changed, first.Revision)
	}
}

// A long poll answers once the state changes, and at once when the client's revision is not the current one.
func TestQueryAutoStateWaitsForAChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := useFake(t)
		current := queryState(t, &QueryAutoStateRequest{})
		start := time.Now()
		go func() {
			time.Sleep(3 * time.Second)
			fake.setState(auto.State{Session: true})
		}()
		state := queryState(t, &QueryAutoStateRequest{KnownRevision: current.Revision, WaitMs: 10_000})
		if !state.Session || state.Revision == current.Revision {
			t.Fatalf("after the wait: %v", state)
		}
		if waited := time.Since(start); waited < 3*time.Second || waited > 3*time.Second+stateStep {
			t.Fatalf("answered after %v, the change came after 3 s", waited)
		}
		start = time.Now()
		if stale := queryState(t, &QueryAutoStateRequest{KnownRevision: current.Revision, WaitMs: 10_000}); stale.Revision != state.Revision {
			t.Fatalf("a stale revision got %v", stale)
		}
		if waited := time.Since(start); waited != 0 {
			t.Fatalf("a stale revision waited %v", waited)
		}
	})
}

// Without a change the long poll answers the same state after wait_ms, at most MaxStateWait.
func TestQueryAutoStateWaitRunsOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		useFake(t)
		current := queryState(t, &QueryAutoStateRequest{})
		for _, test := range []struct {
			waitMs int32
			want   time.Duration
		}{{1500, 1500 * time.Millisecond}, {600_000, MaxStateWait}} {
			start := time.Now()
			state := queryState(t, &QueryAutoStateRequest{KnownRevision: current.Revision, WaitMs: test.waitMs})
			if waited := time.Since(start); waited != test.want {
				t.Fatalf("wait_ms %d answered after %v", test.waitMs, waited)
			}
			if state.Revision != current.Revision {
				t.Fatalf("revision moved without a change: %v", state)
			}
		}
	})
}

func TestRefreshCheckConfigWithoutDataDirectory(t *testing.T) {
	useStore(t, nil)
	if err := call(t, "CrownRefreshCheckConfig", &RefreshCheckConfigRequest{}, &RefreshCheckConfigResponse{}); err == nil {
		t.Fatal("refreshed without a store")
	}
}

func TestRefreshCheckConfigGivesTheNewVersion(t *testing.T) {
	bundled, err := os.ReadFile("../checkconfig/config.json")
	if err != nil {
		t.Fatal(err)
	}
	newer := regexp.MustCompile(`"version": *\d+`).ReplaceAll(bundled, []byte(`"version": 99`))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(newer) }))
	t.Cleanup(server.Close)
	s := checkconfig.NewStore(dataDir(t))
	s.URL = server.URL
	useStore(t, s)
	var response RefreshCheckConfigResponse
	if err := call(t, "CrownRefreshCheckConfig", &RefreshCheckConfigRequest{}, &response); err != nil {
		t.Fatal(err)
	}
	if response.Version != 99 || CheckConfig().Version != 99 {
		t.Fatalf("refreshed to %d, in effect %d", response.Version, CheckConfig().Version)
	}
}

func TestRefreshCheckConfigFailureIsTheCallsError(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	s := checkconfig.NewStore(dataDir(t))
	s.URL = server.URL
	useStore(t, s)
	err := call(t, "CrownRefreshCheckConfig", &RefreshCheckConfigRequest{}, &RefreshCheckConfigResponse{})
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("error %v", err)
	}
	if CheckConfig().Version != checkconfig.Bundled().Version {
		t.Fatal("a failed download changed the configuration in effect")
	}
}

func useStore(t *testing.T, s *checkconfig.Store) {
	t.Helper()
	wiringAccess.Lock()
	previous := store
	store = s
	wiringAccess.Unlock()
	t.Cleanup(func() {
		wiringAccess.Lock()
		store = previous
		wiringAccess.Unlock()
	})
}

// The providers of a Start read the watcher.
func TestStartProvidersReadTheWatcher(t *testing.T) {
	fake := useFake(t)
	since := time.Now().Add(-time.Minute)
	fake.mu.Lock()
	fake.wanted, fake.since = overlay.ModeWhitelist, since
	fake.mu.Unlock()
	if InitialMode() != overlay.ModeWhitelist || !NetworkSince().Equal(since) {
		t.Fatalf("InitialMode %q, NetworkSince %v", InitialMode(), NetworkSince())
	}
}

// The core's hooks: a started core goes to the watcher with the prepared selector tags and the mark; a stop detaches
// it before the session ends; a failed start ends the session.
func TestCoreHooks(t *testing.T) {
	fake := useFake(t)
	forget(t)
	request := overlayRequest()
	request.AutoSelectorTag, request.AutoWhitelistSelectorTag = "Авто", "Авто · белые списки"
	prepare(t, request)
	start := TakeStart()
	start.whitelistSelector = "Авто-whitelist"
	CoreStarted(context.Background(), 0x2023, start)
	fake.mu.Lock()
	running := *fake.running
	fake.mu.Unlock()
	if running.AutoTag != "Авто" || running.AutoWhitelistTag != "Авто · белые списки" || running.WhitelistSelector != "Авто-whitelist" ||
		running.Mark != 0x2023 || running.Core == nil {
		t.Fatalf("attached %+v", running)
	}
	// «Починка» asks DNS through the running core and gets past its Tun.
	if box, mark := runningCore(); box == nil || mark != 0x2023 {
		t.Fatalf("running core %v, mark %#x", box, mark)
	}
	// A core with a default outbound gave the store its dialer; Stop takes it back.
	wiringAccess.Lock()
	coreDialer = checkconfig.DialFunc(func(context.Context, string, string) (net.Conn, error) { return nil, nil })
	wiringAccess.Unlock()
	CoreStopping()
	StartFailed(nil)
	assertCalls(t, fake, "Attach", "Detach", "StopSession", "StopSession")
	if currentDialer() != nil {
		t.Fatal("the stopped core still dials the check configuration")
	}
	if box, mark := runningCore(); box != nil || mark != 0 {
		t.Fatalf("the stopped core is still running for «Починка»: %v, mark %#x", box, mark)
	}

	// A Start without CrownPrepareStart: no managed selectors.
	CoreStarted(context.Background(), 0, nil)
	fake.mu.Lock()
	running = *fake.running
	fake.mu.Unlock()
	if running.AutoTag != "" || running.AutoWhitelistTag != "" {
		t.Fatalf("attached %+v", running)
	}
	// The core of this test does not run on for the tests after it.
	wiringAccess.Lock()
	coreBox, coreMark = nil, 0
	wiringAccess.Unlock()
}

func equalState(a, b *AutoState) bool {
	return proto.Equal(a, b)
}

// dataDir is a directory for the store's copy, removed at the end as far as Windows lets: a file just renamed into it
// can be held for a moment by the indexer or the antivirus, which would fail t.TempDir's cleanup.
func dataDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "crown-api-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 10 {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	return dir
}

// An elevated core keeps the downloaded check configuration in memory: nothing is written under the data directory,
// where a junction planted by the user would steer the write.
func TestElevatedCoreWritesNothingUnderTheDataDirectory(t *testing.T) {
	bundled, err := os.ReadFile("../checkconfig/config.json")
	if err != nil {
		t.Fatal(err)
	}
	newer := regexp.MustCompile(`"version": *\d+`).ReplaceAll(bundled, []byte(`"version": 99`))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(newer) }))
	t.Cleanup(server.Close)
	dir := dataDir(t)
	for _, elevated := range []bool{true, false} {
		s := newStore(dir, elevated)
		s.URL = server.URL
		if err := s.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if wrote := len(entries) > 0; wrote == elevated || s.Current().Version != 99 {
			t.Fatalf("elevated %v: wrote %v, version in effect %d", elevated, wrote, s.Current().Version)
		}
	}
}
