package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/auto"
	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/overlay"
	"ThroneCore/crown/prober"
	"ThroneCore/crown/regime"
	"ThroneCore/crown/selector/crownauto"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"
	"google.golang.org/protobuf/proto"
)

// The production watcher and RPC handlers, with only synthetic physical
// network events, probe answers and an in-memory routing target.
type trafficNetwork struct{ notify func(netwatch.Event) }

func (*trafficNetwork) Current() netwatch.Network { return netwatch.Network{Handle: 1} }
func (n *trafficNetwork) Subscribe(f func(netwatch.Event)) func() {
	n.notify = f
	return func() { n.notify = nil }
}
func (*trafficNetwork) Cellular(netwatch.Handle) bool { return false }

type trafficTarget struct {
	mode      string
	preferred bool
}

func (*trafficTarget) Modes() []string { return []string{overlay.ModeDefault, overlay.ModeWhitelist} }
func (t *trafficTarget) Mode() string  { return t.mode }
func (t *trafficTarget) SetMode(m string) (bool, error) {
	old := t.mode
	t.mode = m
	return old != m, nil
}
func (t *trafficTarget) PreferWhitelists(tag string, on bool) { t.preferred = tag == "proxy" && on }
func (*trafficTarget) Listen(func(crownauto.Event)) func()    { return func() {} }

type trafficRecorder struct {
	ctx         context.Context
	methods     []string
	fail        string
	prepare     *api.PrepareStartRequest
	revision    int64
	active      bool
	realWatcher bool
}

func (r *trafficRecorder) request(name string, in, out proto.Message) error {
	r.methods = append(r.methods, name)
	if r.fail == name {
		return ErrProfileStart
	}
	switch name {
	case "CrownSetTrafficMode":
		req := in.(*api.SetTrafficModeRequest)
		if req.Revision <= r.revision {
			return catalog.ErrChanged
		}
		r.revision = req.Revision
		if r.realWatcher {
			_, err := api.SetTrafficMode(r.ctx, req)
			return err
		}
	case "CrownSetSession":
		req := in.(*api.SetSessionRequest)
		r.active = req.Active
		if r.realWatcher {
			_, err := api.SetSession(r.ctx, req)
			return err
		}
	case "CrownPrepareStart":
		r.prepare = in.(*api.PrepareStartRequest)
	case "CrownQueryAutoState":
		if r.realWatcher {
			state, err := api.QueryAutoState(r.ctx, in.(*api.QueryAutoStateRequest))
			if err == nil {
				proto.Merge(out, state)
			}
			return err
		}
		state := out.(*api.AutoState)
		state.Session = r.active
		state.WantedMode = overlay.ModeDefault
		state.Verdict = "normal"
	case "CrownQueryRoutingState":
		out.(*api.RoutingState).UnavailableServices = []string{"steam"}
	case "CheckConfig", "Start":
	default:
		return ErrProfileStart
	}
	return nil
}

func TestProfileTrafficWatcher(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := &trafficNetwork{}
		var calls int
		watcher := auto.New(auto.Options{Network: n, Probe: func(_ context.Context, h netwatch.Handle, _ uint32, _ checkconfig.Config) prober.Result {
			calls++
			blocked := regime.Timeout
			if h == 2 {
				blocked = regime.Reachable
			}
			return prober.Result{Allowed: []regime.ProbeOutcome{regime.Reachable}, Blocked: []regime.ProbeOutcome{blocked}}
		}})
		previous := api.SetWatcher(watcher)
		defer api.SetWatcher(previous)
		defer watcher.StopSession()
		defer watcher.Detach()
		ctx := t.Context()
		rpc := &trafficRecorder{ctx: ctx, realWatcher: true}
		s := &trafficSession{choice: routing.AutoChoice(), mode: routing.ModeAuto}
		if err := s.start(ctx, rpc, []byte("{}")); err != nil {
			t.Fatal(err)
		}
		want := []string{"CheckConfig", "CrownSetTrafficMode", "CrownSetSession", "CrownPrepareStart", "Start", "CrownQueryAutoState", "CrownQueryRoutingState"}
		if !slices.Equal(rpc.methods, want) || rpc.prepare.AutoSelectorTag != "proxy" {
			t.Fatal("wrong session sequence", rpc.methods)
		}
		target := &trafficTarget{}
		watcher.Attach(auto.Running{Core: target, AutoTag: rpc.prepare.AutoSelectorTag})
		synctest.Wait()
		status, err := s.snapshot(ctx, rpc)
		if err != nil || status.finding != "whitelist" || !target.preferred || target.mode != overlay.ModeWhitelist {
			t.Fatal("whitelist detection", status, err)
		}
		n.notify(netwatch.Event{Network: netwatch.Network{Handle: 2}})
		synctest.Wait()
		if !watcher.State().Held {
			t.Fatal("dropped rules before next network settled")
		}
		time.Sleep(4 * time.Second)
		synctest.Wait()
		status, err = s.snapshot(ctx, rpc)
		if err != nil || status.finding != "normal" || target.preferred || target.mode != overlay.ModeDefault {
			t.Fatal("normal detection", status, err)
		}
		if err = s.setMode(ctx, rpc, routing.ModeSmart); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if watcher.State().Session || n.notify != nil || calls != 2 {
			t.Fatal("checks continued outside Intelligence", calls)
		}
	})
}

func TestProfileTrafficPlan(t *testing.T) {
	w := routeFixture(t, false)
	if !w.list.routes.plain() || !slices.Contains(routeSnapshot(t, w).Modes, routing.ModeAuto) {
		t.Fatal("default or capability")
	}
	routeWrite(t, w, `"mode":"smart"`)
	routeWrite(t, w, `"add":{"kind":"domain","value":"example.test","direction":"direct"}`)
	standard := routePlan(t, w)
	routeWrite(t, w, `"mode":"auto"`)
	list, err := w.source.load(t.Context(), nil)
	if err != nil || list.routes.Mode != routing.ModeAuto || !list.routes.Detect {
		t.Fatal("missing explicit choice", err)
	}
	w.list = list
	if !bytes.Equal(standard, routePlan(t, w)) {
		t.Fatal("standard and auto must share the same verified base")
	}
	c := &ProfileConnector{}
	req, err := clientRequest(t, w, c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.trafficContext(t.Context(), w.list.view, req); !errors.Is(err, catalog.ErrUnsupported) {
		t.Fatal("detached auto accepted")
	}
	ctx, err := c.trafficContext(w.trafficSession(t.Context()), w.list.view, req)
	if err != nil {
		t.Fatal(err)
	}
	if loadProfileTraffic(ctx, nil, []byte("{}")) == nil {
		t.Fatal("unverified replacement plan")
	}
	p := w.traffic.prepare()
	if !p.Overlay || p.AutoSelectorTag != "" || p.OverlayRouteIndex != 2 || p.OverlayDnsIndex != 0 {
		t.Fatal("wrong overlay", p)
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(req.Config, &top) != nil {
		t.Fatal("bad config")
	}
	opts, err := sjson.UnmarshalExtendedContext[option.RouteOptions](ctx, top["route"])
	if err != nil {
		t.Fatal(err)
	}
	options := option.Options{Route: &opts, DNS: &option.DNSOptions{}}
	tags := p.OverlayTags
	if err = overlay.Apply(&options, overlay.Params{RouteIndex: int(p.OverlayRouteIndex), DNSIndex: int(p.OverlayDnsIndex),
		Direct: tags.Direct, Proxy: tags.Proxy, DNSRemote: tags.DnsRemote, DNSLocal: tags.DnsLocal, DNSDirect: tags.DnsDirect}); err != nil {
		t.Fatal(err)
	}
	rules := opts.Rules
	if len(rules) < 7 || rules[0].DefaultOptions.RouteOptions.Outbound != "proxy" || rules[1].DefaultOptions.Action != "hijack-dns" ||
		!rules[2].DefaultOptions.IPIsPrivate || rules[2].DefaultOptions.ClashMode != "whitelist" || rules[3].DefaultOptions.ClashMode != "whitelist" ||
		rules[3].DefaultOptions.RouteOptions.Outbound != "proxy" || !rules[4].DefaultOptions.IPIsPrivate ||
		!slices.Contains(rules[5].DefaultOptions.DomainSuffix, "example.test") || len(options.DNS.Rules) != 1 {
		t.Fatal("overlay displaced head, DNS or user rules")
	}
	vm := routeFixture(t, true)
	vm.routeCommand(t.Context(), routeAction(t, vm, `"mode":"auto"`))
	vm.trafficSession(t.Context())
	if vm.choiceDone != nil || vm.traffic != nil || slices.Contains(routeSnapshot(t, vm).Modes, routing.ModeAuto) {
		t.Fatal("stand escape")
	}
}

func trafficBinding(t *testing.T, w *profileWindow, ctx context.Context) (context.Context, []byte) {
	t.Helper()
	ctx = w.experienceSession(w.trafficSession(ctx))
	tx, err := w.source.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var rev int64
	var prefs []byte
	if err = tx.QueryRowContext(ctx, readLibrarySettings).Scan(&rev, &prefs); err != nil {
		t.Fatal(err)
	}
	c := ProfileConnector{routes: w.list.routes, protection: w.list.protection, system: w.list.system}
	if w.list.view.Selection.Effective.Kind != routing.ChoiceServer {
		c.selectorURL = profileCheckURL
	}
	req, err := c.verifiedRequest(ctx, tx, w.list.view, prefs)
	if err != nil {
		t.Fatal(err)
	}
	ctx, err = c.trafficContext(ctx, w.list.view, req)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, req.Config
}

func TestProfileTrafficLive(t *testing.T) {
	w := routeFixture(t, false)
	routeWrite(t, w, `"mode":"smart"`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.cancel, w.state.Phase = cancel, "connected"
	ctx, _ = trafficBinding(t, w, ctx)
	s := w.traffic
	rpc := &trafficRecorder{ctx: ctx}
	for _, mode := range []routing.Mode{routing.ModeAuto, routing.ModeSmart, routing.ModeAuto, routing.ModeSmart, routing.ModeAuto} {
		w.routeCommand(ctx, routeAction(t, w, `"mode":"`+string(mode)+`"`))
		if w.choiceDone == nil {
			t.Fatal("missing write", w.routeError)
		}
		select {
		case change := <-s.changes:
			status, err := s.switchMode(ctx, rpc, change)
			if err != nil {
				t.Fatal(err)
			}
			w.progress(profileSample{traffic: status, seconds: 9})
		case result := <-w.choiceDone:
			t.Fatal("switch not applied", result.err)
		case <-time.After(3 * time.Second):
			t.Fatal("missing switch")
		}
		result := <-w.choiceDone
		if !w.routePreflight(ctx, result.err) || result.err != nil || w.state.Phase != "connected" || w.state.Seconds != 9 || w.list.routes.Mode != mode || rpc.active != (mode == routing.ModeAuto) {
			t.Fatal("live switch", result.err)
		}
		if w.traffic != s || ctx.Err() != nil {
			t.Fatal("replaced session")
		}
	}
	w.routeCommand(ctx, routeAction(t, w, `"service":{"id":"steam","direction":"direct"}`))
	if w.choiceDone != nil || w.routeError != "unsupported" {
		t.Fatal("edited unavailable service")
	}
	w.totals.traffic.finding = "whitelist"
	if routeSnapshot(t, w).Overrides {
		t.Fatal("overrides not paused")
	}
	old := w.totals
	w.handle(ctx, command{Action: "disconnect"})
	w.finish(context.Canceled)
	w.routeStopped(t.Context())
	if w.traffic != nil || routeSnapshot(t, w).Finding != "" || !routeSnapshot(t, w).Overrides {
		t.Fatal("disconnect retained network")
	}
	if _, err := pollProfileTraffic(ctx, rpc); !errors.Is(err, context.Canceled) {
		t.Fatal("old session polled", err)
	}
	w.trafficSession(t.Context())
	w.cancel, w.state.Phase = cancel, "connected"
	w.progress(old)
	if got := routeSnapshot(t, w); got.Finding != "checking" || !got.Overrides {
		t.Fatal("old network published in a new connection")
	}
}

func TestProfileTrafficFailedEdit(t *testing.T) {
	for _, failure := range []string{"sql", "rpc", "cancel", "rollback"} {
		t.Run(failure, func(t *testing.T) {
			w := routeFixture(t, false)
			routeWrite(t, w, `"mode":"smart"`)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			w.cancel, w.state.Phase = cancel, "connected"
			ctx, _ = trafficBinding(t, w, ctx)
			s := w.traffic
			rpc := &trafficRecorder{ctx: ctx}
			if failure == "sql" {
				if _, err := w.source.DB.Exec("CREATE TRIGGER reject_route BEFORE UPDATE OF prefs ON crown_library BEGIN SELECT RAISE(ABORT,'reject'); END"); err != nil {
					t.Fatal(err)
				}
			}
			w.routeCommand(ctx, routeAction(t, w, `"mode":"auto"`))
			switch failure {
			case "rpc", "rollback":
				change := <-s.changes
				if failure == "rpc" {
					rpc.fail = "CrownQueryAutoState"
				} else {
					w.cancelChoice()
				}
				_, err := s.switchMode(ctx, rpc, change)
				if failure == "rpc" && err == nil || failure == "rollback" && (err != nil || s.mode != routing.ModeSmart || rpc.active) {
					t.Fatal("failed switch", err)
				}
			case "cancel":
				w.handle(ctx, command{Action: "disconnect"})
			}
			result := <-w.choiceDone
			if result.err == nil || !w.routePreflight(ctx, result.err) || w.list.routes.Mode != routing.ModeSmart {
				t.Fatal("write succeeded despite failure")
			}
			list, err := w.source.load(t.Context(), nil)
			if err != nil || list.generation != w.list.generation || list.routes.Mode != routing.ModeSmart {
				t.Fatal("persisted failed edit", err)
			}
		})
	}
}

func TestProfileTrafficExperience(t *testing.T) {
	w := routeFixture(t, false)
	choice := routing.AutoChoice()
	list, err := w.source.load(t.Context(), &profileChange{choice: &choice, current: &w.list})
	if err != nil {
		t.Fatal(err)
	}
	w.list = list
	w.idle()
	routeWrite(t, w, `"mode":"smart"`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.cancel, w.state.Phase = cancel, "connected"
	ctx, adapted := trafficBinding(t, w, ctx)
	s := w.traffic
	if s == nil || s.choice.Kind != routing.ChoiceAuto || sessionExperience(ctx) == nil {
		t.Fatal("missing traffic or selector session")
	}
	plan := routePlan(t, w)
	var before, after struct {
		Outbounds []map[string]json.RawMessage `json:"outbounds"`
	}
	if json.Unmarshal(plan, &before) != nil || json.Unmarshal(adapted, &after) != nil || len(before.Outbounds) != 4 || len(after.Outbounds) != 4 {
		t.Fatal("selector members missing")
	}
	if string(after.Outbounds[0]["type"]) != `"auto-selector"` || string(before.Outbounds[0]["type"]) != `"crown-auto-selector"` {
		t.Fatal("selector was not adapted")
	}
	for _, h := range []map[string]json.RawMessage{before.Outbounds[0], after.Outbounds[0]} {
		delete(h, "type")
		delete(h, "restore_selected")
	}
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(after)
	if !bytes.Equal(a, b) {
		t.Fatal("selector translation changed order or membership")
	}
	p := prepareExperience(ctx, s.prepare(), adapted)
	if !p.Overlay || p.AutoSelectorTag != "proxy" || !slices.Equal(p.ManagedSelectorTags, []string{"proxy"}) {
		t.Fatal("lost overlay or selector")
	}
	w.routeCommand(t.Context(), routeAction(t, w, `"mode":"auto"`))
	select {
	case change := <-s.changes:
		if _, err := s.switchMode(ctx, &trafficRecorder{ctx: ctx}, change); err != nil {
			t.Fatal(err)
		}
	case result := <-w.choiceDone:
		t.Fatal("live plan differs from preflight", result.err)
	case <-time.After(10 * time.Second):
		t.Fatal("no switch request")
	}
	result := <-w.choiceDone
	if !w.routePreflight(ctx, result.err) || result.err != nil || w.list.routes.Mode != routing.ModeAuto {
		t.Fatal("failed live change", result.err)
	}
}
