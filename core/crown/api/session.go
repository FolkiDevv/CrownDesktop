package api

import (
	"context"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"ThroneCore/crown/auto"
	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/regime"
	"ThroneCore/crown/routing"
	"ThroneCore/crown/selector/crownauto"
	"ThroneCore/crown/telemetry/connection"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/protocol/group"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/service"
	"google.golang.org/protobuf/proto"
)

// The «Авто» session on the socket (FolkiDevv/CrownDesktop#31): the client starts and ends the session, tells the
// traffic mode, asks for checks and reads the watcher's state; the core's Start and Stop hand the running core to the
// watcher (CoreStarted, CoreStopping) and end the session on a failure or a stop.

// Watcher is what the session asks of the «Авто» watcher (auto.Watcher).
type Watcher interface {
	StartSession()
	StopSession()
	SetTrafficMode(mode *regime.Mode, revision int64, whitelistServerSelected bool)
	RequestCheck(reason string)
	State() auto.State
	// Attach and Detach: see auto.Watcher.
	Attach(r auto.Running)
	Detach()
	WantedMode() string
	NetworkSince() time.Time
}

const (
	// MaxStateWait caps the long poll of CrownQueryAutoState, under the client's 30-second call timeout.
	MaxStateWait = 20 * time.Second
	// stateStep is how often a long poll looks at the watcher's state.
	stateStep = 200 * time.Millisecond
	// maxReasonBytes bounds the client's reason of a check, in the journal and the state.
	maxReasonBytes = 128
)

var (
	wiringAccess sync.Mutex
	watcher      Watcher
	store        *checkconfig.Store
	// routingStore holds the list of «Сервисы маршрутизации» (core/crown/routing), set up like store.
	routingStore *routing.Store
	// coreDialer is the running core's default outbound, nil while none runs: the check configuration downloads the
	// way the apps' traffic goes, since a whitelist can close GitHub.
	coreDialer checkconfig.DialFunc
	// coreBox is the running core's box context and coreMark its Tun's output mark under auto_redirect (0: none); nil
	// and 0 while none runs. «Починка» asks DNS through it and gets past its Tun.
	coreBox  context.Context
	coreMark uint32
	// coreOptionalSets are the service rule sets the running core's Start made optional, by tag, with the IDs of their
	// services (routing.MarkOptional); nil while none runs.
	coreOptionalSets map[string][]string

	tracker stateTracker
)

// Setup starts the session's side of the core process, before it serves the socket (core/main.go): the check
// configuration and the list of «Сервисы маршрутизации» are refreshed now and every 12 hours in the background, and
// their downloaded copies are kept under dataDir, the directory the client gives the core as XRAY_LOCATION_ASSET; in
// memory for an elevated core or without dataDir (newStore).
func Setup(dataDir string) {
	elevated := privileged()
	s := newStore(dataDir, elevated)
	r := newRoutingStore(dataDir, elevated)
	wiringAccess.Lock()
	store, routingStore = s, r
	wiringAccess.Unlock()
	go s.Run(context.Background())
	go r.Run(context.Background())
	crownauto.SetNetworkSource(netwatchSource{})
}

// newStore keeps the downloaded copy under dataDir, or in memory only without dataDir or in an elevated core: the
// user can change their data directory, so a junction or a symlink there would steer an elevated write anywhere.
func newStore(dataDir string, elevated bool) *checkconfig.Store {
	var s *checkconfig.Store
	switch {
	case elevated:
		log.Println("crown api: the core runs elevated, the downloaded check configuration stays in memory")
		s = checkconfig.NewMemoryStore()
	case dataDir == "":
		log.Println("crown api: no data directory, the downloaded check configuration stays in memory")
		s = checkconfig.NewMemoryStore()
	default:
		s = checkconfig.NewStore(dataDir)
	}
	s.Dialer = currentDialer
	s.Log = func(format string, args ...any) { log.Printf("crown api: "+format, args...) }
	return s
}

// newRoutingStore is newStore for the list of «Сервисы маршрутизации»: on disk under dataDir, in memory in an
// elevated core or without dataDir, downloading the way the apps' traffic goes.
func newRoutingStore(dataDir string, elevated bool) *routing.Store {
	var s *routing.Store
	if elevated || dataDir == "" {
		s = routing.NewMemoryStore()
	} else {
		s = routing.NewStore(dataDir)
	}
	s.Dialer = currentDialer
	s.Log = func(format string, args ...any) { log.Printf("crown api: "+format, args...) }
	return s
}

// SetWatcher replaces the «Авто» watcher, for tests: nil makes a new real one on next use. It returns the one before.
func SetWatcher(w Watcher) (previous Watcher) {
	wiringAccess.Lock()
	previous, watcher = watcher, w
	wiringAccess.Unlock()
	// After wiringAccess: observe takes tracker.access first and reaches wiringAccess through the watcher's state.
	tracker.reset()
	return previous
}

// currentWatcher is the process's watcher, made on first use: it watches nothing until a session starts.
func currentWatcher() Watcher {
	wiringAccess.Lock()
	defer wiringAccess.Unlock()
	if watcher == nil {
		watcher = auto.New(auto.Options{
			Config:         func() checkconfig.Config { return CheckConfig() },
			OnRegimeChange: connection.Std().RegimeChanged,
		})
	}
	return watcher
}

func currentStore() *checkconfig.Store {
	wiringAccess.Lock()
	defer wiringAccess.Unlock()
	return store
}

func currentDialer() checkconfig.DialFunc {
	wiringAccess.Lock()
	defer wiringAccess.Unlock()
	return coreDialer
}

func currentRoutingStore() *routing.Store {
	wiringAccess.Lock()
	defer wiringAccess.Unlock()
	return routingStore
}

// storedRoutingServices is the list in effect: the store's after Setup, the bundled one before.
func storedRoutingServices() routing.List {
	if s := currentRoutingStore(); s != nil {
		return s.Current()
	}
	return routing.Bundled()
}

// storedConfig is the configuration in effect: the store's after Setup, the bundled one before.
func storedConfig() checkconfig.Config {
	if s := currentStore(); s != nil {
		return s.Current()
	}
	return checkconfig.Bundled()
}

// CoreStarted hands the core that Start started, whose context is ctx, to the watcher, which sets it to the clash mode
// the session asks for now (auto.Watcher.Attach). mark is the Tun's output mark under auto_redirect, 0 for none; start
// is what CrownPrepareStart asked of this Start, nil for nothing. The check configuration then downloads through the
// core's default outbound.
func CoreStarted(ctx context.Context, mark uint32, start *Start) {
	running := auto.Running{Core: auto.BoxCore(ctx), Mark: mark}
	if start != nil {
		running.AutoTag, running.AutoWhitelistTag = start.autoTag, start.autoWhitelistTag
		running.WhitelistSelector = start.whitelistSelector
	}
	var dial checkconfig.DialFunc
	if outbounds := service.FromContext[adapter.OutboundManager](ctx); outbounds != nil {
		if outbound := outbounds.Default(); outbound != nil {
			dial = checkconfig.ThroughDialer(outbound)
		}
	}
	var optionalSets map[string][]string
	if start != nil {
		optionalSets = start.optionalSets
	}
	wiringAccess.Lock()
	coreDialer = dial
	coreBox, coreMark = ctx, mark
	coreOptionalSets = optionalSets
	wiringAccess.Unlock()
	currentWatcher().Attach(running)
	var selector connection.Selector
	if start != nil && start.telemetry.Auto {
		selector = autoSelector(running.Core, start.telemetry.ServerTag, start.whitelistSelector, func() bool {
			return currentWatcher().State().WhitelistRules
		})
	}
	connection.Std().Connected(selector)
}

// autoSelector reads the «Авто» selector tag of core for telemetry; while whitelistRules says the core routes by the
// whitelist rules, their copy of «Авто» whitelistTag instead, which carries the traffic then ("" for none).
func autoSelector(core auto.Core, tag, whitelistTag string, whitelistRules func() bool) connection.Selector {
	return func() (group.AutoSelectorStatus, bool) {
		want := tag
		if whitelistTag != "" && whitelistRules() {
			want = whitelistTag
		}
		for _, status := range core.Selectors() {
			if status.Tag == want {
				return status, true
			}
		}
		return group.AutoSelectorStatus{}, false
	}
}

// CurrentTested is a URL test of the running core's outbound tag: ms the delay, or failed with errText. Telemetry takes
// a success as the connection's first good check and an own server's result as a measurement, never errText itself.
func CurrentTested(tag string, ms int, errText string) {
	connection.Std().Tested(tag, ms, errText)
}

// StartFailed ends the session after a Start that failed with err: the client may not get to say it. Telemetry takes
// the kind of err, never its text.
func StartFailed(err error) {
	currentWatcher().StopSession()
	connection.Std().StartFailed(err)
}

// CoreStopping is Stop, before the core closes: the watcher lets the core go and the session ends. It waits for a
// switch of the clash mode in flight, so the caller must not hold a lock the core needs to close its connections.
func CoreStopping() {
	wiringAccess.Lock()
	coreDialer = nil
	coreBox, coreMark = nil, 0
	coreOptionalSets = nil
	wiringAccess.Unlock()
	w := currentWatcher()
	w.Detach()
	w.StopSession()
	connection.Std().Stopped()
}

// SetSession answers CrownSetSession.
func SetSession(_ context.Context, request *SetSessionRequest) (*SetSessionResponse, error) {
	if request.GetActive() {
		currentWatcher().StartSession()
	} else {
		currentWatcher().StopSession()
	}
	return &SetSessionResponse{}, nil
}

// SetTrafficMode answers CrownSetTrafficMode.
func SetTrafficMode(_ context.Context, request *SetTrafficModeRequest) (*SetTrafficModeResponse, error) {
	var mode *regime.Mode
	switch m := regime.Mode(request.GetMode()); m {
	case "":
	case regime.ModeAuto, regime.ModeSmart, regime.ModeWhitelist:
		mode = &m
	default:
		return nil, E.New("crown set traffic mode: unknown mode ", strconv.Quote(request.GetMode()))
	}
	currentWatcher().SetTrafficMode(mode, request.GetRevision(), request.GetWhitelistServerSelected())
	return &SetTrafficModeResponse{}, nil
}

// CheckNetwork answers CrownCheckNetwork.
func CheckNetwork(_ context.Context, request *CheckNetworkRequest) (*CheckNetworkResponse, error) {
	currentWatcher().RequestCheck(clientReason(request.GetReason()))
	return &CheckNetworkResponse{}, nil
}

// clientReason makes the client's reason safe for the journal: at most maxReasonBytes of it, quoted, so no line break
// or control character of the client reaches the log.
func clientReason(reason string) string {
	if len(reason) > maxReasonBytes {
		reason = strings.ToValidUTF8(reason[:maxReasonBytes], "")
	}
	return "client: " + strconv.Quote(reason)
}

// QueryAutoState answers CrownQueryAutoState.
func QueryAutoState(ctx context.Context, request *QueryAutoStateRequest) (*AutoState, error) {
	w := currentWatcher()
	state := tracker.observe(w)
	wait := min(time.Duration(request.GetWaitMs())*time.Millisecond, MaxStateWait)
	if wait <= 0 || state.Revision != request.GetKnownRevision() {
		return state, nil
	}
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	step := time.NewTicker(stateStep)
	defer step.Stop()
	for {
		select {
		case <-ctx.Done():
			return state, nil
		case <-timeout.C:
			return tracker.observe(w), nil
		case <-step.C:
			if state = tracker.observe(w); state.Revision != request.GetKnownRevision() {
				return state, nil
			}
		}
	}
}

// RefreshCheckConfig answers CrownRefreshCheckConfig.
func RefreshCheckConfig(ctx context.Context, _ *RefreshCheckConfigRequest) (*RefreshCheckConfigResponse, error) {
	s := currentStore()
	if s == nil {
		return nil, E.New("crown refresh check config: the core keeps no check configuration store")
	}
	if err := s.Refresh(ctx); err != nil {
		return nil, err
	}
	return &RefreshCheckConfigResponse{Version: int32(s.Current().Version)}, nil
}

// stateTracker numbers the watcher's states: the revision grows whenever a snapshot differs from the one before.
type stateTracker struct {
	access   sync.Mutex
	last     *AutoState
	revision int64
}

func (t *stateTracker) reset() {
	t.access.Lock()
	defer t.access.Unlock()
	t.last = nil
}

func (t *stateTracker) observe(w Watcher) *AutoState {
	// The snapshot under access: a slower caller must not number an older state after a newer one.
	t.access.Lock()
	defer t.access.Unlock()
	snapshot := autoState(w.State())
	if t.revision == 0 {
		// A new core process starts away from the old one's numbers, so a client's revision of it never matches.
		t.revision = time.Now().UnixNano()
	}
	if t.last == nil || !proto.Equal(t.last, snapshot) {
		t.revision++
		t.last = snapshot
	}
	state := proto.CloneOf(snapshot)
	state.Revision = t.revision
	return state
}

func autoState(s auto.State) *AutoState {
	state := &AutoState{
		Session:           s.Session,
		Network:           uint64(s.Network),
		Cellular:          s.Cellular,
		VerdictAtMs:       unixMs(s.VerdictAt),
		Held:              s.Held,
		WhitelistRules:    s.WhitelistRules,
		WhitelistSelector: s.WhitelistSelector,
		WantedMode:        s.WantedMode,
		Checking:          s.Checking,
		LastCheckAtMs:     unixMs(s.LastCheckAt),
		LastCheckReason:   s.LastCheckReason,
		NetworkSinceMs:    unixMs(s.NetworkSince),
		ZoneUse:           string(s.ZoneUse),
		Warn:              s.Warn,
		NetworkUnusable:   s.NetworkUnusable,
		ConfigVersion:     int32(s.ConfigVersion),
	}
	if s.Verdict != nil {
		state.Verdict = string(*s.Verdict)
	}
	return state
}

func unixMs(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
