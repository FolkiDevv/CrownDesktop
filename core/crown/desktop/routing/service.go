package routing

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	services "ThroneCore/crown/routing"
)

// State is what the service persists through StateStore. Unknown modes and choices read as their defaults.
type State struct {
	Version int `json:"version"`
	// Choice is Choice.Encode.
	Choice string `json:"choice"`
	// Mode is the mode last chosen, "" until the first start decided it.
	Mode     Mode                          `json:"mode,omitempty"`
	Registry Registry                      `json:"registry"`
	Choices  map[string]services.Direction `json:"choices,omitempty"`
	Own      []OwnRule                     `json:"own,omitempty"`
}

// StateStore is where State lives (#299). Save is atomic: a failed Save leaves the previous State.
type StateStore interface {
	Load(ctx context.Context) (State, error)
	Save(ctx context.Context, s State) error
}

// SwitchReason says why the server in use changed, for the UI (ADR 0014 «Что видно»).
type SwitchReason string

// Snapshot is what goes to the UI: the window and the tray show one revision.
type Snapshot struct {
	Revision  uint64
	Mode      Mode
	Choice    Resolved
	Connected bool
	// Server is the server the core runs now (the pick of a managed selector), 0 while unknown.
	Server int64
	Reason SwitchReason
	// Unavailable are services whose rule sets the running core has not loaded (ADR 0012).
	Unavailable []string
	// WhitelistNetwork: «Авто» found whitelists in this network.
	WhitelistNetwork bool
}

// Service is the client side of the server choice and the traffic mode. Safe for concurrent use.
type Service struct {
	mu       sync.Mutex
	store    StateStore
	profiles Profiles
	state    State
	catalog  Catalog
	snap     Snapshot
	running  int64
}

// ErrBusy: a start or stop is in flight; the change is refused, as Qt refuses it.
var ErrBusy = errors.New("routing: a connection is being set up or stopped")

// NewService loads the persisted State. untouched says the routing is Throne's fresh one, for the first mode.
func NewService(ctx context.Context, store StateStore, profiles Profiles, untouched bool) (*Service, error) {
	st, err := store.Load(ctx)
	if err != nil {
		return nil, err
	}
	s := &Service{store: store, profiles: profiles, state: st}
	if st.Mode == "" {
		s.state.Mode = FirstMode(untouched)
		if err := store.Save(ctx, s.state); err != nil {
			return nil, err
		}
	}
	// Until the first catalog the stored choice is shown as it is: an empty catalog proves no loss.
	stored := ParseChoice(st.Choice)
	s.snap = Snapshot{Revision: 1, Mode: s.state.Mode, Choice: Resolved{Stored: stored, Effective: stored}}
	return s, nil
}

func (s *Service) publish(update func(*Snapshot)) {
	next := s.snap
	next.Unavailable = slices.Clone(s.snap.Unavailable)
	update(&next)
	next.Revision = s.snap.Revision
	if snapshotsEqual(next, s.snap) {
		return
	}
	next.Revision++
	s.snap = next
}

func snapshotsEqual(a, b Snapshot) bool {
	return a.Mode == b.Mode && a.Choice == b.Choice && a.Connected == b.Connected && a.Server == b.Server &&
		a.Reason == b.Reason && a.WhitelistNetwork == b.WhitelistNetwork && slices.Equal(a.Unavailable, b.Unavailable)
}

// Snapshot is the state for the UI.
func (s *Service) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.snap
	snap.Unavailable = slices.Clone(s.snap.Unavailable)
	return snap
}

// UpdateCatalog takes the servers after a subscription update or a group change. The stored choice is kept; a gone
// server is reported (Resolve). The managed «Авто» are put back except the running one.
func (s *Service) UpdateCatalog(c Catalog) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.catalog = c
	resolved := Resolve(ParseChoice(s.state.Choice), c)
	s.publish(func(n *Snapshot) { n.Choice = resolved })
	if _, _, ok := AutoSpecs(c); !ok {
		return nil
	}
	_, err := s.ensureAutoLocked(context.Background())
	return err
}

func (s *Service) ensureAutoLocked(ctx context.Context) (whitelistReady bool, err error) {
	auto, wl, ok := AutoSpecs(s.catalog)
	if !ok {
		return false, ErrNoServers
	}
	before := s.state.Registry
	before.Profiles = cloneEntries(before.Profiles)
	ordinary, err := s.state.Registry.Ensure(s.profiles, auto, s.running)
	if err != nil {
		return false, err
	}
	// A failed «Авто · белые списки» leaves «Авто» standing in for it, as in Qt.
	_, wlErr := s.state.Registry.Ensure(s.profiles, wl, s.running)
	if s.state.Registry.Group != before.Group || !mapsEqual(s.state.Registry.Profiles, before.Profiles) {
		if err := s.store.Save(ctx, s.state); err != nil {
			return false, err
		}
	}
	if wlErr != nil && s.state.Mode == ModeWhitelist && ordinary.ID == s.running {
		// Ensure leaves a running selector alone. It may still have the old members.
		if p, ok := s.profiles.Get(ordinary.ID); !ok || !p.Spec.equal(auto) {
			return false, wlErr
		}
	}
	return wlErr == nil, nil
}

func cloneEntries(m map[string]ManagedEntry) map[string]ManagedEntry {
	out := make(map[string]ManagedEntry, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func mapsEqual(a, b map[string]ManagedEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

var (
	// ErrServerGone: the server is in no group.
	ErrServerGone = errors.New("routing: the server is gone")
	// ErrServerUnavailable: the server is listed but cannot run (Catalog.Unavailable says why).
	ErrServerUnavailable = errors.New("routing: the server cannot run")
)

// Choose stores and applies the server choice. A country with no server, or a server that is gone or cannot run, is
// refused and nothing is stored.
func (s *Service) Choose(ctx context.Context, c Choice, busy bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if busy {
		return ErrBusy
	}
	switch c.Kind {
	case ChoiceServer:
		if _, ok := s.catalog.Find(c.Server); !ok {
			if _, listed := s.catalog.FindUnavailable(c.Server); listed {
				return ErrServerUnavailable
			}
			return ErrServerGone
		}
	case ChoiceCountry:
		if len(s.catalog.Country(c.Group, c.Code)) == 0 {
			return errors.New("routing: no server of this country")
		}
	}
	next := s.state
	next.Choice = c.Encode()
	if err := s.store.Save(ctx, next); err != nil {
		return err
	}
	s.state = next
	s.publish(func(n *Snapshot) { n.Choice = Resolve(c, s.catalog) })
	return nil
}

// Target is what a connection starts.
type Target struct {
	// Profile is the managed selector or the chosen server.
	Profile int64
	// Whitelist: «Авто · белые списки» runs (mode «Белые списки» with the choice «Авто»).
	Whitelist bool
}

// ErrNoTarget: nothing can run for the choice; the start fails rather than going direct.
var ErrNoTarget = errors.New("routing: nothing to connect through")

// PrepareTarget is ServerChoice::prepareTarget: the managed selector made or put back as the choice needs it, or the
// chosen server.
func (s *Service) PrepareTarget(ctx context.Context) (Target, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := Resolve(ParseChoice(s.state.Choice), s.catalog)
	switch {
	case r.Lost == LossCountryEmpty:
		return Target{}, ErrNoTarget
	case r.Effective.Kind == ChoiceServer:
		return Target{Profile: r.Effective.Server}, nil
	case r.Effective.Kind == ChoiceCountry:
		spec, _ := CountrySpec(s.catalog, r.Effective.Group, r.Effective.Code)
		e, err := s.state.Registry.Ensure(s.profiles, spec, s.running)
		if err != nil {
			return Target{}, err
		}
		return Target{Profile: e.ID}, s.store.Save(ctx, s.state)
	}
	whitelistReady, err := s.ensureAutoLocked(ctx)
	if err != nil {
		if errors.Is(err, ErrNoServers) {
			return Target{}, ErrNoTarget
		}
		return Target{}, err
	}
	if s.state.Mode == ModeWhitelist && whitelistReady {
		if id := s.state.Registry.StoredID(s.profiles, KeyAutoWhitelist); id > 0 {
			return Target{Profile: id, Whitelist: true}, nil
		}
	}
	if id := s.state.Registry.StoredID(s.profiles, KeyAuto); id > 0 {
		return Target{Profile: id}, nil
	}
	return Target{}, ErrNoTarget
}

// SelectMode plans and stores a mode (PlanMode); the caller applies the ModeChange (routes, reconnection).
func (s *Service) SelectMode(ctx context.Context, routes RouteState, next Mode, connected, busy, confirmed bool) (ModeChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if busy {
		return ModeChange{}, ErrBusy
	}
	change, err := PlanMode(routes, s.state.Mode, next, connected, confirmed)
	if err != nil {
		return ModeChange{}, err
	}
	st := s.state
	st.Mode = next
	if err := s.store.Save(ctx, st); err != nil {
		return ModeChange{}, err
	}
	s.state = st
	s.publish(func(n *Snapshot) { n.Mode = next })
	return change, nil
}

// SetRouting stores the service switches and «Свои правила». The routing of «Умный» is rebuilt from them; they never
// touch a group's own routing.
func (s *Service) SetRouting(ctx context.Context, choices map[string]services.Direction, own []OwnRule) error {
	if len(own) > MaxOwnRules {
		return errors.New("routing: too many own rules")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state
	st.Choices, st.Own = choices, slices.Clone(own)
	if err := s.store.Save(ctx, st); err != nil {
		return err
	}
	s.state = st
	return nil
}

// Compose builds the routing of the stored mode from the stored settings.
func (s *Service) Compose(base []BaseRule, list services.List, folderPattern func(string) string, goos string) []ComposedRule {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Compose(ComposeInput{
		Mode: s.state.Mode, WhitelistNetwork: s.snap.WhitelistNetwork, Base: base, Services: list,
		Choices: s.state.Choices, Own: s.state.Own, FolderPattern: folderPattern, GOOS: goos,
	})
}

// Started records the profile the core runs: Ensure never touches it until the connection ends.
func (s *Service) Started(profile int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = profile
	s.publish(func(n *Snapshot) { n.Connected = true; n.Server, n.Reason, n.Unavailable = 0, "", nil })
}

// Stopped ends the session.
func (s *Service) Stopped() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = 0
	s.publish(func(n *Snapshot) {
		n.Connected, n.Server, n.Reason, n.Unavailable, n.WhitelistNetwork = false, 0, "", nil, false
	})
}

// CoreState is what the core reported in one poll.
type CoreState struct {
	Server           int64
	Reason           SwitchReason
	WhitelistNetwork bool
	Unavailable      []string
}

// Observe takes a poll of the core; only a real change makes a new revision.
func (s *Service) Observe(c CoreState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running == 0 {
		return
	}
	unavailable := slices.Clone(c.Unavailable)
	slices.Sort(unavailable)
	s.publish(func(n *Snapshot) {
		n.Server, n.Reason, n.WhitelistNetwork, n.Unavailable = c.Server, c.Reason, c.WhitelistNetwork, unavailable
	})
}

// ExhaustedAction is what to do with a selector whose members all fail.
type ExhaustedAction int

const (
	// KeepAndProbe: the core keeps running and probes the members; no connection drops.
	KeepAndProbe ExhaustedAction = iota
	// Rebuild: a rebuild can run other members.
	Rebuild
)

// OnExhausted is ExhaustedPool's rule: no rebuild while the network has no internet (the core's own verdict) or
// while a rebuild would run the same members.
func OnExhausted(noInternet, rebuildCanChange bool) ExhaustedAction {
	if noInternet || !rebuildCanChange {
		return KeepAndProbe
	}
	return Rebuild
}

// NetworkChanged is a new network or a wake from sleep: the core's watcher checks it (core/crown/auto); the client
// only asks for a check and forgets the per-network findings it shows.
func (s *Service) NetworkChanged() (check bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.publish(func(n *Snapshot) { n.WhitelistNetwork, n.Reason = false, "" })
	return s.running != 0 && (s.state.Mode == ModeAuto || s.state.Mode == ModeWhitelist)
}

// LastGood keeps the last valid copy of downloaded content (Bypass_Russia), with a snapshot shipped in the build for
// the first start and a start without network. A copy that fails validation never replaces the working one.
type LastGood struct {
	mu       sync.Mutex
	snapshot []byte
	current  []byte
	at       time.Time
	validate func([]byte) error
}

// NewLastGood starts from the shipped snapshot and the stored copy, which is used only when it validates.
func NewLastGood(snapshot, stored []byte, storedAt time.Time, validate func([]byte) error) *LastGood {
	l := &LastGood{snapshot: snapshot, validate: validate}
	if len(stored) > 0 && validate(stored) == nil {
		l.current, l.at = stored, storedAt
	}
	return l
}

// Current is the content in effect.
func (l *LastGood) Current() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.current != nil {
		return slices.Clone(l.current)
	}
	return slices.Clone(l.snapshot)
}

// UpdateDue: at most one download a day (SmartRoute::UpdateDue).
func (l *LastGood) UpdateDue(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.at.IsZero() || now.Sub(l.at) >= 24*time.Hour
}

// Offer takes a download: changed when it validates and differs; an invalid one is an error and keeps the copy.
func (l *LastGood) Offer(data []byte, now time.Time) (changed bool, err error) {
	if err := l.validate(data); err != nil {
		return false, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	prev := l.current
	if prev == nil {
		prev = l.snapshot
	}
	l.at = now
	if slices.Equal(prev, data) {
		return false, nil
	}
	l.current = slices.Clone(data)
	return true, nil
}
