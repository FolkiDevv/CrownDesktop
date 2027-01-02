package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/desktop/storage"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry/remote"
)

// Qt RemoteChanges.cpp treats a disconnected reconnect as applied, with
// service_off in skipped. Never turn a replay into a connection request.
func TestStandReconnectDelivery(t *testing.T) {
	for _, tc := range []struct {
		name            string
		ack, cut, mixed bool
	}{
		{name: "acknowledged", ack: true},
		{name: "lost_answer"},
		{name: "lost_step", cut: true},
		{name: "settings", mixed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, cfg := selectionEndpoint(t)
			pair := selectionRegister(t, local)
			const actions = `[{"action":"reconnect"}]`
			parts := `,"actions":` + actions
			if tc.mixed {
				parts = `,"settings":{"mtu":1390,"sub_auto_update":360}` + parts
			}
			signed := signedEnvelope(t, 7, pair, parts)
			pending := selectionSync(t, local, cfg, signed, 0, "", "")
			if len(pending.Changes) != 1 || (!tc.mixed && string(pending.Changes[0].Settings) != "{}") || string(pending.Changes[0].Actions) != actions {
				t.Fatal("expected only the signed reconnect action")
			}
			files := store.Dir(telemetryOwnerDir(t))
			_, blob, err := local.ExportState(t.Context(), -1, 0)
			if err != nil || len(blob) == 0 || files.Save(store.StateFile, blob) != nil {
				t.Fatal("missing pending reconnect")
			}
			d := changeDelivery{
				id: pending.Changes[0].ID, signed: signed, reconnect: true, settings: tc.mixed, acknowledge: tc.ack, interrupted: tc.cut,
				wantStatus: remote.StatusApplied, wantSkipped: []string{"reconnect:service_off"},
			}
			if tc.cut {
				d.wantStatus = remote.StatusPartiallySkipped
				d.wantSkipped = []string{"reconnect:unavailable"}
			}
			dir := telemetryOwnerDir(t)
			w, p := enabledOwner(t, dir)
			defer func() { closeStandOwner(t, w, p) }()
			if tc.mixed {
				editStandInterval(t, w, 2, 0)
			}
			want, prefs, records := reconnectExpected(t, w, tc.mixed)
			for _, replay := range []bool{false, true} {
				if replay {
					if tc.ack {
						break
					}
					closeStandOwner(t, w, p)
					w = clientFixture(t, dir)
					p = attachOwnerPeer(t, w)
					p.until(t, w, func(v telemetryclient.View) bool { return v.CanSend && p.parked != 0 })
				}
				w.source.library.options.allowPlan = func(context.Context, []byte) bool {
					t.Error("disconnected reconnect attempted to start a connection")
					return false
				}
				// Count DML on the library's single SQLite connection. The service
				// state, reply cache and replay ledger live in a different directory.
				writes := reconnectWrites(t, w)
				var expected int64
				if tc.mixed && !replay {
					expected = 3
				} // protection, interface and group override
				deliverChange(t, w, p, files, d, replay)
				if n := reconnectWrites(t, w) - writes; n != expected {
					t.Fatalf("library rows changed=%d want %d replay=%v", n, expected, replay)
				}
				if w.cancel != nil || w.finished != nil || w.updates != nil || w.state.Phase != "ready" || w.state.Error != "" ||
					w.choiceDone != nil || w.cancelChoice != nil || p.uploads != 0 || len(p.scores) != 0 {
					t.Fatal("reconnect left the owner active or started unrelated work")
				}
				if w.batch.roster == nil || w.batch.roster.records != records || w.batch.roster.eligibility == nil || w.batch.roster.eligibility.revision != want.generation {
					t.Fatal("incorrect subscription roster after reconnect")
				}
				fresh, err := w.source.load(t.Context(), nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, state := range []profileList{w.list, fresh} {
					if state.generation != want.generation || state.settings != want.settings || state.view.Selection != want.view.Selection ||
						state.protection != want.protection || state.system != want.system || state.port != want.port {
						t.Fatal("unexpected selection or connection settings after reconnect")
					}
				}
				saved, err := readInterfaceSettings(t.Context(), w.source.DB)
				if err != nil || saved != prefs || w.preferences.current != prefs {
					t.Fatal("unexpected interface preferences")
				}
				if tc.cut && !replay {
					continue
				} // The interrupted ledger has no result yet.
				// The local alert is checked by deliverChange. Until the sender
				// receives the cached answer its history still shows a pending action.
				action := telemetryclient.Line{Key: remote.ActionReconnect}
				if tc.cut {
					action.Skipped = remote.ResultUnavailable
				} else if tc.ack || replay {
					action.Skipped = remote.ResultServiceOff
				}
				var lines []telemetryclient.Line
				if tc.mixed {
					if w.refreshInterval() != 6*time.Hour || len(w.deadlines) != 1 {
						t.Fatal("refresh was not rescheduled")
					}
					lines = []telemetryclient.Line{{Key: "mtu", After: "1390"}, {Key: "sub_auto_update", After: "360"}}
				}
				v := changeView(t, w, d.id)
				if v.Entry == nil || !slices.Equal(v.Entry.Lines, append(lines, action)) || v.Alert != nil {
					t.Fatal("incorrect reconnect history after opening the notification")
				}
			}
		})
	}
}

func reconnectWrites(t *testing.T, w *profileWindow) int64 {
	t.Helper()
	var n int64
	if err := w.source.DB.QueryRowContext(t.Context(), "SELECT total_changes()").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Derive exact stored digests before delivery, so an unrelated change which
// happens to keep the selection and displayed MTU is still detected.
func reconnectExpected(t *testing.T, w *profileWindow, mixed bool) (profileList, interfaceSettings, [sha256.Size]byte) {
	t.Helper()
	want, prefs := w.list, w.preferences.current
	if w.batch.roster == nil {
		t.Fatal("missing verified roster")
	}
	if !mixed {
		return want, prefs, w.batch.roster.records
	}
	var raw, settings []byte
	var state subscription.State
	if w.source.DB.QueryRow("SELECT records FROM crown_records").Scan(&raw) != nil ||
		w.source.DB.QueryRow("SELECT prefs FROM crown_library").Scan(&settings) != nil ||
		json.Unmarshal(raw, &state) != nil || len(state.Groups) != 1 || state.Groups[0].IntervalHours != 2 ||
		prefs.RefreshHours != 0 || want.protection.defaults().MTU != 1500 {
		t.Fatal("unexpected initial settings")
	}
	state.Groups[0].IntervalHours = 0
	updated, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	prefs.RefreshHours = 6
	want.protection = want.protection.defaults()
	want.protection.MTU = 1390
	delta, err := json.Marshal(map[string]any{"simple_protection": want.protection})
	if err != nil {
		t.Fatal(err)
	}
	merged, err := storage.MergeCrownJSON(settings, delta)
	if err != nil {
		t.Fatal(err)
	}
	want.settings = sha256.Sum256(merged)
	want.generation++
	return want, prefs, sha256.Sum256(updated)
}
