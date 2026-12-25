package routing

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	services "ThroneCore/crown/routing"
	"ThroneCore/crown/subscription"
)

type memProfiles struct {
	failSave string
	next     int64
	groups   map[int64]bool
	profiles map[int64]Profile
}

func newProfiles() *memProfiles {
	return &memProfiles{next: 100, groups: map[int64]bool{}, profiles: map[int64]Profile{}}
}

func (m *memProfiles) Get(id int64) (Profile, bool) { p, ok := m.profiles[id]; return p, ok }
func (m *memProfiles) Add(p Profile) (int64, error) {
	m.next++
	p.ID = m.next
	m.profiles[p.ID] = p
	return p.ID, nil
}
func (m *memProfiles) Save(p Profile) error {
	if m.failSave != "" && p.Spec.Key == m.failSave {
		return errors.New("profile write failed")
	}
	m.profiles[p.ID] = p
	return nil
}
func (m *memProfiles) AddGroup(string) (int64, error) {
	m.next++
	m.groups[m.next] = true
	return m.next, nil
}
func (m *memProfiles) GroupExists(id int64) bool { return m.groups[id] }

type memState struct {
	state State
	fail  bool
	saves int
}

func (m *memState) Load(context.Context) (State, error) { return m.state, nil }
func (m *memState) Save(_ context.Context, s State) error {
	if m.fail {
		return errors.New("disk full")
	}
	m.saves++
	m.state = s
	return nil
}

func catalog() Catalog {
	return Catalog{Subscriptions: []Server{
		{ID: 1, Group: 10, Name: "DE 1", Country: "DE"},
		{ID: 2, Group: 10, Name: "DE WL", Country: "DE", Whitelist: true},
		{ID: 3, Group: 10, Name: "NL", Country: "NL"},
	}}
}

func TestChoiceRoundTrip(t *testing.T) {
	for _, c := range []Choice{AutoChoice(), CountryChoice(7, "de"), ServerChoice(42)} {
		if got := ParseChoice(c.Encode()); got != c {
			t.Errorf("%q: got %+v want %+v", c.Encode(), got, c)
		}
	}
	for _, bad := range []string{"", "server:x", "server:-1", "country:1:DEU", "country:a:DE", "anything"} {
		if got := ParseChoice(bad); got != AutoChoice() {
			t.Errorf("%q: got %+v, want auto", bad, got)
		}
	}
}

func TestResolveKeepsStoredChoice(t *testing.T) {
	c := catalog()
	r := Resolve(ServerChoice(3), c)
	if r.Lost != LossNone || r.Effective != ServerChoice(3) {
		t.Fatalf("present server: %+v", r)
	}
	c.Subscriptions = c.Subscriptions[:2]
	r = Resolve(ServerChoice(3), c)
	if r.Lost != LossServerGone || r.Effective != AutoChoice() || r.Stored != ServerChoice(3) {
		t.Fatalf("gone server: %+v", r)
	}
	r = Resolve(CountryChoice(10, "NL"), c)
	if r.Lost != LossCountryEmpty || r.Effective != CountryChoice(10, "NL") {
		t.Fatalf("empty country moves nowhere: %+v", r)
	}
}

func TestCatalogFromKeepsIDsAcrossReconcile(t *testing.T) {
	srv := func(name, host string) subscription.Entry {
		return subscription.ParseBody([]byte("ss://aes-128-gcm:x@" + host + ":8388#" + url.PathEscape(name)))[0]
	}
	next := int64(0)
	newID := func() int64 { next++; return next }
	first := subscription.Reconcile(nil, []subscription.Entry{srv("DE", "10.0.0.1"), srv("NL", "10.0.0.2")}, newID)
	second := subscription.Reconcile(first.Records, []subscription.Entry{srv("NL", "10.0.0.2"), srv("DE renamed", "10.0.0.1")}, newID)
	opts := CatalogOptions{WLKeywords: []string{"WL"}}
	before := CatalogFrom(subscription.State{Groups: []subscription.Group{{ID: 5, Records: first.Records}}}, opts)
	after := CatalogFrom(subscription.State{Groups: []subscription.Group{{ID: 5, Records: second.Records}}}, opts)
	chosen := before.Subscriptions[0].ID
	if r := Resolve(ServerChoice(chosen), after); r.Lost != LossNone {
		t.Fatalf("a renamed server lost the choice: %+v", r)
	}
}

func TestAutoSpecsTiers(t *testing.T) {
	auto, wl, ok := AutoSpecs(catalog())
	if !ok {
		t.Fatal("no specs")
	}
	if !slices.EqualFunc(auto.Tiers, [][]int64{{1, 3}, {2}}, slices.Equal[[]int64]) {
		t.Errorf("auto tiers %v", auto.Tiers)
	}
	if !slices.EqualFunc(wl.Tiers, [][]int64{{2}, {1, 3}}, slices.Equal[[]int64]) {
		t.Errorf("whitelist tiers %v", wl.Tiers)
	}
	own, _, ok := AutoSpecs(Catalog{Own: []Server{{ID: 9}}})
	if !ok || own.Members()[0] != 9 {
		t.Errorf("own servers without subscriptions: %v %v", own, ok)
	}
	if _, _, ok := AutoSpecs(Catalog{}); ok {
		t.Error("specs without servers")
	}
}

func TestRegistryEnsure(t *testing.T) {
	store := newProfiles()
	var reg Registry
	auto, _, _ := AutoSpecs(catalog())
	e, err := reg.Ensure(store, auto, 0)
	if err != nil || !e.Changed {
		t.Fatalf("create: %+v %v", e, err)
	}
	if again, _ := reg.Ensure(store, auto, 0); again.ID != e.ID || again.Changed {
		t.Fatalf("stable: %+v", again)
	}
	// Edited in the classic interface: the definition comes back, under the same ID.
	p := store.profiles[e.ID]
	p.Spec.Tiers = [][]int64{{3}}
	store.profiles[e.ID] = p
	if back, _ := reg.Ensure(store, auto, 0); back.ID != e.ID || !back.Changed || !store.profiles[e.ID].Spec.equal(auto) {
		t.Fatalf("restore: %+v", back)
	}
	// The running selector is never touched.
	p.Spec.Tiers = [][]int64{{3}}
	store.profiles[e.ID] = p
	if run, _ := reg.Ensure(store, auto, e.ID); run.Changed || store.profiles[e.ID].Spec.equal(auto) {
		t.Fatalf("touched the running selector: %+v", run)
	}
	// Moved out of the service group: it stays the user's, a new one is made.
	p.Group = 1
	store.profiles[e.ID] = p
	moved, _ := reg.Ensure(store, auto, 0)
	if moved.ID == e.ID || !moved.Changed || store.profiles[e.ID].Group != 1 {
		t.Fatalf("moved: %+v", moved)
	}
	if reg.StoredID(store, KeyAuto) != moved.ID || !reg.IsManaged(moved.ID) {
		t.Fatal("registry lost the new profile")
	}
}

func TestModes(t *testing.T) {
	s := RouteState{GlobalRoute: 1, SmartRoute: 1, WhitelistRoute: 2}
	if CurrentMode(s, ModeAuto) != ModeAuto || CurrentMode(s, ModeSmart) != ModeSmart {
		t.Fatal("smart route")
	}
	if CurrentMode(RouteState{GlobalRoute: 7, SmartRoute: 1, WhitelistRoute: 2}, ModeAuto) != ModeCustom {
		t.Fatal("custom")
	}
	if FirstMode(true) != ModeAuto || FirstMode(false) != ModeCustom {
		t.Fatal("first mode")
	}
	// «Авто» ↔ «Умный» switches in the core.
	c, err := PlanMode(s, ModeAuto, ModeSmart, true, false)
	if err != nil || c.Reconnect {
		t.Fatalf("auto→smart: %+v %v", c, err)
	}
	c, _ = PlanMode(s, ModeSmart, ModeWhitelist, true, false)
	if !c.Reconnect || c.Route != 2 {
		t.Fatalf("smart→whitelist: %+v", c)
	}
	if c, _ = PlanMode(s, ModeSmart, ModeWhitelist, false, false); c.Reconnect {
		t.Fatal("reconnect while off")
	}
	if _, err := PlanMode(s, ModeSmart, ModeCustom, true, false); !errors.Is(err, ErrNotSelectable) {
		t.Fatal("custom chosen")
	}
	// A group's own routing and DNS are not replaced without the user's confirmation.
	g := s
	g.GroupRoute = Route{ID: 9, OwnDNS: true}
	if _, err := PlanMode(g, ModeCustom, ModeSmart, true, false); !errors.Is(err, ErrNeedsConfirmation) {
		t.Fatalf("group route dropped silently: %v", err)
	}
	c, err = PlanMode(g, ModeCustom, ModeSmart, true, true)
	if err != nil || !c.DropGroupRoute || !c.DNSChanges || !c.Reconnect {
		t.Fatalf("confirmed: %+v %v", c, err)
	}
}

func testList(t *testing.T) services.List {
	t.Helper()
	list, err := services.Parse([]byte(`{"version":1,"groups":[],"services":[
	 {"id":"yt","title":"YouTube","default":"vpn","rules":[{"ruleSets":[{"source":"metacubex","name":"youtube"}]}]},
	 {"id":"game","title":"Game","default":"direct","rules":[{"processes":{"windows":["game.exe"]}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestComposePrecedence(t *testing.T) {
	base := []BaseRule{
		{Name: "dns", Leading: true, ComposedRule: ComposedRule{Direction: services.Direct, Match: "protocol", Values: []string{"dns"}}},
		{Name: "ru", ComposedRule: ComposedRule{Direction: services.Direct, Match: MatchDomainSuffix, Values: []string{"ru"}}},
	}
	in := ComposeInput{
		Mode: ModeSmart, Base: base, Services: testList(t), GOOS: services.Windows,
		Choices: map[string]services.Direction{"yt": services.Direct},
		Own: []OwnRule{
			{Kind: OwnDomain, Direction: services.Direct, Value: "example.com"},
			{Kind: OwnDomain, Direction: services.VPN, Value: "mail.example.com"},
			{Kind: OwnProgram, Direction: services.VPN, Value: `C:\app\a.exe`},
		},
	}
	got := Compose(in)
	var order []RuleOrigin
	for _, r := range got {
		order = append(order, r.Origin)
	}
	want := []RuleOrigin{OriginLeading, OriginOwn, OriginOwn, OriginOwn, OriginService, OriginService, OriginBase}
	if !slices.Equal(order, want) {
		t.Fatalf("order %v", order)
	}
	if got[2].Values[0] != "mail.example.com" || got[2].Direction != services.VPN {
		t.Errorf("deeper site first: %+v", got[2])
	}
	if got[4].Direction != services.Direct || got[4].RuleSets[0].Name != "youtube" {
		t.Errorf("service switch: %+v", got[4])
	}
	for _, mode := range []Mode{ModeWhitelist, ModeAuto} {
		in.Mode, in.WhitelistNetwork = mode, true
		for _, r := range Compose(in) {
			if r.Origin == OriginOwn || r.Origin == OriginService {
				t.Errorf("%s in a whitelist network kept %+v", mode, r)
			}
		}
	}
}

func TestAvailability(t *testing.T) {
	svc := []RuleSetFailure{{Service: "yt", Tag: "geosite-youtube"}}
	if u, err := Availability(ModeSmart, false, true, svc); err != nil || !slices.Equal(u, []string{"yt"}) {
		t.Fatalf("optional service set: %v %v", u, err)
	}
	if _, err := Availability(ModeSmart, false, false, svc); !errors.Is(err, ErrRequiredRuleSet) {
		t.Fatal("without the overlay the service set is required")
	}
	if _, err := Availability(ModeWhitelist, false, true, svc); !errors.Is(err, ErrRequiredRuleSet) {
		t.Fatal("whitelist mode has no optional sets")
	}
	if _, err := Availability(ModeSmart, false, true, []RuleSetFailure{{Tag: "geosite-ru"}}); !errors.Is(err, ErrRequiredRuleSet) {
		t.Fatal("a base set turned into success")
	}
}

func TestMemoryKeeper(t *testing.T) {
	dir := t.TempDir()
	k := NewMemoryKeeper(dir, true)
	if on, mem := k.ForStart(); !on || mem != nil {
		t.Fatalf("empty start: %v %q", on, mem)
	}
	if ok, err := k.Keep([]byte(`{"v":1}`), 3); !ok || err != nil {
		t.Fatalf("keep: %v %v", ok, err)
	}
	if ok, _ := k.Keep([]byte(`{"v":0}`), 2); ok {
		t.Fatal("an older revision replaced the file")
	}
	if ok, _ := k.Keep(nil, 9); ok {
		t.Fatal("an empty blob replaced the file")
	}
	if k.Revision() != 3 {
		t.Fatalf("revision %d", k.Revision())
	}
	// A new core counts anew: the next query asks for everything, the file goes back to the core.
	if on, mem := k.ForStart(); !on || string(mem) != `{"v":1}` || k.Revision() != 0 {
		t.Fatalf("restart: %v %q %d", on, mem, k.Revision())
	}
	k.SetEnabled(false)
	if on, mem := k.ForStart(); on || mem != nil {
		t.Fatal("memory given while off")
	}
	if ok, _ := k.Keep([]byte(`{"v":2}`), 5); ok {
		t.Fatal("kept while off")
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "crown", "auto-memory.json")); string(data) != `{"v":1}` {
		t.Fatalf("file %q", data)
	}
}

func TestServiceFlow(t *testing.T) {
	ctx := context.Background()
	st := &memState{}
	s, err := NewService(ctx, st, newProfiles(), true)
	if err != nil {
		t.Fatal(err)
	}
	if st.state.Mode != ModeAuto {
		t.Fatalf("first mode %q", st.state.Mode)
	}
	if _, err := s.PrepareTarget(ctx); !errors.Is(err, ErrNoTarget) {
		t.Fatalf("no servers must not go direct: %v", err)
	}
	if err := s.UpdateCatalog(catalog()); err != nil {
		t.Fatal(err)
	}
	target, err := s.PrepareTarget(ctx)
	if err != nil || target.Profile == 0 || target.Whitelist {
		t.Fatalf("auto target: %+v %v", target, err)
	}
	if err := s.Choose(ctx, ServerChoice(3), false); err != nil {
		t.Fatal(err)
	}
	if err := s.Choose(ctx, ServerChoice(99), false); err == nil || ParseChoice(st.state.Choice) != ServerChoice(3) {
		t.Fatal("a missing server was stored")
	}
	if err := s.Choose(ctx, AutoChoice(), true); !errors.Is(err, ErrBusy) {
		t.Fatal("choice while busy")
	}
	// The server leaves: «Авто» runs, the stored choice stays, the loss is reported.
	c := catalog()
	c.Subscriptions = c.Subscriptions[:2]
	_ = s.UpdateCatalog(c)
	if snap := s.Snapshot(); snap.Choice.Lost != LossServerGone || ParseChoice(st.state.Choice) != ServerChoice(3) {
		t.Fatalf("loss: %+v", snap.Choice)
	}
	if tgt, _ := s.PrepareTarget(ctx); tgt.Profile != target.Profile {
		t.Fatalf("gone server runs «Авто»: %+v", tgt)
	}
	_ = s.UpdateCatalog(catalog())
	if tgt, _ := s.PrepareTarget(ctx); tgt.Profile != 3 {
		t.Fatalf("the server came back: %+v", tgt)
	}
	// A failed save changes nothing.
	st.fail = true
	if _, err := s.SelectMode(ctx, RouteState{GlobalRoute: 1, SmartRoute: 1, WhitelistRoute: 2}, ModeWhitelist, false, false, false); err == nil || s.Snapshot().Mode != ModeAuto {
		t.Fatal("mode changed without a save")
	}
}

func TestFailedWhitelistRefreshFallsBackToCurrentAuto(t *testing.T) {
	profiles := newProfiles()
	store := &memState{state: State{Mode: ModeWhitelist}}
	s, err := NewService(t.Context(), store, profiles, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateCatalog(catalog()); err != nil {
		t.Fatal(err)
	}
	profiles.failSave = KeyAutoWhitelist
	if err := s.UpdateCatalog(Catalog{Subscriptions: []Server{{ID: 9}}}); err != nil {
		t.Fatal(err)
	}
	target, err := s.PrepareTarget(t.Context())
	p, _ := profiles.Get(target.Profile)
	if err != nil || target.Whitelist || p.Spec.Key != KeyAuto || !slices.Equal(p.Spec.Members(), []int64{9}) {
		t.Fatalf("fallback: %+v, members %v, %v", target, p.Spec.Members(), err)
	}
	s.Started(target.Profile)
	if err := s.UpdateCatalog(Catalog{Subscriptions: []Server{{ID: 10}}}); err == nil {
		t.Fatal("neither selector could be refreshed")
	}
	if target, err := s.PrepareTarget(t.Context()); err == nil || target.Profile != 0 {
		t.Fatalf("stale running fallback: %+v, %v", target, err)
	}
	s.Stopped()
	profiles.failSave = ""
	if target, err := s.PrepareTarget(t.Context()); err != nil || !target.Whitelist {
		t.Fatalf("whitelist retry: %+v, %v", target, err)
	}
}

func TestSnapshotRevision(t *testing.T) {
	s, _ := NewService(context.Background(), &memState{state: State{Mode: ModeSmart}}, newProfiles(), false)
	r0 := s.Snapshot().Revision
	s.Started(5)
	s.Observe(CoreState{Server: 2, Reason: "known", Unavailable: []string{"yt"}})
	r1 := s.Snapshot().Revision
	s.Observe(CoreState{Server: 2, Reason: "known", Unavailable: []string{"yt"}})
	if r1 <= r0 || s.Snapshot().Revision != r1 {
		t.Fatalf("revisions %d %d %d", r0, r1, s.Snapshot().Revision)
	}
	snap := s.Snapshot()
	if snap.Server != 2 || snap.Reason != "known" || !slices.Equal(snap.Unavailable, []string{"yt"}) {
		t.Fatalf("snapshot %+v", snap)
	}
	if s.NetworkChanged() {
		t.Error("«Умный» asks no network check")
	}
	s.Stopped()
	if snap := s.Snapshot(); snap.Connected || snap.Server != 0 || snap.Unavailable != nil {
		t.Fatalf("stopped %+v", snap)
	}
}

func TestOnExhausted(t *testing.T) {
	if OnExhausted(true, true) != KeepAndProbe || OnExhausted(false, false) != KeepAndProbe || OnExhausted(false, true) != Rebuild {
		t.Fatal("exhausted rule")
	}
}

func TestLastGood(t *testing.T) {
	validate := func(b []byte) error {
		if string(b) == "bad" {
			return errors.New("bad")
		}
		return nil
	}
	now := time.Unix(1_800_000_000, 0)
	l := NewLastGood([]byte("snap"), []byte("bad"), now, validate)
	if string(l.Current()) != "snap" || !l.UpdateDue(now) {
		t.Fatal("damaged stored copy used")
	}
	if changed, err := l.Offer([]byte("bad"), now); changed || err == nil || string(l.Current()) != "snap" {
		t.Fatal("bad download replaced the copy")
	}
	if changed, _ := l.Offer([]byte("v2"), now); !changed || string(l.Current()) != "v2" {
		t.Fatal("good download not taken")
	}
	if l.UpdateDue(now.Add(time.Hour)) || !l.UpdateDue(now.Add(24*time.Hour)) {
		t.Fatal("daily update")
	}
}
