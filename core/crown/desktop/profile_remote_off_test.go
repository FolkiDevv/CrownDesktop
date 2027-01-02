package desktop

import (
	"context"
	"testing"
	"time"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/telemetry/remote"
)

func TestStandReconnectOff(t *testing.T) {
	t.Run("fixed", func(t *testing.T) { exerciseDisconnectedOwner(t, false) })
	t.Run("auto", func(t *testing.T) { exerciseDisconnectedOwner(t, true) })
}

func exerciseDisconnectedOwner(t *testing.T, auto bool) {
	w, p := enabledOwner(t, telemetryOwnerDir(t))
	defer closeStandOwner(t, w, p)
	if auto {
		managedPick(t, w, "auto", "")
		w.reconcileEligibility(t.Context())
	}
	a := w.bindStandApplier()
	if a == nil {
		t.Fatal("no approved owner")
	}
	w.source.Probe = func(context.Context, connection.Listener) error {
		t.Error("disconnected action started a probe")
		return errTelemetryPipe
	}
	w.cards.removal.token = "undo"
	w.result.text = "synthetic repair"
	w.totals.downloaded = 321
	w.state.Rx = 123
	before, preferences := w.list, w.preferences.current
	changes := func() int64 {
		t.Helper()
		var count int64
		if err := w.source.DB.QueryRow("SELECT total_changes()").Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	count := changes()
	for _, loaded := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		type result struct {
			status    string
			restarted bool
			err       error
		}
		reply := make(chan result, 1)
		go func() {
			status, on, err := a.Act(ctx, remote.ActionReconnect, nil, loaded)
			reply <- result{status, on, err}
		}()
		admitted, finished := false, false
	wait:
		for {
			select {
			case f, ok := <-p.frames:
				if !ok {
					t.Fatal("missing peer")
				}
				p.respond(t, f)
			case r := <-w.standRequests():
				if admitted || !r.reconnect || r.edit != nil || r.server != (remote.Server{}) {
					t.Fatal("unexpected action")
				}
				admitted = true
				w.beginStandRequest(ctx, r)
			case read := <-w.choiceDone:
				if !w.finishStandReconnect(ctx, read) || finished || read.err != nil {
					t.Fatal("missing verified read", read.err)
				}
				finished = true
			case got := <-reply:
				want := remote.ResultServiceOff
				if loaded {
					want = remote.ResultDone
				}
				if !admitted || !finished || got.status != want || got.restarted != loaded || got.err != nil {
					t.Fatalf("reloaded=%v got %+v", loaded, got)
				}
				break wait
			case <-ctx.Done():
				t.Fatal("missing reconnect answer")
			}
		}
		if changes() != count || w.list.settings != before.settings || w.list.generation != before.generation ||
			w.list.view.Selection != before.view.Selection || w.preferences.current != preferences || w.preferences.written != nil ||
			w.state.Phase != "ready" || w.state.Rx != 123 || w.totals.downloaded != 321 || w.cards.removal.token != "undo" ||
			w.result.text != "synthetic repair" || w.cancel != nil || w.finished != nil || w.choiceDone != nil || w.cancelChoice != nil {
			t.Fatal("a read changed the owner or its database")
		}
	}
	for _, target := range []*remote.Server{{}, {Auto: true}, {Name: "synthetic"}} {
		if got, on, err := a.Act(t.Context(), remote.ActionReconnect, target, true); got != remote.ResultUnavailable || on || err != nil {
			t.Fatal("accepted a target")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, on, _ := a.Act(ctx, remote.ActionReconnect, nil, true); got != remote.ResultUnavailable || on {
		t.Fatal("cancelled action accepted")
	}
}

func TestStandReconnectRefusesChanges(t *testing.T) {
	for _, test := range []string{"connected", "busy", "pending", "unauthorized", "mixed", "revision", "settings", "records", "archived", "replaced", "projection", "schema", "late_busy", "revoked", "shutdown"} {
		t.Run(test, func(t *testing.T) {
			w, p := enabledOwner(t, telemetryOwnerDir(t))
			defer closeStandOwner(t, w, p)
			a := w.bindStandApplier().(*standApplier)
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			r := standRequest{ctx: a.consent, binding: a, reconnect: true, done: make(chan bool, 1)}
			queries := map[string]string{
				"revision":   "UPDATE crown_library SET revision=revision+1",
				"settings":   "UPDATE crown_library SET prefs=CAST(prefs||' ' AS BLOB)",
				"records":    "UPDATE crown_records SET records=CAST(records||' ' AS BLOB)",
				"archived":   "UPDATE groups SET archive=1 WHERE url<>''",
				"replaced":   "UPDATE groups SET url=url||'/changed' WHERE url<>''",
				"projection": "UPDATE profiles SET name='changed' WHERE id=(SELECT min(id) FROM profiles)",
				"schema":     "CREATE TABLE synthetic_extra (payload TEXT)",
			}
			if query := queries[test]; query != "" {
				if _, err := w.source.DB.Exec(query); err != nil {
					t.Fatal(err)
				}
			}
			switch test {
			case "connected":
				w.state.Phase = "connected"
			case "busy":
				w.protectionPending = true
			case "pending":
				w.finished = make(chan error)
			case "unauthorized":
				w.batch.roster.eligibility.eligible = false
			case "mixed":
				r.edit = &standSettings{}
			}
			w.beginStandRequest(ctx, r)
			if test == "shutdown" {
				if w.choiceDone == nil {
					t.Fatal("no worker")
				}
				w.stopChoice()
			} else if w.choiceDone != nil {
				select {
				case read := <-w.choiceDone:
					switch test {
					case "late_busy":
						w.state.Phase = "connecting"
					case "revoked":
						w.telemetry.SubscriptionsChanged(nil)
					}
					if !w.finishStandReconnect(ctx, read) {
						t.Fatal("wrong worker")
					}
				case <-ctx.Done():
					t.Fatal("read blocked")
				}
			}
			select {
			case ok := <-r.done:
				if ok {
					t.Fatal("accepted invalid request")
				}
			default:
				t.Fatal("missing reply")
			}
			if w.choiceDone != nil || w.cancelChoice != nil || w.cancel != nil || w.preferences.written != nil {
				t.Fatal("unexpected activity")
			}
		})
	}
}
