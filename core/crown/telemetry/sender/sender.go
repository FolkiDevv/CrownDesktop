// Package sender sends the Телеметрия of the core (FolkiDevv/CrownDesktop#100; TelemetrySender.kt, SenderState.kt,
// TelemetryHttp.kt, TelemetryWork.kt, RemoteChanges.kt, SupportLog.kt of FolkiDevv/Crown, ADR 0003): one attempt at a
// time on a schedule and on causes, the route, /v1/sync with the Удалённые изменения, the packets of events, the
// Пакет журнала and the Прощальная отправка.
//
// The attempt goes in Kotlin's order: /v1/sync (the route is chosen here and kept to the end of the attempt; 429 and
// 503 end it, other codes skip the step) → queue_dropped → packets of the oldest version first, at most MaxPackets →
// the pending log bundle. A farewell skips /v1/sync and goes with the stored pairs.
//
// Its state (the last attempt, Retry-After, the farewell, the remote changes and the log bundle) lives in memory, in
// sections of the telemetry state blob the client stores (PR #63: the core writes no file of it).
package sender

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"sync"
	"time"

	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/logs"
	"ThroneCore/crown/telemetry/remote"
)

const (
	// Section, RemoteSection: the names of the sender's and the remote changes' state in the blob; the log bundle keeps
	// logs.Section.
	Section       = "sender"
	RemoteSection = "remote"

	// FarewellMax: a farewell gives up after 7 days and clears everything.
	FarewellMax = 7 * 24 * time.Hour
	// ForegroundGap: foreground starts an attempt only over a minute after the last one.
	ForegroundGap = time.Minute

	typeQueueDropped = "queue_dropped"
	typeFarewell     = "farewell"

	stateVersion = 1
)

// The kinds of how an attempt ended (AttemptOutcome of Kotlin); all but delivered are a failure the «Телеметрия»
// section shows (src/crown/ui/settings/TelemetrySettings.cpp).
const (
	OutcomeDelivered   = "delivered"
	OutcomeNoNetwork   = "no_network"
	OutcomeUnreachable = "unreachable"
	OutcomeWaiting     = "waiting"
	OutcomeRejected    = "rejected"
)

// state is the sender's section: times are wall ms, 0 for none.
type state struct {
	V               int    `json:"v"`
	LastAttemptT    int64  `json:"last_attempt_t,omitempty"`
	LastOutcome     string `json:"last_outcome,omitempty"`
	LastDeliveryT   int64  `json:"last_delivery_t,omitempty"`
	LastFailureT    int64  `json:"last_failure_t,omitempty"`
	LastFailureKind string `json:"last_failure_kind,omitempty"`
	// NotBefore: nothing is sent before it (Retry-After of 429 and 503, at most a day ahead).
	NotBefore int64 `json:"not_before,omitempty"`
	// FarewellSince: a farewell runs since then; FarewellID is its event's id, "" until it is queued.
	FarewellSince int64  `json:"farewell_since,omitempty"`
	FarewellID    string `json:"farewell_id,omitempty"`
	// RemoteLogs are the Crown-Log-Id of the log bundle taken for a remote change, by the change's id.
	RemoteLogs map[string]string `json:"remote_logs,omitempty"`
}

var errState = errors.New("sender: bad state")

func (s *state) check() error {
	if s.V != stateVersion || s.LastAttemptT < 0 || s.LastDeliveryT < 0 || s.LastFailureT < 0 || s.NotBefore < 0 ||
		s.FarewellSince < 0 || len(s.FarewellID) > 64 || len(s.LastFailureKind) > 32 || len(s.LastOutcome) > 32 ||
		len(s.RemoteLogs) > remote.MaxRows {
		return errState
	}
	for change, id := range s.RemoteLogs {
		if len(change) > 64 || len(id) > 64 {
			return errState
		}
	}
	return nil
}

// Options make a Sender; the zero values are the core's.
type Options struct {
	// Now is the wall clock.
	Now func() time.Time
	// RootCAs replace the system roots (tests).
	RootCAs *x509.CertPool
	// BaseURL replaces the build's backend address (tests): https://host:port.
	BaseURL string
}

// Sender is the one sender of a core process.
type Sender struct {
	t       *telemetry.Telemetry
	now     func() time.Time
	rootCAs *x509.CertPool
	baseURL string

	remote *remote.Store
	logs   *logs.State

	access sync.Mutex
	st     state
	// routes gives how the device reaches the backend now.
	routes func() Routes
	// subs and configs feed the cleaning of a log bundle: the client's subscriptions with their HWIDs (SetDevice) and
	// the configurations the core was started with, of this process.
	subs    []telemetry.Subscription
	configs []string
	// remoteRevision and remoteChanged drive the long poll of RemoteChanges.
	remoteRevision int64
	remoteChanged  chan struct{}

	// attempting holds one attempt at a time: a slot, so a short exit attempt can give up waiting for it.
	attempting chan struct{}
	// remoteAccess serializes the handling of remote changes with the client's results.
	remoteAccess sync.Mutex

	schedule schedule
}

// New is a sender of t; its state goes into t's blob alone (AddSection), Std's into telemetry.Std's.
func New(t *telemetry.Telemetry, options Options) *Sender {
	s := newSender(t, options)
	t.AddSection(Section, s.section())
	t.AddSection(RemoteSection, s.remoteSection())
	t.AddSection(logs.Section, s.logsSection())
	s.hook()
	return s
}

func newSender(t *telemetry.Telemetry, options Options) *Sender {
	now := options.Now
	if now == nil {
		now = time.Now
	}
	s := &Sender{
		t: t, now: now, rootCAs: options.RootCAs, baseURL: options.BaseURL,
		remote: remote.NewStore(), logs: &logs.State{},
		st:             state{V: stateVersion},
		routes:         func() Routes { return Routes{} },
		remoteRevision: now().UnixNano(),
		remoteChanged:  make(chan struct{}),
		attempting:     make(chan struct{}, 1),
	}
	s.schedule.init()
	return s
}

var std = New(telemetry.Std(), Options{})

// Std is the process's sender.
func Std() *Sender { return std }

func (s *Sender) hook() {
	s.t.SetHooks(s.onTransition, s.sendStatus)
	s.t.SetQueueHook(s.onQueued)
}

// SetRoutes sets how the device reaches the backend now (core/crown/api).
func (s *Sender) SetRoutes(routes func() Routes) {
	s.access.Lock()
	s.routes = routes
	s.access.Unlock()
}

func (s *Sender) currentRoutes() Routes {
	s.access.Lock()
	routes := s.routes
	s.access.Unlock()
	return routes()
}

// maxKeptSubs and maxKeptConfigs bound what the cleaning of a log bundle remembers of this process: the client's log
// covers the sessions before the last one too.
const (
	maxKeptSubs    = 64
	maxKeptConfigs = 16
)

// SetSubscriptions adds the client's subscriptions of a SetDevice to those the cleaning of a log bundle knows: their
// links and HWIDs never leave in it, also after a subscription is deleted. Only in memory.
func (s *Sender) SetSubscriptions(subs []telemetry.Subscription) {
	s.access.Lock()
	s.subs = remember(s.subs, subs, maxKeptSubs)
	s.access.Unlock()
}

// SetConfigs adds the configurations a core was started with (the core's and Xray's), also by a Start that failed, to
// those the cleaning of a log bundle knows: their servers, ports and secrets never leave in it. Only in memory.
func (s *Sender) SetConfigs(configs []string) {
	s.access.Lock()
	s.configs = remember(s.configs, configs, maxKeptConfigs)
	s.access.Unlock()
}

// remember is the non-zero items of add, each once, after the newest items of kept not in add: all of add stays (it is
// current), and of kept only as many as fit in limit.
func remember[T comparable](kept, add []T, limit int) []T {
	var zero T
	var current []T
	for _, item := range add {
		if item != zero && !slices.Contains(current, item) {
			current = append(current, item)
		}
	}
	older := slices.DeleteFunc(slices.Clone(kept), func(k T) bool { return slices.Contains(current, k) })
	older = older[max(0, len(older)-max(0, limit-len(current))):]
	return append(older, current...)
}

func (s *Sender) base() string {
	if s.baseURL != "" {
		return s.baseURL
	}
	return s.t.Config().URL
}

// changed marks a change of the sender's state for the client's long poll of ExportState.
func (s *Sender) changed() { s.t.Changed() }

// ---------------------------------------------------------------------------------------------------- the sections

func (s *Sender) section() telemetry.Section {
	return telemetry.Section{
		Save: func() (json.RawMessage, error) {
			s.access.Lock()
			defer s.access.Unlock()
			return json.Marshal(s.st)
		},
		Load: func(raw json.RawMessage) error {
			loaded := state{V: stateVersion}
			if raw != nil {
				if err := json.Unmarshal(raw, &loaded); err != nil {
					return errState
				}
				if err := loaded.check(); err != nil {
					return err
				}
			}
			s.access.Lock()
			s.st = loaded
			s.access.Unlock()
			return nil
		},
	}
}

func (s *Sender) remoteSection() telemetry.Section {
	return telemetry.Section{
		Save: func() (json.RawMessage, error) { return s.remote.Save() },
		Load: func(raw json.RawMessage) error {
			if raw == nil {
				return s.remote.Load([]byte(`{"v":1}`))
			}
			return s.remote.Load(raw)
		},
	}
}

func (s *Sender) logsSection() telemetry.Section {
	return telemetry.Section{
		Save: func() (json.RawMessage, error) { return s.logs.Save() },
		Load: func(raw json.RawMessage) error {
			if raw == nil {
				return s.logs.Load([]byte(`{"v":1}`))
			}
			return s.logs.Load(raw)
		},
	}
}

// ---------------------------------------------------------------------------------------------------- status

// sendStatus is the sender's part of CrownTelemetryStatus.
func (s *Sender) sendStatus() telemetry.SendStatus {
	s.access.Lock()
	st := s.st
	s.access.Unlock()
	return telemetry.SendStatus{
		LastDeliveryT:   st.LastDeliveryT,
		LastFailureT:    st.LastFailureT,
		LastFailureKind: st.LastFailureKind,
		LogPending:      s.logs.Pending() != nil,
		Farewell:        st.FarewellSince != 0 && s.t.DeviceSet() && !s.t.Enabled(),
	}
}

// mustWait: a Retry-After moment is ahead at now (one over a day ahead is a clock that jumped: ignored).
func (s *Sender) mustWait(now time.Time) bool {
	s.access.Lock()
	until := s.st.NotBefore
	s.access.Unlock()
	n := now.UnixMilli()
	return until > n && until-n <= MaxRetryAfter.Milliseconds()
}

// notBefore is the Retry-After moment, zero when none holds.
func (s *Sender) notBefore(now time.Time) time.Time {
	if !s.mustWait(now) {
		return time.Time{}
	}
	s.access.Lock()
	defer s.access.Unlock()
	return time.UnixMilli(s.st.NotBefore)
}

// farewellPending: telemetry is off and a farewell has not ended.
func (s *Sender) farewellPending() bool {
	s.access.Lock()
	since := s.st.FarewellSince
	s.access.Unlock()
	// A restored farewell must wait for the first roster too. Rejoining
	// may cancel it before any retry is allowed.
	return since != 0 && s.t.DeviceSet() && !s.t.Enabled()
}

// ---------------------------------------------------------------------------------------------------- the farewell

// onTransition follows a SetDevice that turned telemetry on or off (the hook of telemetry.SetHooks).
func (s *Sender) onTransition(transition telemetry.Transition) {
	switch transition {
	case telemetry.TurnedOff:
		s.startFarewell()
		s.Start()
		s.schedule.kick(kickRestart, "farewell")
	case telemetry.TurnedOn:
		s.cancelFarewell()
		s.Start()
		s.schedule.kick(kickDue, "telemetry on")
	}
}

// startFarewell: the last own subscription went. The farewell starts now and its event is queued, the one event
// written with telemetry off.
func (s *Sender) startFarewell() {
	s.access.Lock()
	s.st.FarewellSince = s.now().UnixMilli()
	s.st.FarewellID = ""
	s.access.Unlock()
	s.queueFarewell()
	s.changed()
	log.Println("telemetry: the farewell send starts")
}

// queueFarewell queues the farewell event while the farewell runs and its event is missing.
func (s *Sender) queueFarewell() bool {
	s.access.Lock()
	due := s.st.FarewellSince != 0 && s.st.FarewellID == ""
	s.access.Unlock()
	if !due {
		return false
	}
	id, err := s.t.EmitWhileOff(typeFarewell, nil)
	if err != nil || id == "" {
		return false
	}
	s.access.Lock()
	cancelled := s.st.FarewellSince == 0
	if !cancelled {
		s.st.FarewellID = id
	}
	s.access.Unlock()
	if cancelled {
		// Cancelled meanwhile.
		s.t.Delete([]string{id})
		return false
	}
	return true
}

// cancelFarewell: an own subscription came back. Its unsent farewell event goes, the queue stays.
func (s *Sender) cancelFarewell() {
	s.access.Lock()
	since, id := s.st.FarewellSince, s.st.FarewellID
	s.st.FarewellSince, s.st.FarewellID = 0, ""
	s.access.Unlock()
	if since == 0 {
		return
	}
	if id != "" {
		s.t.Delete([]string{id})
	}
	s.changed()
	log.Println("telemetry: the farewell send is cancelled")
}

// farewellExpired: the farewell began over FarewellMax before now, or the clock went back past its start as much.
func (s *Sender) farewellExpired(now time.Time) bool {
	s.access.Lock()
	since := s.st.FarewellSince
	s.access.Unlock()
	if since == 0 {
		return false
	}
	n, limit := now.UnixMilli(), FarewellMax.Milliseconds()
	return n-since > limit || n < since-limit
}

// endFarewell: everything went, or FarewellMax passed. The queue, the pairs, the counters, the status, the log bundle
// and the farewell go; nothing when telemetry came back on meanwhile.
func (s *Sender) endFarewell() bool {
	if !s.t.ClearAfterFarewell() {
		return false
	}
	s.logs.Clear()
	s.access.Lock()
	s.st = state{V: stateVersion}
	s.access.Unlock()
	s.changed()
	log.Println("telemetry: the farewell ended: the queue, the pairs and the status are cleared")
	return true
}
