package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"testing"
	"time"

	"ThroneCore/crown/desktop/routing"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry/remote"
)

func TestStandSettingsStrict(t *testing.T) {
	// Recheck stored values even when the profile is unavailable, before
	// making any call to the peer or touching a private document.
	var a standApplier
	for _, text := range []string{"", "null", "{}", "[]", "{}{}", `{"mtu":1280,"mtu":1500}`, `{"mtu":1280,"m\u0074u":1290}`,
		`{"mtu":1.5e3}`, `{"mtu":9001}`, `{"mtu":1279}`, `{"mtu":null}`, `{"vpn_ipv6":1}`, `{"MTU":1280}`, `{"traffic_mode":"apps"}`,
		`{"split_tunnel":{"enabled":true}}`, `{"vpn_ipv6":true,"tun":true}`, `{"sub_auto_update":0}`, `{"mtu":1500,"direct_dns":"file:///test"}`} {
		if skipped, on, err := a.ApplySettings(t.Context(), json.RawMessage(text)); err == nil || on || len(skipped) != 0 {
			t.Fatal("invalid setting accepted")
		}
	}
}

func editStandInterval(t *testing.T, w *profileWindow, hours, provider int) {
	t.Helper()
	var raw []byte
	var state subscription.State
	if w.source.DB.QueryRow("SELECT records FROM crown_records").Scan(&raw) != nil || json.Unmarshal(raw, &state) != nil || len(state.Groups) != 1 {
		t.Fatal("missing record")
	}
	state.Groups[0].IntervalHours = hours
	state.Groups[0].Info.IntervalHours = provider
	data, err := json.Marshal(state)
	if err != nil || !changedOne(w.source.DB.Exec("UPDATE crown_records SET records=?", data)) {
		t.Fatal("fixture interval")
	}
	w.scheduleRefresh(t.Context())
}

func TestStandSettingsDelivery(t *testing.T) {
	for _, tc := range []struct {
		name, raw                 string
		auto, cut                 bool
		interval, provider, hours int
		advance                   int64
		mtu                       uint16
		ipv6                      bool
		skipped                   []string
	}{
		{name: "together", raw: `{"mtu":1410,"vpn_ipv6":true,"sub_auto_update":360}`, auto: true, interval: 2, hours: 6, advance: 2, mtu: 1410, ipv6: true, skipped: []string{"select_server:service_off"}},
		{name: "single_write", raw: `{"mtu":1280,"vpn_ipv6":true}`, advance: 1, mtu: 1280, ipv6: true},
		{name: "lost_step", raw: `{"mtu":9000,"vpn_ipv6":true,"sub_auto_update":60}`, cut: true, hours: 1, advance: 1, mtu: 9000, ipv6: true, skipped: []string{"mtu:unavailable", "sub_auto_update:unavailable", "vpn_ipv6:unavailable"}},
		{name: "no_op", raw: `{"mtu":1500,"vpn_ipv6":false}`, mtu: 1500},
		{name: "interval", raw: `{"sub_auto_update":720}`, mtu: 1500, hours: 12},
		{name: "interval_clears_group", raw: `{"sub_auto_update":1440}`, mtu: 1500, interval: 6, hours: 24, advance: 1},
		{name: "provider_interval", raw: `{"sub_auto_update":60}`, mtu: 1500, provider: 2, skipped: []string{"sub_auto_update:unavailable"}},
		{name: "negative", raw: `{"sub_auto_update":-120}`, mtu: 1500, skipped: []string{"sub_auto_update:unavailable"}},
		{name: "partial", raw: `{"traffic_mode":"smart","direct_dns":"local","remote_dns":"https://dns.example.test/dns-query","mtu":1430,"sub_auto_update":90}`, advance: 1, mtu: 1430, skipped: []string{"traffic_mode:unavailable", "remote_dns:unavailable", "direct_dns:unavailable", "sub_auto_update:unavailable"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := telemetryOwnerDir(t)
			w, p := enabledOwner(t, dir)
			defer func() { closeStandOwner(t, w, p) }()
			if tc.interval > 0 || tc.provider > 0 {
				editStandInterval(t, w, tc.interval, tc.provider)
			}
			before := w.list
			want := before.view.Selection.Stored
			var server *remote.Server
			if tc.auto {
				server = &remote.Server{Auto: true}
				want = routing.AutoChoice()
			}
			change, blob, signed := pendingSettings(t, tc.raw, server)
			files := store.Dir(telemetryOwnerDir(t))
			if files.Save(store.StateFile, blob) != nil {
				t.Fatal("fixture persistence")
			}
			d := changeDelivery{id: change.ID, signed: signed, settings: true, selection: tc.auto, interrupted: tc.cut, wantStatus: remote.StatusApplied, wantSkipped: tc.skipped}
			if len(tc.skipped) > 0 && !tc.auto {
				d.wantStatus = remote.StatusPartiallySkipped
			}
			for _, replay := range []bool{false, true} {
				if replay {
					closeStandOwner(t, w, p)
					w = clientFixture(t, dir)
					p = attachOwnerPeer(t, w)
					p.until(t, w, func(v telemetryclient.View) bool { return v.CanSend && p.parked != 0 })
				}
				deliverChange(t, w, p, files, d, replay)
				fresh, err := w.source.load(t.Context(), nil)
				if err != nil || fresh.generation != before.generation+tc.advance || fresh.settings != w.list.settings || fresh.view.Selection.Stored != want || fresh.protection != w.list.protection ||
					fresh.system != before.system || w.state.Phase != "ready" || w.cancel != nil || w.choiceDone != nil || p.uploads != 0 || len(p.scores) != 0 {
					t.Fatalf("revision %d want %d replay=%v load=%v", fresh.generation, before.generation+tc.advance, replay, err)
				}
				protection := before.protection.defaults()
				protection.MTU, protection.IPv6 = tc.mtu, tc.ipv6
				if fresh.protection.defaults() != protection || fresh.protection.Tun || fresh.protection.KillSwitch {
					t.Fatal("changed protection outside the grant")
				}
				prefs, err := readInterfaceSettings(t.Context(), w.source.DB)
				if err != nil || prefs != w.preferences.current || prefs.RefreshHours != tc.hours || w.refreshInterval() != time.Duration(tc.hours)*time.Hour {
					t.Fatal("wrong committed interval")
				}
				settings, ok := w.standSnapshot()
				if !ok || (tc.advance > 0 && tc.mtu != 1500 && (settings.Throne["vpn_mtu"] != int(tc.mtu) || settings.Throne["vpn_ipv6"] != tc.ipv6)) {
					t.Fatal("stale settings projection")
				}
				if tc.hours != 0 {
					if settings.Throne["sub_auto_update"] != tc.hours*60 || len(w.deadlines) != 1 {
						t.Fatal("no refresh deadline")
					}
					groups, ok := w.verifiedSubscriptionGroups(t.Context())
					if !ok || len(groups) != 1 || groups[0].IntervalHours != 0 || !w.deadlines[0].at.Equal(subscription.NextUpdate(groups[0], time.Duration(tc.hours)*time.Hour)) {
						t.Fatal("provider override not cleared")
					}
				}
			}
		})
	}
}

func TestStandSettingsRollback(t *testing.T) {
	for _, test := range []string{"stale_interface", "withdrawn", "disabled", "stale_records"} {
		t.Run(test, func(t *testing.T) {
			w, p := enabledOwner(t, telemetryOwnerDir(t))
			defer closeStandOwner(t, w, p)
			saved := w.list
			settings, ok := remote.DesktopSettings([]byte(`{"mtu":1360,"vpn_ipv6":true,"sub_auto_update":60}`))
			if !ok {
				t.Fatal("fixture")
			}
			a := w.bindStandApplier().(*standApplier)
			op, cancel := context.WithTimeout(a.consent, 4*time.Second)
			defer cancel()
			r := standRequest{binding: a, ctx: op, edit: &standSettings{values: settings}, done: make(chan bool, 1)}
			switch test {
			case "stale_interface":
				if !changedOne(w.source.DB.Exec("UPDATE crown_interface SET language='ru'")) {
					t.Fatal("fixture")
				}
			case "disabled":
				if !changedOne(w.source.DB.Exec("UPDATE groups SET archive=1 WHERE url<>''")) {
					t.Fatal("fixture")
				}
			case "stale_records":
				a.records[0] ^= 1
			case "withdrawn":
				tx, err := w.source.DB.Begin()
				if err != nil {
					t.Fatal(err)
				}
				w.beginStandRequest(t.Context(), r)
				w.telemetry.SubscriptionsChanged(nil)
				if tx.Rollback() != nil {
					t.Fatal("release fixture")
				}
			}
			if test != "withdrawn" {
				w.beginStandRequest(t.Context(), r)
			}
			if w.choiceDone != nil {
				select {
				case result := <-w.choiceDone:
					w.finishChoice(result)
				case <-time.After(5 * time.Second):
					t.Fatal("worker blocked")
				}
			}
			select {
			case saved := <-r.done:
				if saved {
					t.Fatal("invalid write accepted")
				}
			default:
				t.Fatal("missing decision")
			}
			var rev int64
			var raw []byte
			if w.source.DB.QueryRow(readLibrarySettings).Scan(&rev, &raw) != nil || rev != saved.generation || sha256.Sum256(raw) != saved.settings || w.list.settings != saved.settings || w.preferences.current.RefreshHours != 0 {
				t.Fatal("partial settings persisted")
			}
		})
	}
}

func TestStandSettingsLocalEdits(t *testing.T) {
	for _, tc := range []string{"commit", "cancel", "close", "unsupported"} {
		t.Run(tc, func(t *testing.T) {
			w, p := enabledOwner(t, telemetryOwnerDir(t))
			defer closeStandOwner(t, w, p)
			minutes := 360
			if tc == "unsupported" {
				minutes = 90
			}
			a := w.bindStandApplier().(*standApplier)
			op, cancel := context.WithCancel(a.consent)
			defer cancel()
			r := standRequest{binding: a, ctx: op, edit: &standSettings{values: remote.Settings{SubAutoUpdate: &minutes}}, done: make(chan bool, 1)}
			w.beginStandRequest(t.Context(), r)
			if w.choiceDone == nil {
				t.Fatal("no interval worker")
			}
			next := w.preferences.current
			next.Language = "ru"
			w.saveSettings(next)
			next.Theme = "dark"
			next.Onboarded = true
			w.saveSettings(next)
			if w.preferences.written != nil {
				t.Fatal("racing write to the same preferences row")
			}
			if tc == "close" || tc == "cancel" {
				if tc == "cancel" {
					cancel()
				}
				w.stopChoice()
				if <-r.done {
					next.RefreshHours = 6
				}
			} else {
				result := <-w.choiceDone
				if result.err != nil {
					t.Fatal(result.err)
				}
				w.finishChoice(result)
				if tc == "commit" {
					next.RefreshHours = 6
				}
			}
			w.flushSettings()
			stored, err := readInterfaceSettings(t.Context(), w.source.DB)
			if err != nil || w.preferences.saveFailed || w.preferences.intervalPending || stored != next || w.preferences.current != next || w.preferences.desired != next {
				t.Fatal("lost local edit", stored, next, err)
			}
		})
	}
}
