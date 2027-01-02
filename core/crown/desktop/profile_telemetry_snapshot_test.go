package desktop

import (
	"context"
	"database/sql"
	"reflect"
	"testing"

	"ThroneCore/crown/desktop/routing"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
)

// No repository, renderer, live telemetry client or policy call is needed
// to project the already verified owner state.
func snapshotOwner(t *testing.T) *profileWindow {
	t.Helper()
	w := &profileWindow{}
	w.telemetry = &telemetryclient.Client{}
	w.stand = &profileStand{registered: true, group: 7, pipe: &telemetryPipe{ctx: t.Context()}}
	w.source = ProfileSource{DB: &sql.DB{}, systemDir: "private-path", library: &profileLibrary{
		options: LibraryOptions{
			allowPlan: func(context.Context, []byte) bool { panic("plan") },
			AllowURL:  func(string) bool { panic("input") },
		},
	}}
	w.browser.disabled = map[int64]bool{}
	w.browser.items = []sourceSummary{{group: 7, host: "127.0.0.1", records: 1}}
	w.batch.roster = &refreshRoster{ids: []int64{7}, eligibility: &subscriptionEligibility{revision: 9, providers: 1, eligible: true}}
	p := interfaceSettings{Language: "ru", Theme: "dark", RefreshHours: 6}
	w.preferences = profilePreferences{current: p, desired: p}
	w.list.generation, w.list.port = 9, 2080
	w.list.label, w.list.group = "private-label", "private-group"
	w.list.routes = &routeSettings{vm: true, routePolicy: routePolicy{Mode: routeProxy}}
	w.list.protection = protectionSettings{MTU: 1430, IPv6: true, StrictRoute: true, DirectDNS: "localhost", DNSCache: true}
	v := &w.list.view
	v.State.Mode, v.Mode = routing.ModeCustom, routing.ModeCustom
	choice := routing.ServerChoice(123)
	v.Selection = routing.Resolved{Stored: choice, Effective: choice}
	v.State.Choice = choice.Encode()
	v.Servers.Subscriptions = []routing.Server{{ID: 123, Group: 7, Key: "private-key", Name: "private-name"}}
	return w
}

func TestStandSnapshotProjection(t *testing.T) {
	w := snapshotOwner(t)
	want := telemetryclient.Settings{
		Throne: map[string]any{
			"language": "ru", "inbound_socks_port": 2080, "sub_auto_update": 360,
			"vpn_mtu": 1430, "vpn_ipv6": true, "vpn_strict_route": true,
			"kill_switch": false, "dns_disable_cache": false,
		},
		Crown: map[string]any{
			"theme": "dark", "advanced_mode": false, "connection_method": "proxy_only", "traffic_mode": "custom",
			"auto_learning": false, "update_check_auto": false, "update_wifi_download": false,
		},
		Groups:   []telemetryclient.Group{{URL: standSubscription, IdentityOnly: true}},
		Selected: true, SelectedURL: standSubscription,
	}
	got, ok := w.standSnapshot()
	if !ok || !reflect.DeepEqual(got, want) || telemetry.ShortUUID(standSubscription) != "sub" {
		t.Fatal("snapshot differs from the closed set of committed values")
	}
	shown, unknown := store.SnapshotSettings(got.Throne, got.Crown)
	if unknown != 0 || len(shown) != len(got.Throne)+len(got.Crown) {
		t.Fatal("snapshot omitted or invented a setting")
	}
	got.Throne["language"], got.Crown["theme"], got.Groups[0].URL = "en", "light", ""
	again, ok := w.standSnapshot()
	if !ok || !reflect.DeepEqual(again, want) {
		t.Fatal("projection shared mutable state")
	}

	w.list.view.Selection = routing.Resolved{}
	w.list.view.State.Choice = "auto"
	w.list.protection = protectionSettings{}
	w.preferences.current.RefreshHours, w.preferences.desired.RefreshHours = 0, 0
	auto, ok := w.standSnapshot()
	if !ok || !auto.Auto || auto.Selected || auto.SelectedURL != "" || auto.SelectedName != "" ||
		len(auto.Throne) != 2 || auto.Throne["inbound_socks_port"] != 2080 || auto.Throne["language"] != "ru" {
		t.Fatal("uncommitted defaults or fixed server escaped into Auto")
	}
}

func TestStandSnapshotGuards(t *testing.T) {
	for name, change := range map[string]func(*profileWindow){
		"detached":     func(w *profileWindow) { w.source.library = nil },
		"ordinary":     func(w *profileWindow) { w.source.library.options.allowPlan = nil },
		"peer policy":  func(w *profileWindow) { w.source.library.peer = &telemetryPeerPolicy{} },
		"peer active":  func(w *profileWindow) { w.peer = &profileTelemetryPeer{} },
		"closed":       func(w *profileWindow) { w.stand = nil },
		"unregistered": func(w *profileWindow) { w.stand.registered = false },
		"no group":     func(w *profileWindow) { w.stand.group = 0 },
		"stopped": func(w *profileWindow) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			w.stand.pipe.ctx = ctx
		},
		"unreadable":       func(w *profileWindow) { w.browser.unavailable = true },
		"unknown archive":  func(w *profileWindow) { w.browser.disabled = nil },
		"archived":         func(w *profileWindow) { w.browser.disabled[7] = true },
		"changed host":     func(w *profileWindow) { w.browser.items[0].host = "private.invalid" },
		"other group":      func(w *profileWindow) { w.batch.roster.ids = []int64{8} },
		"missing evidence": func(w *profileWindow) { w.batch.roster.eligibility = nil },
		"ineligible":       func(w *profileWindow) { w.batch.roster.eligibility.eligible = false },
		"stale":            func(w *profileWindow) { w.list.generation++ },
		"import":           func(w *profileWindow) { w.importDone = make(chan importResult) },
		"choice":           func(w *profileWindow) { w.choiceDone = make(chan choiceResult) },
		"repair":           func(w *profileWindow) { w.repaired = make(chan repairResult) },
		"route":            func(w *profileWindow) { w.routeJob = &routeEdit{} },
		"protection":       func(w *profileWindow) { w.protectionPending = true },
		"pending settings": func(w *profileWindow) { w.preferences.written = make(chan settingsResult) },
		"pending theme":    func(w *profileWindow) { w.preferences.desired.Theme = "light" },
		"save failure":     func(w *profileWindow) { w.preferences.saveFailed = true },
		"untrusted theme": func(w *profileWindow) {
			w.preferences.current.Theme = "private-theme"
			w.preferences.desired = w.preferences.current
		},
		"pending updates":  func(w *profileWindow) { w.appUpdates.saved = make(chan updateView) },
		"stale choice":     func(w *profileWindow) { w.list.view.Selection.Effective = routing.AutoChoice() },
		"lost server":      func(w *profileWindow) { w.list.view.Selection.Lost = routing.LossServerGone },
		"unrelated server": func(w *profileWindow) { w.list.view.Servers.Subscriptions[0].Group++ },
		"unavailable":      func(w *profileWindow) { w.list.view.Servers.Subscriptions[0].Key = "" },
		"unknown route":    func(w *profileWindow) { w.list.view.State.Mode = "private-mode" },
		"invalid MTU":      func(w *profileWindow) { w.list.protection.MTU = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			w := snapshotOwner(t)
			change(w)
			got, ok := w.standSnapshot()
			if ok || !reflect.DeepEqual(got, telemetryclient.Settings{}) {
				t.Fatal("projection did not fail closed")
			}
		})
	}
}
