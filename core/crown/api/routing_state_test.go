package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/routing"
	"ThroneCore/internal/boxmain"
	"ThroneCore/internal/routetest"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/srs"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"
)

// ruleSetServer serves the .srs of a set with the domain example.org while ok holds, else 403 Forbidden, as
// raw.githubusercontent.com answered in the VM checks of #191.
func ruleSetServer(t *testing.T, ok *atomic.Bool) *httptest.Server {
	t.Helper()
	var content bytes.Buffer
	err := srs.Write(&content, option.PlainRuleSet{Rules: []option.HeadlessRule{{
		Type:           C.RuleTypeDefault,
		DefaultOptions: option.DefaultHeadlessRule{DomainSuffix: []string{"example.org"}},
	}}}, C.RuleSetVersionCurrent)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !ok.Load() {
			http.Error(w, "rate limited", http.StatusForbidden)
			return
		}
		_, _ = w.Write(content.Bytes())
	}))
	t.Cleanup(server.Close)
	return server
}

// A service set (geosite-ea, through a mirror at url) routes example.org direct; everything else goes to "proxy".
func ruleSetConfig(url, cachePath string) []byte {
	return []byte(`{
	  "log": {"level": "warn"},
	  "outbounds": [{"type": "direct", "tag": "proxy"}, {"type": "direct", "tag": "direct"}],
	  "route": {
	    "rules": [{"rule_set": ["geosite-ea"], "outbound": "direct"}],
	    "rule_set": [{"type": "remote", "tag": "geosite-ea", "format": "binary", "url": "` + url + `"}],
	    "final": "proxy"
	  },
	  "experimental": {"cache_file": {"enabled": true, "path": ` + quoted(cachePath) + `}}
	}`)
}

func quoted(path string) string {
	return `"` + strings.ReplaceAll(filepath.ToSlash(path), `"`, `\"`) + `"`
}

type ruleSetBox struct {
	box   *boxmain.Box
	rules []option.Rule
	start *Start
}

// startRuleSetBox starts config the way rpc.Start does: with the Start's Adjust step, which marks the service sets of
// the managed «Умный» profile (serviceRules) and nothing else.
func startRuleSetBox(t *testing.T, config []byte, serviceRules bool) (*ruleSetBox, error) {
	t.Helper()
	started := &ruleSetBox{start: &Start{serviceRules: serviceRules}}
	box, cancel, err := boxmain.Create(config, nil, started.start.Adjust, func(options *option.Options) {
		started.rules = options.Route.Rules
	})
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { box.CloseWithTimeout(cancel, 5*time.Second, t.Log, true) })
	started.box = box
	return started, nil
}

func (b *ruleSetBox) outboundFor(t *testing.T, domain string) string {
	t.Helper()
	query, err := routetest.Parse(routetest.Request{Domain: domain, Port: 443, Network: "tcp"})
	if err != nil {
		t.Fatal(err)
	}
	env := routetest.Running(b.box, b.rules)
	defer env.Close()
	result := env.Test(context.Background(), query)
	if result.Error != "" || result.Action != C.RuleActionTypeRoute {
		t.Fatalf("%s: %+v", domain, result)
	}
	return result.Outbound
}

func useEAList(t *testing.T) routing.List {
	t.Helper()
	previous := RoutingServices
	t.Cleanup(func() { RoutingServices = previous })
	list, err := routing.Parse([]byte(`{"version": 1, "services": [
	  {"id": "steam", "title": "Steam", "default": "direct", "rules": [{"ruleSets": [{"source": "metacubex", "name": "steam"}]}]},
	  {"id": "ea", "title": "EA", "default": "direct", "rules": [{"ruleSets": [{"source": "metacubex", "name": "ea"}]}]}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	RoutingServices = func() routing.List { return list }
	return list
}

// #191: a service set that cannot download at the start no longer fails it. The set matches nothing, so the service
// goes by the rules after it, and CrownQueryRoutingState names the service until a download succeeds.
func TestServiceRuleSetUnavailableAtStartStartsEmpty(t *testing.T) {
	list := useEAList(t)
	var ok atomic.Bool
	server := ruleSetServer(t, &ok)
	started, err := startRuleSetBox(t, ruleSetConfig(server.URL+"/geosite-ea.srs", filepath.Join(t.TempDir(), "cache.db")), true)
	if err != nil {
		t.Fatalf("the start failed on an unavailable service set (core-patches/sing-box/0004 missing? run core-patches/apply.sh): %v", err)
	}
	if got := started.outboundFor(t, "www.example.org"); got != "proxy" {
		t.Errorf("before the set loads: example.org goes to %q, want the rules after it (proxy)", got)
	}
	if got := unavailableServices(started.box.Context(), started.start.optionalSets, list); !slices.Equal(got, []string{"ea"}) {
		t.Errorf("unavailable %v, want [ea]", got)
	}

	// The updater's retry, without waiting its minute.
	ok.Store(true)
	set, loaded := service.FromContext[adapter.Router](started.box.Context()).RuleSet("geosite-ea")
	if !loaded {
		t.Fatal("the core has no geosite-ea")
	}
	if err := set.(adapter.UpdatableRuleSet).Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := started.outboundFor(t, "www.example.org"); got != "direct" {
		t.Errorf("after the set loads: example.org goes to %q, want direct", got)
	}
	if got := unavailableServices(started.box.Context(), started.start.optionalSets, list); len(got) != 0 {
		t.Errorf("unavailable %v after the set loaded, want none", got)
	}
}

// A set that is not a service's still fails the start, as in Throne; so does a service's set named by a profile of the
// classic interface (no overlay asked for), where a rule of the user's own may use it.
func TestOtherRuleSetUnavailableAtStartFailsIt(t *testing.T) {
	for _, tc := range []struct {
		name         string
		eaListed     bool
		serviceRules bool
	}{
		{"not a service's set", false, true},
		{"classic profile", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.eaListed {
				useEAList(t)
			} else {
				previous := RoutingServices
				t.Cleanup(func() { RoutingServices = previous })
				RoutingServices = func() routing.List { return routing.List{} }
			}
			var ok atomic.Bool
			server := ruleSetServer(t, &ok)
			_, err := startRuleSetBox(t, ruleSetConfig(server.URL+"/geosite-ea.srs", filepath.Join(t.TempDir(), "cache.db")), tc.serviceRules)
			if err == nil || !strings.Contains(err.Error(), "initial rule-set: geosite-ea") {
				t.Fatalf("want the start to fail on geosite-ea, got %v", err)
			}
		})
	}
}

// CrownPrepareStart asks for service rules exactly when it asks for the overlay: the managed «Умный» profile.
func TestPrepareStartServiceRulesFollowOverlay(t *testing.T) {
	forget(t)
	prepare(t, &PrepareStartRequest{})
	if TakeStart().serviceRules {
		t.Error("a Start without the overlay marks service sets")
	}
	prepare(t, overlayRequest())
	if !TakeStart().serviceRules {
		t.Error("a Start with the overlay leaves service sets required")
	}
}

// A set downloaded once stays in the cache file and serves the next start when the download fails: the last good copy
// of sing-box's cache_file, which ADR 0012 relies on.
func TestCachedRuleSetServesStartWhenDownloadFails(t *testing.T) {
	list := useEAList(t)
	var ok atomic.Bool
	ok.Store(true)
	server := ruleSetServer(t, &ok)
	config := ruleSetConfig(server.URL+"/geosite-ea.srs", filepath.Join(t.TempDir(), "cache.db"))

	first, err := startRuleSetBox(t, config, true)
	if err != nil {
		t.Fatal(err)
	}
	first.box.CloseWithTimeout(func() {}, 5*time.Second, t.Log, true)

	ok.Store(false)
	second, err := startRuleSetBox(t, config, true)
	if err != nil {
		t.Fatalf("the cached set did not serve the start: %v", err)
	}
	if got := second.outboundFor(t, "www.example.org"); got != "direct" {
		t.Errorf("example.org goes to %q, want direct by the cached set", got)
	}
	if got := unavailableServices(second.box.Context(), second.start.optionalSets, list); len(got) != 0 {
		t.Errorf("unavailable %v with a cached set, want none", got)
	}
}

func TestUnavailableServicesWithoutCore(t *testing.T) {
	if got := unavailableServices(nil, map[string][]string{"geosite-ea": {"ea"}}, routing.List{}); got != nil {
		t.Errorf("no core: %v", got)
	}
	payload, err := Handlers()["CrownQueryRoutingState"](context.Background(), nil)
	if err != nil || len(payload) != 0 {
		t.Errorf("no core: payload %v, err %v", payload, err)
	}
}
