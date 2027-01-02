package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/desktop/connection"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/repair"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/repairrun"
)

// Keep the sender and the real service ledger in memory across owners.
// A failed write must leave the preceding complete ledger untouched.
type repairDeliveryFiles struct {
	mu   sync.Mutex
	data map[string][]byte
	cut  string
	stop context.CancelFunc
	hit  bool
}

func (f *repairDeliveryFiles) Load(key string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.data[key]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return bytes.Clone(b), nil
}
func (f *repairDeliveryFiles) Save(key string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if key == store.LedgerFile && f.cut != "" && bytes.Contains(data, []byte(f.cut)) {
		f.hit = true
		f.stop()
		return errors.New("interrupted repair ledger write")
	}
	f.data[key] = bytes.Clone(data)
	return nil
}

// An unknown outcome after "started" must never rerun the diagnostic.
// Once "done" was saved, losing the answer cannot change that outcome.
func TestStandRepairDelivery(t *testing.T) {
	for _, tc := range []struct {
		name, cut               string
		drop, disabled, decline bool
	}{
		{name: "acknowledged"},
		{name: "lost_answer", drop: true},
		{name: "lost_step", cut: `"run_repair":"done"`},
		{name: "lost_result", cut: `"answer":`},
		{name: "disabled", disabled: true},
		{name: "queue_declined", decline: true, drop: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, cfg := selectionEndpoint(t)
			pair := selectionRegister(t, local)
			const actions = `[{"action":"run_repair"}]`
			signed := signedEnvelope(t, 10, pair, `,"actions":`+actions)
			pending := selectionSync(t, local, cfg, signed, 0, "", "")
			if len(pending.Changes) != 1 || string(pending.Changes[0].Settings) != "{}" || string(pending.Changes[0].Actions) != actions {
				t.Fatal("wrong signed repair claim")
			}
			d := changeDelivery{id: pending.Changes[0].ID, signed: signed, wantStatus: remote.StatusApplied, acknowledge: !tc.drop && tc.cut == ""}
			if tc.disabled || tc.name == "lost_step" {
				d.wantStatus = remote.StatusPartiallySkipped
				d.wantSkipped = []string{"run_repair:unavailable"}
			}
			_, seed, err := local.ExportState(t.Context(), -1, 0)
			if err != nil || len(seed) == 0 {
				t.Fatal("missing repair claim")
			}
			files := &repairDeliveryFiles{data: map[string][]byte{store.StateFile: seed}, cut: tc.cut}
			dir := telemetryOwnerDir(t)
			w, p := enabledOwner(t, dir)
			defer func() { closeStandOwner(t, w, p) }()
			before, prefs, records := w.list, w.preferences.current, w.batch.roster.records
			for _, replay := range []bool{false, true} {
				if replay {
					if d.acknowledge {
						break
					}
					closeStandOwner(t, w, p)
					w = clientFixture(t, dir)
					p = attachOwnerPeer(t, w)
					p.until(t, w, func(v telemetryclient.View) bool { return v.CanSend && p.parked != 0 })
					files.cut = ""
				}
				if w.stand.remoteRepair || w.stand.remoteLog || w.stand.refreshDial != nil {
					t.Fatal("unexpected inherited grant")
				}
				w.stand.remoteRepair = !tc.disabled
				p.declineRepair = tc.decline
				w.source.Probe = func(context.Context, connection.Listener) error {
					t.Error("remote action invoked a live probe")
					return errTelemetryPipe
				}
				w.source.library.options.allowPlan = func(context.Context, []byte) bool { t.Error("remote action attempted to connect"); return false }
				w.source.library.options.Fetcher.DialContext = func(context.Context, string, string) (net.Conn, error) {
					t.Error("remote action attempted a fetch")
					return nil, net.ErrClosed
				}
				consent := w.telemetry.RemoteConsent()
				writes, runID := reconnectWrites(t, w), w.repairID
				deliverStandRepair(t, w, p, files, d, replay)
				if consent == nil || w.telemetry.RemoteConsent() != consent || w.repairID != runID || w.repaired != nil || w.cancelRepair != nil || w.repairProgress != nil ||
					w.cancel != nil || w.finished != nil || w.updates != nil || w.choiceDone != nil || w.importDone != nil || w.state.Phase != "ready" ||
					w.state.Error != "" || p.uploads != 0 || len(p.scores) != 0 || len(p.updates) != 0 || w.stand.remoteLog || w.stand.refreshDial != nil {
					t.Fatal("unexpected user repair, connection or unrelated operation")
				}
				if reconnectWrites(t, w) != writes || w.list.generation != before.generation || w.list.settings != before.settings ||
					w.list.view.Selection != before.view.Selection || w.list.port != before.port || w.list.protection != before.protection ||
					w.preferences.current != prefs || w.batch.roster == nil || w.batch.roster.records != records {
					t.Fatal("remote repair changed the library")
				}
			}
		})
	}
}

func deliverStandRepair(t *testing.T, w *profileWindow, p *ownerPeer, files *repairDeliveryFiles, d changeDelivery, replay bool) {
	t.Helper()
	runner, finish := context.WithTimeout(t.Context(), 6*time.Second)
	ctx, stop := context.WithCancel(runner)
	var workers sync.WaitGroup
	defer func() { stop(); finish(); workers.Wait() }()
	files.stop = stop
	local, cfg := selectionEndpoint(t)
	cut := files.cut != ""
	drop := !d.acknowledge && !cut && !replay
	c := &selectionReceipt{Local: local, drop: drop, stop: stop}
	options := store.Options{
		Files: files, Device: telemetry.Device{AppVersion: "1.0.0-pre.3", Model: "synthetic", OSVersion: "lab"},
		Subscriptions: func() []telemetry.Subscription {
			return []telemetry.Subscription{{URL: standSubscription, HWID: "SYNTHETIC00001"}}
		},
		Retry: time.Millisecond, PollWait: 50 * time.Millisecond,
	}
	if !w.bindStandChanges(&options) {
		t.Fatal("missing test owner")
	}
	p.history = local.S.RemoteHistory
	a := &countedSelection{Applier: options.Applier}
	options.Applier = a
	publish := options.Notify
	notices := 0
	options.Notify = func(n store.Notice, notify bool) {
		notices++
		if !notify || c.replies == 0 || n.ChangeID != d.id || n.Status != d.wantStatus || !slices.Equal(n.Skipped, d.wantSkipped) {
			t.Error("unexpected or premature repair notice")
		}
		publish(n, notify)
	}
	service, err := store.New(options)
	if err != nil {
		t.Fatal(err)
	}
	queued := p.device.Status().PendingEvents
	result := make(chan error, 1)
	workers.Go(func() { w.serve(runner, nil, nil, nil, 3) })
	workers.Go(func() { result <- service.Run(ctx, c) })
	for {
		select {
		case frame, ok := <-p.frames:
			if !ok {
				t.Fatal("lost synthetic peer")
			}
			p.respond(t, frame)
		case err = <-result:
			finish()
			workers.Wait()
			if !errors.Is(err, context.Canceled) {
				t.Fatal("unexpected repair service termination")
			}
			var wantActions []string
			if !replay {
				wantActions = []string{remote.ActionRunRepair}
			}
			if !slices.Equal(a.actions, wantActions) || a.settings != 0 {
				t.Fatal("wrong action count or order")
			}
			wantRecords := 0
			if !replay && w.stand.remoteRepair {
				wantRecords = 1
			}
			if len(p.repairs) != wantRecords {
				t.Fatal("unexpected number of remote repair events")
			}
			if wantRecords == 1 {
				checkRemoteRepairEvent(t, p)
				if !p.declineRepair {
					queued++
				}
			}
			if p.device.Status().PendingEvents != queued {
				t.Fatal("wrong queue outcome")
			}
			pending, e := local.RemoteChanges(t.Context(), 0, 0)
			if e != nil || pending.LogRequest != "" || (cut || drop) && len(pending.Changes) != 1 || !cut && !drop && len(pending.Changes) != 0 {
				t.Fatal("wrong pending status")
			}
			if cut {
				step := `"run_repair":"started"`
				if files.cut == `"answer":` {
					step = `"run_repair":"done"`
				}
				raw, e := files.Load(store.LedgerFile)
				if e != nil || !files.hit || !bytes.Contains(raw, []byte(step)) || bytes.Contains(raw, []byte(`"answer":`)) ||
					notices != 0 || c.replies != 0 || w.telemetry.View().Alert != nil {
					t.Fatal("incorrect interruption boundary")
				}
				return
			}
			wantReplies, wantNotices := 1, 1
			if drop {
				wantReplies = 3
			}
			if replay && !files.hit {
				wantNotices = 0
			}
			if c.replies != wantReplies || notices != wantNotices || c.answer.ChangeID != d.id || c.answer.Status != d.wantStatus ||
				!slices.Equal(c.answer.Skipped, d.wantSkipped) || c.answer.LogID != "" {
				t.Fatal("wrong repair outcome or replay")
			}
			checkChangePresentation(t, w, p, d, wantNotices != 0, drop)
			line := telemetryclient.Line{Key: remote.ActionRunRepair}
			if len(d.wantSkipped) != 0 {
				line.Skipped = remote.ResultUnavailable
			}
			v := changeView(t, w, d.id)
			if v.Entry == nil || !slices.Equal(v.Entry.Lines, []telemetryclient.Line{line}) || v.Alert != nil {
				t.Fatal("incorrect repair history")
			}
			if !drop {
				// Re-present the same signature and verify the single result event
				// through the existing TLS pipe. No bundle or new request is allowed.
				standLogExchange(t, local, cfg, d, "", false)
				if again := selectionSync(t, local, cfg, d.signed, 1, "", ""); len(again.Changes) != 0 || len(local.S.RemoteHistory()) != 1 {
					t.Fatal("completed repair was claimed again")
				}
			}
			return
		case <-runner.Done():
			t.Fatal("no remote repair result")
		}
	}
}

// The stand supplies only deterministic enums and optional elapsed times.
// Refuse any additional field, including free text, identities or servers.
func checkRemoteRepairEvent(t *testing.T, p *ownerPeer) {
	t.Helper()
	r := p.repairs[0]
	var fields struct {
		Trigger, Verdict string
		Steps            []struct {
			Step, Status, Subscription string
			Skip                       string `json:"skip_reason"`
			Elapsed                    *int64 `json:"elapsed_ms"`
		}
	}
	order := repair.Order()
	decoder := json.NewDecoder(strings.NewReader(r.FieldsJson))
	decoder.DisallowUnknownFields()
	if r.Type != repairrun.Type || !json.Valid([]byte(r.FieldsJson)) || decoder.Decode(&fields) != nil ||
		fields.Trigger != repairrun.TriggerRemote || fields.Verdict != "not_checked" || len(order) != 13 || len(fields.Steps) != len(order) {
		t.Fatal("unexpected remote repair event")
	}
	for i, key := range order {
		step := fields.Steps[i]
		status, skip, sub := string(repair.OK), "", ""
		switch key {
		case repair.Service:
			status, skip = string(repair.Skipped), string(repair.SkipNotApplicable)
		case repair.DNSVPN, repair.SitesVPN:
			status, skip = string(repair.Skipped), string(repair.SkipVPNOff)
		case repair.Subscription:
			sub = "own"
		}
		if step.Step != strings.ToUpper(string(key)) || step.Status != status || step.Skip != skip || step.Subscription != sub || step.Elapsed != nil && *step.Elapsed <= 0 {
			t.Fatal("unexpected remote repair step", i)
		}
	}
}
