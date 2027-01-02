package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/routing"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
)

func TestStandSelectionClosed(t *testing.T) {
	w := clientFixture(t, telemetryOwnerDir(t))
	var o store.Options
	if w.bindStandChanges(&o) || o.Applier != nil || o.Notify != nil || w.standRequests() != nil || w.bindStandApplier() != nil || w.telemetry.RemoteConsent() != nil {
		t.Fatal("ordinary library admitted a remote action")
	}
	for _, name := range []string{"CrownTelemetryRemoteChanges", "CrownTelemetryRemoteChangeResult", "CrownTelemetryTrigger"} {
		if _, ok := telemetryMethods[name]; ok {
			t.Fatal("remote RPC opened")
		}
	}
}

func TestStandSelectionConsent(t *testing.T) {
	w, p := enabledOwner(t, telemetryOwnerDir(t))
	a := w.bindStandApplier()
	if a == nil {
		t.Fatalf("missing private selection in %q", w.state.Phase)
	}
	old := w.telemetry.RemoteConsent()
	if old == nil {
		t.Fatal("missing consent")
	}
	if _, _, err := a.ApplySettings(t.Context(), nil); err == nil {
		t.Fatal("settings accepted")
	}
	if _, _, err := a.SupportLog(t.Context()); err == nil {
		t.Fatal("support accepted")
	}
	for _, key := range []string{remote.ActionUpdateSubscription, remote.ActionRunRepair, remote.ActionSendLog} {
		if result, restarted, _ := a.Act(t.Context(), key, nil, false); result != remote.ResultUnavailable || restarted {
			t.Fatal("other action admitted")
		}
	}
	toggleStandGroup(t, w, true)
	if old.Err() == nil || w.bindStandApplier() != nil {
		t.Fatal("stale authorization")
	}
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
	toggleStandGroup(t, w, false)
	p.until(t, w, func(v telemetryclient.View) bool { return v.CanSend })
	if w.bindStandApplier() == nil || w.telemetry.RemoteConsent() == old {
		t.Fatal("missing fresh consent")
	}
	if result, on, _ := a.Act(t.Context(), remote.ActionSelectServer, &remote.Server{Auto: true}, false); result != remote.ResultUnavailable || on {
		t.Fatal("old change followed rejoin")
	}
}

func TestStandSelectionDisabledBetweenPolls(t *testing.T) {
	w, p := enabledOwner(t, telemetryOwnerDir(t))
	a := w.bindStandApplier()
	previous := w.list.generation
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	result := make(chan string, 1)
	go func() {
		status, _, _ := a.Act(ctx, remote.ActionSelectServer, &remote.Server{Auto: true}, false)
		result <- status
	}()
	for {
		select {
		case f, ok := <-p.frames:
			if !ok {
				t.Fatal("pipe retired")
			}
			if _, read := f.in.(*api.TelemetryStatusRequest); read {
				p.reply(t, f.id, &api.TelemetryStatus{Farewell: true})
			} else {
				p.respond(t, f)
			}
		case <-w.standRequests():
			t.Fatal("inactive peer admitted a selection")
		case status := <-result:
			if status != remote.ResultUnavailable || w.telemetry.RemoteConsent() != nil || w.list.generation != previous {
				t.Fatal("missed withdrawal")
			}
			return
		case <-ctx.Done():
			t.Fatal("no decision")
		}
	}
}

func TestStandSelectionStale(t *testing.T) {
	for _, test := range []string{"records", "settings", "revision", "archive", "connected", "busy", "revoked"} {
		t.Run(test, func(t *testing.T) {
			w, _ := enabledOwner(t, telemetryOwnerDir(t))
			a := w.bindStandApplier().(*standApplier)
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			r := standRequest{ctx: ctx, binding: a, server: remote.Server{Auto: true}, done: make(chan bool, 1)}
			before := w.list
			queries := map[string]string{
				"records":  "UPDATE crown_records SET records=CAST(records||' ' AS BLOB)",
				"settings": "UPDATE crown_library SET prefs=CAST(prefs||' ' AS BLOB)",
				"revision": "UPDATE crown_library SET revision=revision+1",
				"archive":  "UPDATE groups SET archive=1 WHERE url<>''",
			}
			if query := queries[test]; query != "" {
				if !changedOne(w.source.DB.Exec(query)) {
					t.Fatal("setup failed")
				}
			}
			switch test {
			case "connected":
				w.state.Phase = "connected"
			case "busy":
				w.protectionPending = true
			case "revoked":
				tx, err := w.source.DB.Begin()
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				r.ctx = a.consent
				w.beginStandRequest(ctx, r)
				if w.choiceDone == nil {
					t.Fatal("no pending operation")
				}
				w.telemetry.SubscriptionsChanged(nil)
				if a.consent.Err() == nil {
					t.Fatal("not revoked")
				}
			}
			if test != "revoked" {
				w.beginStandRequest(ctx, r)
			}
			if w.choiceDone != nil {
				select {
				case result := <-w.choiceDone:
					w.finishChoice(result)
					if result.err == nil {
						t.Fatal("accepted stale snapshot")
					}
				case <-ctx.Done():
					t.Fatal("worker blocked")
				}
			}
			select {
			case ok := <-r.done:
				if ok {
					t.Fatal("reported success")
				}
			default:
				t.Fatal("no reply")
			}
			if w.list.generation != before.generation || w.list.settings != before.settings || w.list.view.Selection != before.view.Selection || w.choiceDone != nil || w.state.Phase == "failed" {
				t.Fatal("stale request changed window")
			}
		})
	}
}

// Drop all three attempts to acknowledge the change. Restart with the same
// state and a fresh service, including a freshly loaded on-disk step ledger.
type selectionReceipt struct {
	store.Local
	drop    bool
	replies int
	answer  sender.RemoteResult
	stop    context.CancelFunc
}

func (c *selectionReceipt) RemoteChangeResult(r sender.RemoteResult) error {
	c.replies++
	c.answer = r
	if c.drop {
		if c.replies == 3 {
			c.stop()
		}
		return errors.New("synthetic dropped reply")
	}
	err := c.Local.RemoteChangeResult(r)
	if err == nil {
		c.stop()
	}
	return err
}

type countedSelection struct {
	store.Applier
	calls, settings int
	actions         []string
}

func (a *countedSelection) ApplySettings(ctx context.Context, data json.RawMessage) ([]string, bool, error) {
	a.settings++
	return a.Applier.ApplySettings(ctx, data)
}

func (a *countedSelection) Act(ctx context.Context, action string, target *remote.Server, loaded bool) (string, bool, error) {
	a.calls++
	a.actions = append(a.actions, action)
	return a.Applier.Act(ctx, action, target, loaded)
}

// Interrupt persistence after the action returned but before the ledger
// could replace "started". On restart an uncertain step cannot be repeated.
type selectionCut struct {
	store.Files
	stop              context.CancelFunc
	hit               bool
	settings          bool
	reconnect, update bool
}

func (f *selectionCut) Save(key string, data []byte) error {
	marker := []byte("\"select_server\":\"service_off\"")
	if f.settings {
		marker = []byte("\"settings\":\"done\"")
	} else if f.update {
		marker = []byte(`"update_subscription":"done"`)
	} else if f.reconnect {
		marker = []byte("\"reconnect\":\"service_off\"")
	}
	if key == store.LedgerFile && bytes.Contains(data, marker) {
		f.hit = true
		f.stop()
		return errors.New("synthetic write failure")
	}
	return f.Files.Save(key, data)
}

type changeDelivery struct {
	id                                                  string
	signed                                              remote.SignedChange
	wantStatus                                          string
	wantSkipped                                         []string
	settings, selection, reconnect, update, interrupted bool
	updateStatus                                        int
	acknowledge, silent                                 bool
}

func deliverChange(t *testing.T, w *profileWindow, p *ownerPeer, files store.Files, d changeDelivery, replay bool) {
	t.Helper()
	id, interrupted, wantStatus := d.id, d.interrupted, d.wantStatus
	runner, finish := context.WithTimeout(t.Context(), 6*time.Second)
	defer finish()
	ctx, stop := context.WithCancel(runner)
	defer stop()
	drop := !d.acknowledge && !replay && !interrupted
	cut := &selectionCut{Files: files, stop: stop, settings: d.settings, reconnect: d.reconnect, update: d.update}
	if interrupted && !replay {
		files = cut
	}
	local, cfg := selectionEndpoint(t)
	c := &selectionReceipt{Local: local, drop: drop, stop: stop}
	notices := 0
	options := store.Options{
		Files: files, Device: telemetry.Device{AppVersion: "1.0.0-pre.3", Model: "synthetic", OSVersion: "lab"},
		Subscriptions: func() []telemetry.Subscription {
			return []telemetry.Subscription{{URL: standSubscription, HWID: "SYNTHETIC00001"}}
		},
		Retry: time.Millisecond, PollWait: 50 * time.Millisecond,
	}
	if !w.bindStandChanges(&options) {
		t.Fatal("ineligible or unsettled owner")
	}
	p.history = local.S.RemoteHistory
	a := &countedSelection{Applier: options.Applier}
	options.Applier = a
	publish := options.Notify
	options.Notify = func(n store.Notice, notify bool) {
		if notify != d.silent && n.ChangeID == id && n.Status == wantStatus {
			notices++
		}
		publish(n, notify)
	}
	service, err := store.New(options)
	if err != nil {
		t.Fatal(err)
	}
	closed := make(chan bool, 1)
	go func() { closed <- w.serve(runner, nil, nil, nil, 3) }()
	run := make(chan error, 1)
	go func() { run <- service.Run(ctx, c) }()
	for {
		select {
		case f, ok := <-p.frames:
			if !ok {
				t.Fatal("lost synthetic peer")
			}
			p.respond(t, f)
		case err = <-run:
			finish()
			<-closed
			if !errors.Is(err, context.Canceled) {
				t.Fatal("unexpected service termination", err)
			}
			if d.update {
				checkStandUpdateRecord(t, p, d, replay, a.actions)
			} else if len(p.updates) != 0 {
				t.Fatal("unexpected subscription update")
			}
			if interrupted && !replay {
				if w.telemetry.View().Alert != nil || !cut.hit || c.replies != 0 || a.calls+a.settings != 1 || notices != 0 {
					t.Fatal("missing write boundary")
				}
				return
			}
			wantCalls := 1
			if replay {
				wantCalls = 0
			}
			wantNotices := wantCalls
			if interrupted {
				wantNotices = 1
			}
			wantReplies := 1
			if drop {
				wantReplies = 3
			}
			wantEdits, wantActions := 0, 0
			if d.settings {
				wantEdits = wantCalls
			}
			if d.update || d.silent {
				wantActions += wantCalls
			}
			if d.selection || d.reconnect {
				wantActions += wantCalls
			}
			if c.replies != wantReplies || a.calls != wantActions || a.settings != wantEdits || notices != wantNotices || c.answer.ChangeID != id ||
				c.answer.Status != wantStatus || !slices.Equal(c.answer.Skipped, d.wantSkipped) {
				t.Fatalf("replies=%d calls=%d edits=%d notices=%d status=%q skipped=%v", c.replies, a.calls, a.settings, notices, c.answer.Status, c.answer.Skipped)
			}
			checkChangePresentation(t, w, p, d, wantNotices != 0 && !d.silent, drop)
			pending, e := c.Local.RemoteChanges(t.Context(), 0, 0)
			if e != nil || len(pending.Changes) != 0 && !drop || drop && len(pending.Changes) != 1 {
				t.Fatal("wrong pending status")
			}
			if replay || d.acknowledge {
				selectionRegister(t, local)
				again := selectionSync(t, local, cfg, d.signed, 1, wantStatus, "")
				history := local.S.RemoteHistory()
				if len(again.Changes) != 0 || len(history) != 1 || history[0].ChangeID != id || history[0].Status != wantStatus {
					t.Fatal("duplicate delivery changed completed selection")
				}
			}
			if err = service.SaveNow(t.Context()); err == nil {
				t.Fatal("detached service could save")
			}
			return
		case <-runner.Done():
			stop()
			<-run
			<-closed
			t.Fatal("no selection receipt")
		}
	}
}

func TestStandSelectionDelivery(t *testing.T) {
	t.Run("lost_answer", func(t *testing.T) { exerciseSelection(t, false) })
	t.Run("lost_step", func(t *testing.T) { exerciseSelection(t, true) })
}
func exerciseSelection(t *testing.T, interrupted bool) {
	dir := telemetryOwnerDir(t)
	w, p := enabledOwner(t, dir)
	before := w.list
	var name string
	first := before.view.Selection.Stored
	if first.Kind != routing.ChoiceServer || w.source.DB.QueryRow("SELECT name FROM profiles WHERE gid=? AND id=?", w.stand.group, first.Server).Scan(&name) != nil || name == "" {
		t.Fatal("fixture name")
	}
	defer func() { closeStandOwner(t, w, p) }()
	for i, target := range []string{"", name} {
		want := routing.AutoChoice()
		if target != "" {
			want = first
		}
		change, blob, signed := pendingSettings(t, "", &remote.Server{Name: target, Auto: target == ""})
		d := changeDelivery{id: change.ID, signed: signed, selection: true, interrupted: interrupted, wantStatus: remote.StatusApplied, wantSkipped: []string{"select_server:service_off"}}
		if interrupted {
			d.wantStatus = remote.StatusPartiallySkipped
			d.wantSkipped = []string{"select_server:unavailable"}
		}
		files := store.Dir(telemetryOwnerDir(t))
		if files.Save(store.StateFile, blob) != nil {
			t.Fatal("seed")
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
			if err != nil || fresh.generation != before.generation+int64(i+1) || fresh.view.Selection.Stored != want || fresh.view.Selection != w.list.view.Selection || fresh.settings != w.list.settings || w.batch.roster.eligibility == nil || w.batch.roster.eligibility.revision != fresh.generation ||
				w.state.Phase != "ready" || w.cancel != nil || w.choiceDone != nil || p.uploads != 0 || len(p.scores) != 0 {
				t.Fatalf("selection %d replay=%v revision=%d want=%d err=%v", i, replay, fresh.generation, before.generation+int64(i+1), err)
			}
		}
	}
}
