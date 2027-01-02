package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/selector/experience"
)

// Reopen through the private client's first-run path. No manager, core,
// watcher or transport is constructed. Only the RPC recorder sees a plan.
func reopenRouteWindow(t *testing.T, w *profileWindow) *profileWindow {
	t.Helper()
	dir := w.source.systemDir
	if err := w.source.DB.Close(); err != nil {
		t.Fatal(err)
	}
	src, err := freshSource(t.Context(), dir, freshOptions(false))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { src.DB.Close() })
	src.systemDir = dir
	list, err := src.load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	next := &profileWindow{source: src, list: list}
	next.state.Visible = true
	next.idle()
	return next
}

func routeSQL(t *testing.T, w *profileWindow, query string) {
	t.Helper()
	if _, err := w.source.DB.ExecContext(t.Context(), query); err != nil {
		t.Fatal(err)
	}
}

// The trigger permits the UPDATE and both readbacks. Only SQLite COMMIT
// fails, after the stream has acknowledged the prospective mode.
func TestPrivateRouteCommitRetry(t *testing.T) {
	for _, learning := range []bool{true, false} {
		t.Run(fmt.Sprintf("learning=%t", learning), func(t *testing.T) {
			w := experienceAuto(t, false)
			if !learning {
				experienceEdit(t, w, "off")
			}
			routeWrite(t, w, `"mode":"smart"`)
			before := w.list
			live, cancel := context.WithCancel(t.Context())
			defer cancel()
			w.cancel, w.state.Phase = cancel, "connected"
			ctx, raw := trafficBinding(t, w, live)
			s := w.traffic
			rpc := &experienceRPC{}
			if s == nil || s.start(ctx, rpc, raw) != nil || rpc.prepare.AutoLearning != learning {
				t.Fatal("unbound traffic session")
			}
			keeper := sessionExperience(ctx)
			if learning != (keeper != nil) || learning && keeper.keeper == nil {
				t.Fatal("unexpected learning session")
			}
			routeSQL(t, w, `CREATE TABLE fail_route(id INTEGER REFERENCES route_profiles(id) DEFERRABLE INITIALLY DEFERRED);
 CREATE TRIGGER reject_route AFTER UPDATE OF prefs ON crown_library BEGIN INSERT INTO fail_route VALUES(-1); END`)
			cmd := routeAction(t, w, `"mode":"auto"`)
			for _, fail := range []bool{true, false} {
				if !fail {
					routeSQL(t, w, "DROP TRIGGER reject_route")
				}
				revision := rpc.trafficRecorder.revision
				w.routeCommand(t.Context(), cmd)
				if w.choiceDone == nil {
					t.Fatal("mode selection refused", w.routeError)
				}
				var change trafficChange
				select {
				case change = <-s.changes:
				case result := <-w.choiceDone:
					t.Fatal("did not reach stream", result.err)
				case <-time.After(5 * time.Second):
					t.Fatal("missing switch")
				}
				status, err := s.switchMode(ctx, rpc, change)
				if err != nil {
					t.Fatal(err)
				}
				w.progress(profileSample{traffic: status, seconds: 23})
				result := <-w.choiceDone
				if !w.routePreflight(t.Context(), result.err) || w.routeJob != nil || w.choiceDone != nil {
					t.Fatal("unfinished mode change")
				}
				if w.traffic != s || live.Err() != nil || w.state.Phase != "connected" || w.state.Seconds != 23 || sessionExperience(ctx) != keeper {
					t.Fatal("lost running session")
				}
				mode, gen := routing.ModeAuto, before.generation+1
				if fail {
					mode, gen = routing.ModeSmart, before.generation
					if !errors.Is(result.err, errProfileData) || w.routeError != "save" || rpc.trafficRecorder.revision != revision+2 || w.list.settings != before.settings {
						t.Fatal("failed commit was not compensated", result.err)
					}
				} else if result.err != nil || w.routeError != "" || rpc.trafficRecorder.revision != revision+1 {
					t.Fatal("retry failed", result.err)
				}
				v := routeSnapshot(t, w)
				if !v.Editable || v.Mode != mode || s.mode != mode || status.mode != mode || rpc.active == fail || w.list.generation != gen || w.list.routes.Detect == fail {
					t.Fatal("stream and owner disagree")
				}
				disk, err := w.source.load(t.Context(), nil)
				if err != nil || disk.generation != gen || disk.settings != w.list.settings || disk.routes.Mode != mode || disk.learning != learning {
					t.Fatal("library unusable after mode commit", err)
				}
			}
			finishExperience(ctx, rpc)
			cancel()
			w = reopenRouteWindow(t, w)
			if w.list.generation != before.generation+1 || w.list.routes.Mode != routing.ModeAuto || w.list.learning != learning {
				t.Fatal("retry not durable")
			}
		})
	}
}

// A stale catalog must fail even when the member set is unchanged.
// Reopen between every start, including the opt-out and opt-in transitions.
func TestPrivateRouteOrderAndRestart(t *testing.T) {
	w := experienceAuto(t, false)
	routeWrite(t, w, `"mode":"smart"`)
	routeSQL(t, w, `UPDATE groups SET profiles_json=json_array(json_extract(profiles_json,'$[1]'),json_extract(profiles_json,'$[0]'))`)
	if _, err := clientRequest(t, w, &ProfileConnector{}); !errors.Is(err, catalog.ErrChanged) {
		t.Fatal("stale selector order accepted", err)
	}
	w = reopenRouteWindow(t, w)
	sel, err := w.list.view.Selector()
	if err != nil || len(sel.Spec.Members()) != 2 {
		t.Fatal("missing members", err)
	}
	ids := sel.Spec.Members()
	wl, ordinary := fmt.Sprintf("member-%d", ids[0]), fmt.Sprintf("member-%d", ids[1])
	path := filepath.Join(w.source.systemDir, routing.MemoryPath)
	var saved, dns []byte
	for _, step := range []struct {
		mode     routing.Mode
		edit     string
		learning bool
	}{
		{routing.ModeSmart, "", true},
		{routing.ModeAuto, "", true},
		{routing.ModeWhitelist, "off", false},
		{routing.ModeAuto, "", false},
		{routing.ModeWhitelist, "on", true},
		{routing.ModeSmart, "", true},
	} {
		if step.edit != "" {
			experienceEdit(t, w, step.edit)
		}
		if w.list.routes.Mode != step.mode {
			routeWrite(t, w, fmt.Sprintf(`"mode":%q`, step.mode))
		}
		w = reopenRouteWindow(t, w)
		if w.list.routes.Mode != step.mode || w.list.learning != step.learning || w.list.view.Selection.Effective != routing.AutoChoice() {
			t.Fatal("wrong reopened policy", step)
		}
		ctx, config := trafficBinding(t, w, t.Context())
		var plan struct {
			DNS   json.RawMessage
			Route struct {
				Resolver json.RawMessage `json:"default_domain_resolver"`
			}
			Outbounds []struct {
				Type, Tag, Strategy string
				Outbounds           []string
				Tiers               [][]string
			}
		}
		if json.Unmarshal(config, &plan) != nil || len(plan.Outbounds) != 4 || !trafficDNS(plan.DNS, plan.Route.Resolver) {
			t.Fatal("member plan or DNS lost", step)
		}
		if dns == nil {
			dns = plan.DNS
		}
		h := plan.Outbounds[0]
		wantType := routing.SelectorType
		if step.learning {
			wantType = "auto-selector"
		}
		want := []string{ordinary, wl}
		tiers := [][]string{{ordinary}}
		overlay := step.mode != routing.ModeWhitelist
		if !overlay {
			want = []string{wl, ordinary}
			tiers = [][]string{{wl}, {ordinary}}
		}
		if !bytes.Equal(dns, plan.DNS) || h.Type != wantType || h.Tag != "proxy" || h.Strategy != "priority" || !slices.Equal(h.Outbounds, want) || !slices.EqualFunc(h.Tiers, tiers, slices.Equal[[]string]) || plan.Outbounds[1].Tag != ordinary || plan.Outbounds[2].Tag != wl || plan.Outbounds[3].Tag != "direct" {
			t.Fatal("changed selector, member or resolver order", step, h.Outbounds, h.Tiers)
		}
		rpc := &experienceRPC{}
		if overlay {
			if w.traffic == nil || w.traffic.start(ctx, rpc, config) != nil || !rpc.prepare.Overlay || rpc.prepare.AutoSelectorTag != "proxy" || rpc.active != (step.mode == routing.ModeAuto) {
				t.Fatal("traffic preparation", step)
			}
		} else if w.traffic != nil {
			t.Fatal("whitelist acquired live overlay")
		} else if step.learning && (startExperience(ctx, rpc, config) != nil || rpc.prepare.AutoWhitelistSelectorTag != "proxy" || rpc.prepare.Overlay) {
			t.Fatal("whitelist learning preparation")
		}
		if step.learning {
			if !rpc.prepare.AutoLearning || !bytes.Equal(rpc.prepare.AutoMemory, saved) {
				t.Fatal("experience changed across restart", step)
			}
			if saved == nil {
				now := time.Now()
				memory := experience.New()
				view := memory.View(map[string]string{ordinary: "synthetic-server"}, map[string]string{"proxy": "auto"})
				view.Enter("synthetic-network")
				view.Picked("proxy", ordinary, now)
				rpc.data, rpc.revision = memory.Export(now)
			}
		} else if sessionExperience(ctx) != nil || rpc.prepare != nil && (rpc.prepare.AutoLearning || len(rpc.prepare.AutoMemory) > 0) {
			t.Fatal("opt-out disclosed memory")
		}
		finishExperience(ctx, rpc)
		if step.learning != (len(rpc.asked) == 1) || !step.learning && len(rpc.asked) != 0 {
			t.Fatal("unexpected memory requests", step)
		}
		disk, err := os.ReadFile(path)
		if err != nil || len(disk) == 0 || bytes.Contains(disk, []byte("synthetic-")) || saved != nil && !bytes.Equal(saved, disk) {
			t.Fatal("private memory changed", err)
		}
		saved = disk
	}
}

// A private route has no rule payload or custom DNS body. Preserve the
// effective choice for display and reject any lossy fallback to the proxy.
func TestPrivateRoutePrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, sql  string
		group, dns bool
	}{
		{"local", `INSERT INTO route_rules VALUES(1,0)`, false, false},
		{"localDNS", `UPDATE route_profiles SET custom_dns=1`, false, true},
		{"resolver", `INSERT INTO settings VALUES('direct_dns','resolver.test')`, false, true},
		{"groupDNS", `INSERT INTO route_profiles(id,custom_dns) VALUES(2,1); UPDATE groups SET route_id=2`, true, true},
		{"groupRules", `UPDATE route_profiles SET custom_dns=1; INSERT INTO route_profiles(id) VALUES(2); INSERT INTO route_rules VALUES(2,0); UPDATE groups SET route_id=2`, true, false},
		{"remote", `UPDATE route_profiles SET is_remote=1`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := routeFixture(t, false)
			routeWrite(t, w, `"mode":"smart"`)
			old := w.list
			routeSQL(t, w, tc.sql)
			// An owner still displaying the old generation must not stop a
			// working session just because its reconnect confirmation was valid.
			live, cancel := context.WithCancel(t.Context())
			defer cancel()
			w.cancel, w.state.Phase = cancel, "connected"
			w.routeCommand(t.Context(), routeAction(t, w, `"mode":"whitelist"`))
			if w.choiceDone == nil {
				t.Fatal("no preflight")
			}
			result := <-w.choiceDone
			if result.err == nil || !w.routePreflight(t.Context(), result.err) || live.Err() != nil || w.routeJob != nil {
				t.Fatal("stale policy interrupted session")
			}
			cancel()
			w = reopenRouteWindow(t, w)
			v := routeSnapshot(t, w)
			id := int64(1)
			if tc.group {
				id = 2
			}
			if w.list.view.Routes.Effective() != id || v.Group != tc.group || v.DNS != tc.dns || v.Mode != routing.ModeCustom || v.Editable || v.Overrides || len(v.Modes) != 0 || w.list.port != 0 {
				t.Fatal("incorrect effective route or DNS", v.Mode, v.Group, v.DNS, w.list.port)
			}
			w.routeCommand(t.Context(), routeAction(t, w, `"mode":"auto"`))
			if w.choiceDone != nil || w.routeError != "unsupported" || w.list.settings != old.settings || w.list.generation != old.generation {
				t.Fatal("overrode existing route")
			}
			if _, err := clientRequest(t, w, &ProfileConnector{}); !errors.Is(err, catalog.ErrUnsupported) {
				t.Fatal("unsupported plan accepted", err)
			}
		})
	}
}
