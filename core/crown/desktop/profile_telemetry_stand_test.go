package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/api"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/repair"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/repairrun"
	"ThroneCore/crown/telemetry/sender"
	"google.golang.org/protobuf/proto"
)

func TestProfileTelemetryGate(t *testing.T) {
	w := clientFixture(t, telemetryOwnerDir(t))
	if w.stand != nil || w.telemetry.RunScores() != nil || w.telemetry.View().CanSend {
		t.Fatal("default client activated")
	}
	called := false
	w.source.library.telemetryStand = func(context.Context) (*telemetryStandBinding, error) {
		called = true
		return &telemetryStandBinding{}, nil
	}
	w.openTelemetryStand(t.Context())
	cfg := telemetry.Std().Config()
	if !cfg.Configured() && called || syntheticBuild(cfg) && !called || w.stand != nil || w.telemetry.View().Runner {
		t.Fatal("unverified binding accepted or gate missed")
	}
	called = false
	w.source.library.options.allowPlan = nil
	w.openTelemetryStand(t.Context())
	if called {
		t.Fatal("ordinary library requested a peer")
	}
}

func TestProfileTelemetryUnsafeStore(t *testing.T) {
	w := clientFixture(t, telemetryOwnerDir(t))
	if err := os.MkdirAll(filepath.Join(w.source.systemDir, "telemetry-lab", store.StateFile), 0700); err != nil {
		t.Fatal(err)
	}
	p := telemetryEndpoints(t)
	w.attachTelemetryStand(p.telemetryPipe)
	if w.stand != nil || p.reaped.Load() != 1 {
		t.Fatal("non-regular state reached registration")
	}
}

func syntheticBuild(cfg telemetry.Config) bool {
	return cfg.URL == "https://127.0.0.1:4141" && slices.Equal(cfg.DomainHashes, []string{telemetry.DomainHash("127.0.0.1")}) && len(cfg.Keys) == 0
}

type standFrame struct {
	id uint32
	in proto.Message
}

type ownerPeer struct {
	allowCrashes  bool
	signed        bool // Set only before readFrames starts in the signed session fixture.
	declineRepair bool
	repairs       []peerRepairRecord
	declineUpdate bool
	updates       []*api.TelemetryRecordRequest
	*telemetryPair
	device                            *telemetry.Telemetry
	history                           func() []sender.HistoryEntry
	frames                            chan standFrame
	restored                          []telemetry.Identity
	registrations, farewells, uploads int
	scores                            []int32
	parked                            uint32
}

// Consume only net.Pipe frames. The test drives all replies and the real
// core switch synchronously, including the state long poll. No dispatcher,
// listener, host monitor, OS child, credentials or sender.
func attachOwnerPeer(t *testing.T, w *profileWindow) *ownerPeer {
	return attachStandPeer(t, w, nil)
}

func attachStandPeer(t *testing.T, w *profileWindow, q *standCrashFolder) *ownerPeer {
	t.Helper()
	cfg := telemetry.Std().Config()
	if !syntheticBuild(cfg) {
		t.Skip("requires synthetic loopback linker values")
	}
	p := &ownerPeer{
		allowCrashes: q != nil, telemetryPair: telemetryEndpoints(t), frames: make(chan standFrame),
		device: telemetry.NewAt(cfg, time.Now, func() int64 { return 123 }, func() telemetry.NetContext { return telemetry.NetContext{} }),
	}
	p.device.SetHooks(func(change telemetry.Transition) {
		if change == telemetry.TurnedOff {
			p.farewells++
		}
	}, nil)
	go p.readFrames()
	w.attachTelemetryStand(p.telemetryPipe)
	if q != nil {
		w.stand.crashes = q
	}
	w.scheduleRefresh(t.Context())
	t.Cleanup(w.closeClient)
	return p
}

func (p *ownerPeer) readFrames() {
	defer close(p.frames)
	for {
		var h [6]byte
		if _, err := io.ReadFull(p.peer, h[:]); err != nil {
			return
		}
		name := make([]byte, binary.LittleEndian.Uint16(h[4:]))
		if _, err := io.ReadFull(p.peer, name); err != nil {
			return
		}
		spec, ok := telemetryMethods[string(name)]
		if p.allowCrashes && string(name) == "CrownTelemetryReportCrash" {
			if ok {
				return
			}
			spec, ok = standCrashMethod(), true
		}
		if p.signed {
			if bounded, allowed := standRemoteMethod(string(name)); allowed {
				spec, ok = bounded, true
			}
		}
		// The production stand authorizes its own pipe and request.
		// Decode only that bounded method on this private test peer.
		if string(name) == "CrownRepairRecordRun" {
			if ok {
				return // It must never enter the ordinary method table.
			}
			spec, ok = telemetryRPC[*api.RepairRecordRunRequest, *api.RepairRecordRunResponse](2048, 16, 0, false), true
		}
		var size uint32
		if !ok || binary.Read(p.peer, binary.LittleEndian, &size) != nil || size > uint32(spec.request) {
			return
		}
		data := make([]byte, size)
		in := reflect.New(spec.in.Elem()).Interface().(proto.Message)
		if _, err := io.ReadFull(p.peer, data); err != nil || proto.Unmarshal(data, in) != nil {
			return
		}
		select {
		case p.frames <- standFrame{binary.LittleEndian.Uint32(h[:]), in}:
		case <-p.ctx.Done():
			return
		}
	}
}

func (p *ownerPeer) until(t *testing.T, w *profileWindow, ready func(telemetryclient.View) bool) {
	t.Helper()
	limit := time.After(3 * time.Second)
	for {
		v := w.telemetry.View()
		w.saveStandReceipt()
		if ready(v) {
			return
		}
		select {
		case <-limit:
			t.Fatalf("timed out in %s", v.Mode)
		case <-w.telemetry.Changed():
		case f, ok := <-p.frames:
			if !ok {
				t.Fatal("unexpected frame or closed stand")
			}
			p.respond(t, f)
		}
	}
}

func (p *ownerPeer) respond(t *testing.T, f standFrame) {
	t.Helper()
	var reply proto.Message
	switch r := f.in.(type) {
	case *api.TelemetryRestoreStateRequest:
		if p.registrations != 0 || p.device.RestoreState(r.State) != nil {
			t.Fatal("restore order or blob")
		}
		p.restored = p.device.Pairs()
		reply = &api.TelemetryRestoreStateResponse{}
	case *api.TelemetrySetDeviceRequest:
		if r.Model != "synthetic" || r.OsVersion != "lab" || r.AppVersion != "1.0.0-pre.3" {
			t.Fatal("device escaped fixture")
		}
		var subs []telemetry.Subscription
		for _, s := range r.Subscriptions {
			if s.Url != standSubscription || s.Hwid != "SYNTHETIC00001" {
				t.Fatal("unapproved subscription")
			}
			subs = append(subs, telemetry.Subscription{URL: s.Url, HWID: s.Hwid})
		}
		p.registrations++
		reply = &api.TelemetrySetDeviceResponse{Enabled: p.device.SetDevice(subs, telemetry.Device{AppVersion: r.AppVersion})}
		if p.parked != 0 {
			p.reply(t, p.parked, p.state(t))
			p.parked = 0
		}
	case *api.TelemetryExportStateRequest:
		snapshot := p.state(t)
		if r.KnownRevision == snapshot.Revision {
			p.parked = f.id
			return
		}
		reply = snapshot
	case *api.TelemetryStatusRequest:
		reply = &api.TelemetryStatus{Enabled: p.device.Enabled(), Farewell: !p.device.Enabled() && len(p.device.Pairs()) != 0}
	case *api.TelemetryRemoteHistoryRequest:
		out := &api.TelemetryRemoteHistory{}
		// Mirror the history RPC with this fixture's sender only. The process
		// singleton and the ordinary remote command transport remain untouched.
		if p.history != nil {
			for _, entry := range p.history() {
				out.Entries = append(out.Entries, &api.TelemetryRemoteHistoryEntry{
					ChangeId: entry.ChangeID, N: entry.N, ReceivedT: entry.ReceivedT, Status: entry.Status,
					SettingsJson: string(entry.Settings), ActionsJson: string(entry.Actions), Skipped: entry.Skipped,
					LogId: entry.LogID, Reasons: entry.Reasons,
				})
			}
		}
		reply = out
	case *api.RepairRecordRunRequest:
		reply = p.recordStandRepair(t, r)
	case *api.TelemetryRecordRequest:
		if !p.device.Enabled() || r.Type != "subscription_update" || !validStandUpdate(r.FieldsJson) {
			t.Fatal("unexpected subscription record")
		}
		if p.declineUpdate {
			p.updates = append(p.updates, r)
			reply = &api.TelemetryRecordResponse{}
			break
		}
		queued, err := p.device.Record(r.Type, []byte(r.FieldsJson))
		if err != nil || !queued {
			t.Fatal("subscription event was not queued")
		}
		p.updates = append(p.updates, r)
		reply = &api.TelemetryRecordResponse{Queued: queued}
	case *api.TelemetrySendLogRequest:
		if !p.device.Enabled() || r.Reason != "button" || !slices.Equal(r.Profiles, []string{`{"outbounds":[]}`}) || bytes.Contains(r.LogText, []byte("/sub")) || !bytes.Contains(r.LogText, []byte("<redacted>")) {
			t.Fatal("unredacted or unauthorized support log")
		}
		p.uploads++
		reply = &api.TelemetrySendLogResponse{Outcome: sender.LogSent, Number: "LAB1"}
	case *api.TelemetryRunnerRequest:
		if !p.device.Enabled() {
			t.Fatal("score while off")
		}
		p.scores = append(p.scores, r.Score)
		reply = &api.TelemetryRunnerBoard{Best: r.Score, Rank: 1, Nickname: "Test"}
	default:
		t.Fatalf("unexpected method %T", r)
	}
	p.reply(t, f.id, reply)
}

type peerRepairRecord struct {
	Type, FieldsJson string
}

// Mirror api.RepairRecordRun only for the synthetic, disconnected run.
// Check the complete protobuf independently of the sender's validator.
// No free text, unknown fields, server IDs or additional sources can pass.
func (p *ownerPeer) recordStandRepair(t *testing.T, r *api.RepairRecordRunRequest) *api.RepairRecordRunResponse {
	t.Helper()
	order := repair.Order()
	if !p.device.Enabled() || !validStandRepair(r) || len(order) != 13 || len(r.Results) != len(order) {
		t.Fatal("invalid stand repair request")
	}
	want := &api.RepairRecordRunRequest{Trigger: repairrun.TriggerRemote, Subscriptions: []string{standSubscription}}
	results := make(repair.Results, len(order))
	for i, step := range order {
		ms := r.Results[i].GetElapsedMs()
		if ms < 0 || ms > (2*timeout).Milliseconds() {
			t.Fatal("invalid step duration")
		}
		result := repair.StepResult{Status: repair.OK, ElapsedMs: ms}
		switch step {
		case repair.Service:
			result.Status, result.Skip = repair.Skipped, repair.SkipNotApplicable
		case repair.DNSVPN, repair.SitesVPN:
			result.Status, result.Skip = repair.Skipped, repair.SkipVPNOff
		}
		want.Results = append(want.Results, &api.RepairStepResult{Step: string(step), Status: string(result.Status), Skip: string(result.Skip), ElapsedMs: ms})
		results[step] = result
	}
	if !proto.Equal(want, r) || !slices.Equal(p.device.IsOwn(r.Subscriptions), []bool{true}) ||
		!slices.Equal(p.device.Pairs(), []telemetry.Identity{{Sub: telemetry.SubHash("sub"), HWID: "SYNTHETIC00001"}}) {
		t.Fatal("unexpected repair fields or subscription identity")
	}
	outcome := repair.Verdict(results)
	fields := repairrun.Fields(repairrun.Run{Trigger: r.Trigger, Results: results, Verdict: &outcome, SubscriptionsOwn: true})
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal("cannot encode repair event")
	}
	if p.declineRepair {
		p.repairs = append(p.repairs, peerRepairRecord{Type: repairrun.Type, FieldsJson: string(raw)})
		return &api.RepairRecordRunResponse{}
	}
	id := telemetry.NewID()
	queued, err := p.device.EmitRecorded(id, telemetry.ProcessUI, repairrun.Type, fields, time.Time{})
	if err != nil || !queued {
		t.Fatal("repair event was not queued")
	}
	// Capture the queued fields after removing only the event envelope.
	// Fail if the queue does not contain exactly the expected new event.
	events := p.device.Pending(64, 1<<20)
	index := slices.IndexFunc(events, func(e telemetry.QueuedEvent) bool { return e.ID == id })
	if index < 0 {
		t.Fatal("repair event is missing from the fixture queue")
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(events[index].Body, &body) != nil || string(body["process"]) != `"ui"` || string(body["type"]) != `"repair_run"` ||
		string(body["id"]) != `"`+id+`"` {
		t.Fatal("incorrect repair event envelope")
	}
	for _, key := range []string{"id", "seq", "type", "t", "mono", "boot", "process", "net"} {
		delete(body, key)
	}
	data, err := json.Marshal(body)
	if err != nil || !bytes.Equal(data, raw) {
		t.Fatal("repair event fields changed in the queue")
	}
	p.repairs = append(p.repairs, peerRepairRecord{Type: repairrun.Type, FieldsJson: string(data)})
	return &api.RepairRecordRunResponse{Queued: true}
}

func (p *ownerPeer) state(t *testing.T) *api.TelemetryState {
	rev, data, err := p.device.ExportState(t.Context(), -1, 0)
	if err != nil {
		t.Fatal(err)
	}
	return &api.TelemetryState{Revision: rev, State: data}
}

func toggleStandGroup(t *testing.T, w *profileWindow, disable bool) {
	t.Helper()
	commitStandToggle(t, w, disable)
	w.scheduleRefresh(t.Context())
}

func commitStandToggle(t *testing.T, w *profileWindow, disable bool) {
	t.Helper()
	w.browse(t.Context(), "sources", 0)
	v := w.sourceView()
	if v == nil || !w.canToggleSource(v.ID) {
		t.Fatal("no current group offer")
	}
	w.toggleSource(t.Context(), pageChange{sourceID: v.ID, disable: disable})
	if w.choiceDone == nil {
		t.Fatal("archive not scheduled")
	}
	r := <-w.choiceDone
	if r.err != nil || !r.sourcesChanged {
		t.Fatal("archive commit", r.err)
	}
	w.finishChoice(r)
}

func commitStandSource(t *testing.T, w *profileWindow) {
	t.Helper()
	localSubscriptionFixture(t, w) // exact host, but an unapproved query
	if w.stand.group != 0 || w.telemetry.RunScores() != nil {
		t.Fatal("opt-in via query")
	}
	writeStandSource(t, w)
	w.scheduleRefresh(t.Context())
}

func writeStandSource(t *testing.T, w *profileWindow) {
	t.Helper()
	var data []byte
	var s subscription.State
	if w.source.DB.QueryRow("SELECT records FROM crown_records").Scan(&data) != nil || json.Unmarshal(data, &s) != nil || len(s.Groups) != 1 {
		t.Fatal("fixture")
	}
	s.Groups[0].URL = standSubscription
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.source.DB.Exec("UPDATE crown_records SET records=?", data); err != nil {
		t.Fatal(err)
	}
	if _, err = w.source.DB.Exec("UPDATE groups SET url=? WHERE id=?", standSubscription, s.Groups[0].ID); err != nil {
		t.Fatal(err)
	}
}

func TestProfileTelemetryOwner(t *testing.T) {
	dir := telemetryOwnerDir(t)
	w := clientFixture(t, dir)
	p := attachOwnerPeer(t, w)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "off" && p.parked != 0 })
	commitStandSource(t, w)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Runner && v.CanSend && p.parked != 0 })
	pairs := p.device.Pairs()
	if len(pairs) != 1 || p.registrations != 2 {
		t.Fatal("expected one committed opt-in")
	}
	w.clientCommand(t.Context(), profileRequest{command: command{Action: "telemetrysend"}})
	p.until(t, w, func(v telemetryclient.View) bool { return v.Number == "LAB1" })
	if p.uploads != 1 || w.stand.saved.Log.Number != "LAB1" {
		t.Fatal("receipt missing")
	}
	if blob, err := w.stand.files.Load(store.StateFile); err != nil || !bytes.Equal(blob, p.state(t).State) {
		t.Fatal("uncommitted device state")
	}
	w.closeClient()
	if p.reaped.Load() != 1 {
		t.Fatal("orphaned peer")
	}
	w.source.DB.Close()

	w = clientFixture(t, dir)
	p = attachOwnerPeer(t, w)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Runner && p.parked != 0 })
	old := w.telemetry.RunScores()
	if old == nil || !slices.Equal(p.restored, pairs) || p.registrations != 1 || p.farewells != 0 || w.telemetry.View().Number != "LAB1" {
		t.Fatal("restart changed consent, identity or receipt")
	}
	w.scheduleRefresh(t.Context())
	if old != w.telemetry.RunScores() {
		t.Fatal("unchanged roster revoked run")
	}
	toggleStandGroup(t, w, true)
	if w.telemetry.RunScores() != nil || w.telemetry.View().Number != "" {
		t.Fatal("revocation was not synchronous")
	}
	w.finishedRun(old, 101)
	w.clientCommand(t.Context(), profileRequest{command: command{Action: "telemetrysend"}})
	w.scheduleRefresh(t.Context())
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" && p.parked != 0 })
	if w.telemetry.View().Number != "" || w.stand.saved.Log.Number != "" {
		t.Fatal("old receipt survived archive")
	}
	toggleStandGroup(t, w, false)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Runner && p.parked != 0 })
	fresh := w.telemetry.RunScores()
	if fresh == old || fresh == nil || w.telemetry.View().Number != "" {
		t.Fatal("rejoined old consent")
	}
	w.finishedRun(old, 102)
	w.finishedRun(fresh, 7)
	p.until(t, w, func(v telemetryclient.View) bool { return v.BoardState == "ready" })
	if !slices.Equal(p.scores, []int32{7}) || p.farewells != 1 || p.registrations != 3 || p.uploads != 0 {
		t.Fatal("stale work, duplicate registration or farewell")
	}
	if _, err := w.source.DB.Exec("UPDATE crown_records SET records='bad'"); err != nil {
		t.Fatal(err)
	}
	w.scheduleRefresh(t.Context())
	if w.stand != nil || w.telemetry.RunScores() != nil || p.reaped.Load() != 1 {
		t.Fatal("bad roster did not terminate standalone service")
	}
}

// Once a mutating frame is on the wire, cancellation must retire that
// peer. The next verified session reconciles the committed archive with
// the last saved identity before enabling any new work.
func TestProfileTelemetryInterruptedUpload(t *testing.T) {
	dir := telemetryOwnerDir(t)
	w := clientFixture(t, dir)
	p := attachOwnerPeer(t, w)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "off" && p.parked != 0 })
	commitStandSource(t, w)
	p.until(t, w, func(v telemetryclient.View) bool { return v.CanSend && p.parked != 0 })
	old := w.telemetry.RunScores()
	w.clientCommand(t.Context(), profileRequest{command: command{Action: "telemetrysend"}})
	// Answer the preflight but withhold the upload acknowledgement.
	for {
		select {
		case f, ok := <-p.frames:
			if !ok {
				t.Fatal("closed before upload")
			}
			if _, upload := f.in.(*api.TelemetrySendLogRequest); upload {
				goto pending
			}
			p.respond(t, f)
		case <-time.After(3 * time.Second):
			t.Fatal("no upload")
		}
	}
pending:
	toggleStandGroup(t, w, true)
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		t.Fatal("reused peer after cancelled mutation")
	}
	if w.telemetry.View().Number != "" || w.telemetry.RunScores() != nil {
		t.Fatal("stale upload or score")
	}
	w.closeClient()
	w.source.DB.Close()

	w = clientFixture(t, dir)
	p = attachOwnerPeer(t, w)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" && p.parked != 0 })
	if p.farewells != 1 || !p.device.ClearAfterFarewell() {
		t.Fatal("missing farewell")
	}
	p.reply(t, p.parked, p.state(t))
	p.parked = 0
	w.telemetry.Command("telemetryrefresh", nil)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "off" && p.parked != 0 })
	w.closeClient()
	w.source.DB.Close()

	w = clientFixture(t, dir)
	p = attachOwnerPeer(t, w)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "off" && p.parked != 0 })
	w.finishedRun(old, 77)
	if p.farewells != 0 || len(p.restored) != 0 || w.telemetry.View().Number != "" || w.telemetry.RunScores() != nil {
		t.Fatal("old state survived persisted farewell")
	}
}
