package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"

	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry/remote"
)

// Like Qt, count an update that was launched even if the HTTP request
// failed. Only a separate, signed reconnect should produce a notification.
func TestStandUpdateDelivery(t *testing.T) {
	for _, tc := range []struct {
		name                                  string
		drop, cut, failed, reconnect, decline bool
	}{
		{name: "acknowledged"},
		{name: "lost_answer", drop: true},
		{name: "lost_step", cut: true},
		{name: "http_failure", failed: true},
		{name: "reconnect", reconnect: true},
		{name: "http_failure_reconnect", failed: true, reconnect: true},
		{name: "queue_declined", decline: true, drop: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := changeDelivery{
				update: true, silent: !tc.reconnect, reconnect: tc.reconnect,
				acknowledge: !tc.drop && !tc.cut, interrupted: tc.cut, wantStatus: remote.StatusApplied,
			}
			if tc.failed {
				d.updateStatus = http.StatusServiceUnavailable
			}
			actions := []remote.Action{{Action: remote.ActionUpdateSubscription}}
			if tc.reconnect {
				actions = append(actions, remote.Action{Action: remote.ActionReconnect})
				d.wantSkipped = []string{"reconnect:service_off"}
			}
			if tc.cut {
				d.wantStatus = remote.StatusPartiallySkipped
				d.wantSkipped = []string{"update_subscription:unavailable"}
			}
			local, cfg := selectionEndpoint(t)
			raw := string(remote.ActionsJSON(actions))
			d.signed = signedEnvelope(t, 8, selectionRegister(t, local), `,"actions":`+raw)
			pending := selectionSync(t, local, cfg, d.signed, 0, "", "")
			if len(pending.Changes) != 1 || string(pending.Changes[0].Actions) != raw || string(pending.Changes[0].Settings) != "{}" {
				t.Fatal("unexpected signed update claim")
			}
			d.id = pending.Changes[0].ID
			files := store.Dir(telemetryOwnerDir(t))
			_, blob, err := local.ExportState(t.Context(), -1, 0)
			if err != nil || len(blob) == 0 || files.Save(store.StateFile, blob) != nil {
				t.Fatal("missing pending update")
			}

			dir := telemetryOwnerDir(t)
			w, p := enabledOwner(t, dir)
			defer func() { closeStandOwner(t, w, p) }()
			before, prefs, group := w.list, w.preferences.current, w.stand.group
			if len(before.ids) != 1 || before.label != "DE" || before.view.Selection.Stored.Server <= 0 || w.stand.refreshDial != nil {
				t.Fatal("expected a single fixed choice without a remote dialer")
			}
			// batchStub uses net.Pipe only. Invert the provider order so selecting
			// the first available record on refresh would lose the fixed choice.
			var attempts atomic.Int32
			stub := &batchStub{reply: func(r *http.Request, n int) (int, string, string) {
				if n != 1 || r.Method != http.MethodGet || r.Host != "127.0.0.1:18080" || r.RequestURI != "/sub" || r.UserAgent() != subscription.DefaultUserAgent || r.ContentLength != 0 {
					t.Error("unexpected provider request")
					return 400, "", ""
				}
				for key := range r.Header {
					switch key {
					case "Accept", "Accept-Encoding", "User-Agent", "Connection":
					default:
						t.Error("unexpected identity or request header")
						return 400, "", ""
					}
				}
				if tc.failed {
					return 503, "", ""
				}
				return 200, libB + "\n" + libA, ""
			}}
			var committed [sha256.Size]byte
			for _, replay := range []bool{false, true} {
				if replay {
					if d.acknowledge {
						break
					}
					closeStandOwner(t, w, p)
					w = clientFixture(t, dir)
					p = attachOwnerPeer(t, w)
					p.until(t, w, func(v telemetryclient.View) bool { return v.CanSend && p.parked != 0 })
					if w.stand.refreshDial != nil {
						t.Fatal("reopen inherited a dial grant")
					}
				}
				w.stand.refreshDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
					if attempts.Add(1) != 1 || network != "tcp" || addr != "127.0.0.1:18080" {
						t.Error("duplicate or misdirected update")
						return nil, net.ErrClosed
					}
					return stub.dial(ctx, network, addr)
				}
				w.source.library.options.Fetcher.DialContext = func(context.Context, string, string) (net.Conn, error) {
					t.Error("update escaped the isolated stand dialer")
					return nil, net.ErrClosed
				}
				w.source.library.options.allowPlan = func(context.Context, []byte) bool {
					t.Error("update attempted to start a connection")
					return false
				}
				consent := w.telemetry.RemoteConsent()
				writes := reconnectWrites(t, w)
				p.declineUpdate = tc.decline
				deliverChange(t, w, p, files, d, replay)
				if attempts.Load() != 1 || stub.calls.Load() != 1 || consent == nil || w.telemetry.RemoteConsent() != consent || w.stand.group != group {
					t.Fatal("unexpected update count or change of consent")
				}
				if replay && reconnectWrites(t, w) != writes {
					t.Fatal("replay rewrote the library")
				}
				if w.importDone != nil || w.importCancel != nil || w.choiceDone != nil || w.cancel != nil || w.finished != nil || w.updates != nil ||
					w.state.Phase != "ready" || w.state.Error != "" || w.problem != nil || w.addition != nil || p.uploads != 0 || len(p.scores) != 0 {
					t.Fatal("unexpected visible failure, running job or unrelated operation")
				}
				if saved, err := readInterfaceSettings(t.Context(), w.source.DB); err != nil || saved != prefs || w.preferences.current != prefs {
					t.Fatal("update changed interface settings")
				}
				digest := checkStandUpdateCommit(t, w, before, group, tc.failed, replay)
				if replay && committed != digest {
					t.Fatal("replay changed subscription records")
				}
				committed = digest
				if tc.cut && !replay {
					continue
				}
				// deliverChange checks the masked alert (or its absence), pending
				// versus acknowledged status, and duplicate delivery after success.
				lines := []telemetryclient.Line{{Key: remote.ActionUpdateSubscription}}
				if tc.cut {
					lines[0].Skipped = remote.ResultUnavailable
				}
				if tc.reconnect {
					lines = append(lines, telemetryclient.Line{Key: remote.ActionReconnect, Skipped: remote.ResultServiceOff})
				}
				v := changeView(t, w, d.id)
				if v.Alert != nil || v.Entry == nil || !slices.Equal(v.Entry.Lines, lines) {
					t.Fatal("unexpected update history")
				}
			}
		})
	}
}

func checkStandUpdateCommit(t *testing.T, w *profileWindow, before profileList, group int64, failed, replay bool) [sha256.Size]byte {
	t.Helper()
	var raw []byte
	var s subscription.State
	if w.source.DB.QueryRow("SELECT records FROM crown_records").Scan(&raw) != nil || json.Unmarshal(raw, &s) != nil || len(s.Groups) != 1 {
		t.Fatal("invalid committed subscription")
	}
	g := s.Groups[0]
	digest := sha256.Sum256(raw)
	roster := w.batch.roster
	if g.ID != group || g.Own || g.URL != standSubscription || roster == nil || roster.records != digest || roster.eligibility == nil ||
		roster.eligibility.providers != 1 || roster.eligibility.revision != before.generation+1 {
		t.Fatal("update was not bound to the committed provider")
	}
	f := roster.eligibility.last
	if replay || failed {
		if f != nil || w.lastFetch != nil {
			t.Fatal("stale refresh evidence")
		}
	} else if f == nil || f != w.lastFetch || f.origin != remoteRefresh || f.revision != before.generation+1 || f.group != group || f.records != digest {
		t.Fatal("missing committed remote refresh origin")
	}
	count := 2
	if failed {
		count = 1
		if g.Failure != subscription.FailStatus || g.Notice != subscription.NoticeFetchFailed || g.TriedAt.IsZero() {
			t.Fatal("HTTP failure did not retain the retry state")
		}
	} else if g.Failure != "" || g.Notice != "" || !g.TriedAt.IsZero() || g.UpdatedAt.IsZero() || len(g.Records) != 2 || g.Records[0].Raw != libB {
		t.Fatal("refresh did not commit the reordered provider response")
	}
	if len(g.Records) != count || g.Records[count-1].ID != before.view.Selection.Stored.Server || g.Records[count-1].Raw != libA {
		t.Fatal("original fixed record was replaced")
	}
	fresh, err := w.source.load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []profileList{w.list, fresh} {
		if state.generation != before.generation+1 || state.settings != before.settings || state.view.Selection.Stored != before.view.Selection.Stored ||
			state.view.Selection.Effective != before.view.Selection.Effective || state.view.Selection.Lost != "" || state.protection != before.protection || state.system != before.system ||
			state.port != before.port || state.label != before.label || len(state.ids) != count || len(state.rows) < count {
			t.Fatal("refresh changed selection, settings or revision unexpectedly")
		}
		// Auto and country selectors precede the actual subscription rows.
		rows := state.rows[len(state.rows)-count:]
		for i, row := range rows {
			if state.ids[row.ID] != g.Records[i].ID || row.Name != g.Records[i].Name || row.Selected != (i == count-1) {
				t.Fatal("catalog order or selected row does not match the stored provider")
			}
		}
	}
	return digest
}

// Reopening the exact eligible library without the synthetic peer must
// never grant an ordinary owner access to a remote action.
func TestStandUpdateOrdinaryOwner(t *testing.T) {
	dir := telemetryOwnerDir(t)
	w, p := enabledOwner(t, dir)
	group := w.stand.group
	closeStandOwner(t, w, p)
	ordinary := clientFixture(t, dir)
	ordinary.source.library.options.allowPlan = nil
	var options store.Options
	if ordinary.stand != nil || ordinary.standRequests() != nil || ordinary.bindStandApplier() != nil || ordinary.bindStandChanges(&options) ||
		options.Applier != nil || options.Notify != nil || ordinary.telemetry.RemoteConsent() != nil {
		t.Fatal("ordinary owner acquired a remote grant")
	}
	if roster := ordinary.batch.roster; roster == nil || !slices.Contains(roster.ids, group) {
		t.Fatal("missing original provider")
	}
}
