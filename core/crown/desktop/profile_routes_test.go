package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
	services "ThroneCore/crown/routing"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"
)

// Synthetic local entries only. These tests never open a listener, ask
// the OS to change settings, launch a process or fetch any rule-set.
func routeFixture(t *testing.T, vm bool) *profileWindow {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "library")
	src, err := freshSource(t.Context(), dir, freshOptions(vm))
	if err != nil {
		t.Fatal(err)
	}
	src.systemDir = dir
	t.Cleanup(func() { src.DB.Close() })
	list, err := src.load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &profileWindow{source: src, list: list}
	w.state.Visible = true
	w.idle()
	importText(t, w, libA+"\n"+libB+"-WL")
	// Exercise the fixed route first. Selector tests switch to Auto explicitly.
	selectFirstFixed(t, w)
	if w.list.port == 0 || w.list.routes == nil {
		t.Fatal("missing launchable fixture")
	}
	return w
}

func routeSnapshot(t *testing.T, w *profileWindow) *routeView {
	t.Helper()
	var pages pagesView
	w.routePages(&pages)
	if pages.Routing == nil {
		t.Fatal("missing routes")
	}
	return pages.Routing
}

func routeAction(t *testing.T, w *profileWindow, field string) json.RawMessage {
	t.Helper()
	v := routeSnapshot(t, w)
	return json.RawMessage(fmt.Sprintf(`{"revision":%q,"reconnect":%t,%s}`, v.Revision, v.Reconnect, field))
}

func routeWrite(t *testing.T, w *profileWindow, field string) {
	t.Helper()
	w.routeCommand(t.Context(), routeAction(t, w, field))
	if w.choiceDone == nil {
		t.Fatal("write not started", w.routeError)
	}
	result := <-w.choiceDone
	w.finishChoice(result)
	w.routeSaved(t.Context(), result.err)
	if result.err != nil || w.routeJob != nil {
		t.Fatal("route write", result.err)
	}
}

func routePlan(t *testing.T, w *profileWindow) []byte {
	t.Helper()
	ctx := t.Context()
	tx, err := w.source.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var rev int64
	var prefs []byte
	if err = tx.QueryRowContext(ctx, readLibrarySettings).Scan(&rev, &prefs); err != nil || rev != w.list.generation {
		t.Fatal("snapshot", err)
	}
	v := w.list.view
	var req connection.Request
	if v.Selection.Effective.Kind == routing.ChoiceServer {
		req, err = v.ListenerRequest(ctx, tx, prefs, w.list.system)
	} else {
		req, _, err = v.SelectorRequest(ctx, tx, prefs, w.list.system, profileCheckURL)
	}
	if err != nil {
		t.Fatal(err)
	}
	base := bytes.Clone(req.Config)
	if err = w.list.routes.apply(ctx, tx, v, prefs, &req); err != nil {
		t.Fatal(err)
	}
	if w.list.routes.plain() && !bytes.Equal(base, req.Config) {
		t.Fatal("plain route modified")
	}
	var before, after map[string]json.RawMessage
	if json.Unmarshal(base, &before) != nil || json.Unmarshal(req.Config, &after) != nil {
		t.Fatal("broken config")
	}
	for _, key := range []string{"dns", "inbounds", "experimental", "endpoints"} {
		if !bytes.Equal(before[key], after[key]) {
			t.Fatal("overwritten", key)
		}
	}
	// Parse exactly the generated section with the core's option decoder.
	parsed, err := sjson.UnmarshalExtendedContext[option.RouteOptions](ctx, after["route"])
	if err != nil || parsed.Final != "proxy" || parsed.DefaultDomainResolver.Server != "dns-local" {
		t.Fatal("invalid route", err)
	}
	for _, set := range parsed.RuleSet {
		if set.RemoteOptions.Optional || set.RemoteOptions.HTTPClient == nil || set.RemoteOptions.HTTPClient.Detour != "proxy" {
			t.Fatal("optional or unprotected download")
		}
	}
	return req.Config
}

func TestProfileRoutesComposeAndReload(t *testing.T) {
	w := routeFixture(t, false)
	plain := routePlan(t, w)
	stale := routeAction(t, w, `"mode":"whitelist"`)
	routeWrite(t, w, `"mode":"smart"`)
	w.routeCommand(t.Context(), stale)
	if w.routeError != "changed" || w.choiceDone != nil {
		t.Fatal("stale edit")
	}
	routeWrite(t, w, `"service":{"id":"steam","direction":"vpn"}`)
	routeWrite(t, w, `"add":{"kind":"domain","value":"EXAMPLE.Test","direction":"direct"}`)
	routeWrite(t, w, `"add":{"kind":"domain","value":"x.example.test","direction":"vpn"}`)
	path := filepath.Join(t.TempDir(), "private-parent", "program.exe")
	quoted, _ := json.Marshal(path)
	routeWrite(t, w, fmt.Sprintf(`"add":{"kind":"program","value":%s,"direction":"direct"}`, quoted))
	reloaded, err := w.source.load(t.Context(), nil)
	if err != nil || !reloaded.routes.same(w.list.routes.routePolicy) {
		t.Fatal("lost route", err)
	}
	w.list = reloaded
	v := routeSnapshot(t, w)
	data, _ := json.Marshal(v)
	if !v.Overrides || v.Total != 3 || v.DirectCount != 2 || v.VPNCount != 1 || v.Rules[2].Title != "program.exe" ||
		bytes.Contains(data, []byte("private-parent")) || bytes.Contains(data, []byte("one.example.test")) {
		t.Fatal("unsafe or incorrect projection")
	}
	var plan struct {
		Route struct {
			Rules []struct {
				Outbound string
				Domain   []string
				Suffix   []string `json:"domain_suffix"`
				Program  []string `json:"process_path"`
				Set      []string `json:"rule_set"`
			}
		}
	}
	if json.Unmarshal(routePlan(t, w), &plan) != nil {
		t.Fatal("bad plan")
	}
	r := plan.Route.Rules
	if len(r) < 8 || r[0].Outbound != "proxy" || !slices.Contains(r[0].Domain, "www.gstatic.com") ||
		r[2].Outbound != "direct" || !slices.Contains(r[3].Program, path) || r[3].Outbound != "direct" ||
		!slices.Contains(r[4].Suffix, "x.example.test") || r[4].Outbound != "proxy" || !slices.Contains(r[5].Suffix, "example.test") ||
		!slices.Contains(r[6].Set, "geosite-steam") || r[6].Outbound != "proxy" || !slices.Contains(r[len(r)-1].Set, "geoip-ru") {
		t.Fatal("broken priority or direction")
	}
	routeWrite(t, w, `"change":{"id":1,"direction":"vpn"}`)
	routeWrite(t, w, `"remove":2`)
	routeWrite(t, w, `"mode":"whitelist"`)
	wl := routePlan(t, w)
	if bytes.Contains(wl, []byte("rule_set")) || bytes.Contains(wl, []byte("process_path")) || bytes.Contains(wl, []byte("domain_suffix")) || routeSnapshot(t, w).Overrides {
		t.Fatal("whitelists leaked overrides")
	}
	routeWrite(t, w, `"mode":"proxy"`)
	if !bytes.Equal(plain, routePlan(t, w)) || len(w.list.routes.Own) != 2 || w.list.routes.Own[0].Direction != services.VPN {
		t.Fatal("proxy did not restore base or retain paused rules")
	}
}

func TestProfileRoutesSelector(t *testing.T) {
	w := routeFixture(t, false)
	choice := routing.AutoChoice()
	next, err := w.source.load(t.Context(), &profileChange{choice: &choice, current: &w.list})
	if err != nil {
		t.Fatal(err)
	}
	w.list = next
	w.idle()
	for _, mode := range []string{"smart", "auto", "whitelist"} {
		routeWrite(t, w, `"mode":"`+mode+`"`)
		var plan struct {
			Outbounds []struct {
				Tag, Strategy string
				Tiers         [][]string
				Outbounds     []string
			}
		}
		if json.Unmarshal(routePlan(t, w), &plan) != nil || len(plan.Outbounds) != 4 {
			t.Fatal("selector plan")
		}
		header := plan.Outbounds[0]
		want := []string{plan.Outbounds[1].Tag, plan.Outbounds[2].Tag}
		explicit := 1
		if mode == "whitelist" {
			slices.Reverse(want)
			explicit = 2
		}
		if header.Strategy != "priority" || len(header.Tiers) != explicit || !slices.Equal(header.Outbounds, want) ||
			!slices.Equal(slices.Concat(header.Tiers...), want[:explicit]) {
			t.Fatal("selector tiers", mode)
		}
	}
}

func TestProfileRoutesInvalidAndReadOnly(t *testing.T) {
	for _, s := range []string{"", ".", "10.0.0.1", "https://user:pass@name.test", "a..test", "one.test:53", "*.", "@", "x\n.test", "a\u202eb.test", strings.Repeat("x", 64) + ".test"} {
		if routeValue(routing.OwnDomain, s) != "" {
			t.Fatal("invalid domain accepted")
		}
	}
	if routeValue(routing.OwnDomain, "Пример.РФ") != "xn--e1afmkfd.xn--p1ai" {
		t.Fatal("IDNA")
	}
	for _, path := range []string{"app", "../app", "*", "/", "/x/../app", "/dir/", "/x\napp"} {
		if routeValue(routing.OwnProgram, path) != "" {
			t.Fatal("invalid path accepted")
		}
	}
	w := routeFixture(t, false)
	routeWrite(t, w, `"mode":"smart"`)
	for _, s := range []string{`"add":{"kind":"domain","value":"https://host.test","direction":"vpn"}`, `"mode":"automatic"`, `"mode":"proxy","mode":"smart"`, `"mode":"proxy","remove":1`, `"service":{"id":"unknown","direction":"vpn"}`, `"service":{"id":"steam","direction":"direct","url":"https://example.test"}`, `"change":{"id":-1,"direction":"vpn"}`, `"remove":1`, `"mode":null`} {
		w.routeCommand(t.Context(), routeAction(t, w, s))
		if w.choiceDone != nil || w.routeError == "" {
			t.Fatal("invalid command accepted")
		}
	}
	w.list.protection = protectionDefaults()
	w.list.protection.DNSCache = false
	if routeSnapshot(t, w).Editable {
		t.Fatal("overriding DNS")
	}
	w.list.protection = protectionSettings{}
	if _, err := w.source.DB.Exec(`INSERT INTO route_profiles(id,custom_dns) VALUES(2,1); UPDATE groups SET route_id=2; INSERT INTO route_rules VALUES(2,0)`); err != nil {
		t.Fatal(err)
	}
	fresh, err := w.source.load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	w.list = fresh
	w.idle()
	v := routeSnapshot(t, w)
	if v.Editable || !v.Group || !v.DNS || v.Mode != routing.ModeCustom || fresh.port != 0 {
		t.Fatal("overrode group route")
	}
	vm := routeFixture(t, true)
	vm.routeCommand(t.Context(), routeAction(t, vm, `"mode":"smart"`))
	if vm.choiceDone != nil || routeSnapshot(t, vm).Editable || vm.routeError != "unsupported" {
		t.Fatal("VM escape")
	}
	routePlan(t, vm)
}

func TestProfileRoutesConfirmAndRace(t *testing.T) {
	for _, scenario := range []string{"stale", "exit", "cancel", "restore", "shutdown"} {
		t.Run(scenario, func(t *testing.T) {
			w := routeFixture(t, false)
			ctx := t.Context()
			live, cancel := context.WithCancel(ctx)
			defer cancel()
			w.cancel, w.state.Phase = cancel, "connected"
			cmd := routeAction(t, w, `"mode":"smart"`)
			w.routeCommand(ctx, bytes.Replace(cmd, []byte("true"), []byte("false"), 1))
			if w.choiceDone != nil || live.Err() != nil {
				t.Fatal("stopped without confirmation")
			}
			if scenario == "stale" {
				if _, err := w.source.DB.Exec("UPDATE crown_library SET revision=revision+1"); err != nil {
					t.Fatal(err)
				}
			}
			w.routeCommand(ctx, cmd)
			if w.choiceDone == nil || live.Err() != nil {
				t.Fatal("no preflight")
			}
			if scenario == "exit" {
				w.finish(ErrProfilePath)
				w.routeStopped(ctx)
			}
			result := <-w.choiceDone
			if !w.routePreflight(ctx, result.err) || w.choiceDone != nil {
				t.Fatal("lost preflight")
			}
			switch scenario {
			case "stale":
				if !errors.Is(result.err, catalog.ErrChanged) || live.Err() != nil || w.state.Phase != "connected" {
					t.Fatal("stopped despite stale preflight")
				}
			case "exit":
				if w.state.Phase != "failed" {
					t.Fatal("natural exit hidden")
				}
			default:
				if w.state.Phase != "stopping" || live.Err() == nil {
					t.Fatal("missing confirmed stop")
				}
				stopErr := error(context.Canceled)
				if scenario == "cancel" {
					w.handle(ctx, command{Action: "disconnect"})
				}
				if scenario == "restore" {
					stopErr = errProxyRestore
				}
				w.finish(stopErr)
				w.routeStopped(ctx)
				if scenario == "shutdown" {
					if w.choiceDone == nil {
						t.Fatal("no commit")
					}
					result = <-w.choiceDone
					w.finishChoice(result)
					stopped, stop := context.WithCancel(ctx)
					stop()
					w.routeSaved(stopped, result.err)
					if result.err != nil || w.cancel != nil || w.list.routes.Mode != routing.ModeSmart {
						t.Fatal("unsafe restart")
					}
				}
			}
			if w.routeJob != nil || w.choiceDone != nil {
				t.Fatal("orphan route operation")
			}
		})
	}
}

func TestProfileRoutesRollbackAndPaging(t *testing.T) {
	w := routeFixture(t, false)
	ctx := t.Context()
	start := w.list
	p := routePolicy{Mode: routing.ModeSmart}
	for i := range routing.MaxOwnRules {
		p.Own = append(p.Own, routing.OwnRule{Kind: routing.OwnDomain, Value: fmt.Sprintf("s%d.example.test", i), Direction: services.Direct})
	}
	if _, err := w.source.DB.Exec("CREATE TRIGGER reject_route BEFORE UPDATE OF prefs ON crown_library BEGIN SELECT RAISE(ABORT,'reject'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.source.saveRoute(ctx, start, p, false); err == nil {
		t.Fatal("failed commit reported success")
	}
	fresh, err := w.source.load(ctx, nil)
	if err != nil || fresh.generation != start.generation || fresh.settings != start.settings || !fresh.routes.plain() {
		t.Fatal("failed commit modified library")
	}
	if _, err = w.source.DB.Exec("DROP TRIGGER reject_route"); err != nil {
		t.Fatal(err)
	}
	w.list, err = w.source.saveRoute(ctx, start, p, false)
	if err != nil {
		t.Fatal(err)
	}
	w.idle()
	w.routeCommand(ctx, routeAction(t, w, `"offset":504`))
	v := routeSnapshot(t, w)
	if v.Total != 512 || v.Offset != 504 || len(v.Rules) != 8 || v.Rules[7].ID != 512 || v.DirectCount != 512 {
		t.Fatal("missing last page")
	}
	w.routeCommand(ctx, routeAction(t, w, `"remove":1`))
	if w.choiceDone != nil || w.routeError != "invalid" {
		t.Fatal("edited hidden rule")
	}
	w.routeCommand(ctx, routeAction(t, w, `"add":{"kind":"domain","direction":"direct","value":"more.example.test"}`))
	if w.choiceDone != nil || w.routeError != "invalid" {
		t.Fatal("exceeded rule limit")
	}
	routeWrite(t, w, `"remove":512`)
	if len(w.list.routes.Own) != 511 || len(p.Own) != 512 || p.Own[511].Value == "" {
		t.Fatal("mutated prior generation")
	}
}

func TestProfileRoutesRefuseCorruptSettings(t *testing.T) {
	w := routeFixture(t, false)
	for _, policy := range []string{
		`null`, `{"mode":"smart"}`, `{"mode":"auto","choices":{},"own":[]}`,
		`{"mode":"proxy","choices":{},"own":[],"future":1}`,
		`{"mode":"smart","choices":{"steam":"bad"},"own":[]}`,
		`{"mode":"smart","choices":{},"own":[{"kind":"domain","direction":"vpn","value":"*.Example.Test"}]}`,
	} {
		prefs := []byte(`{"connection_method":"proxy_only","traffic_mode":"custom","simple_routing":` + policy + `}`)
		if _, err := w.source.DB.Exec("UPDATE crown_library SET prefs=?", prefs); err != nil {
			t.Fatal(err)
		}
		if _, err := w.source.load(t.Context(), nil); err == nil {
			t.Fatal("invalid routing was accepted")
		}
	}
}
