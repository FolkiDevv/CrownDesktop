package desktop

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/repair"
	"ThroneCore/gen"
	"google.golang.org/protobuf/proto"
)

func TestRepairSavedSubscriptions(t *testing.T) {
	now := time.Unix(1_810_000_000, 0)
	b := sourceBrowser{items: []sourceSummary{
		{group: 1, expiry: now.Unix(), host: repairSecret},
		{group: 2, expiry: now.Add(72 * time.Hour).Unix(), records: 1, hasQuota: true, used: 9 << 30, total: 10 << 30},
	}, disabled: map[int64]bool{1: true}}
	got := b.subscriptionCheck(now)
	if got.Status != repair.Warn || !got.Has(repair.FindingSubscriptionEndsSoon) || len(got.Findings) != 1 {
		t.Fatal(got)
	}
	b.items[1].expiry++
	if b.subscriptionCheck(now).Status != repair.OK {
		t.Fatal("threshold inclusive")
	}
	b.items[1].total++
	b.items[1].used++
	if !b.subscriptionCheck(now).Has(repair.FindingTrafficLow) {
		t.Fatal("strict 10%")
	}
	b.items[1].total = 1 << 62
	b.items[1].used = 0
	if b.subscriptionCheck(now).Status != repair.OK {
		t.Fatal("overflow")
	}
	b.items[1].used = ^uint64(0)
	b.disabled[1] = false
	got = b.subscriptionCheck(now)
	if got.Status != repair.Fail || !got.Has(repair.FindingSubscriptionExpired) || !got.Has(repair.FindingTrafficExhausted) || !got.Has(repair.FindingSubscriptionEmpty) {
		t.Fatal(got)
	}
	b.items = nil
	if b.subscriptionCheck(now).Skip != repair.SkipNoSubscription {
		t.Fatal("empty")
	}
	b.unavailable = true
	if b.subscriptionCheck(now).Skip != repair.SkipError {
		t.Fatal("unreadable")
	}
}

func syntheticRepair(t *testing.T) (*profileWindow, context.Context) {
	t.Helper()
	w := &profileWindow{source: ProfileSource{systemDir: "private", library: &profileLibrary{options: freshOptions(true)}}}
	w.state.Visible = true
	w.list.port = 2080
	w.list.rows = []serverView{{Name: "Synthetic"}}
	w.list.view.Selection.Effective = routing.ServerChoice(1)
	w.idle()
	w.state.Phase = "connected"
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	w.cancel = cancel
	return w, w.repairSession(w.cardSession(ctx))
}

func repairReply(ms int32) *gen.TestResp {
	return &gen.TestResp{Results: []*gen.URLTestResp{{OutboundTag: proto.String("proxy"), LatencyMs: proto.Int32(ms)}}}
}

func TestRepairProbePolicy(t *testing.T) {
	w, ctx := syntheticRepair(t)
	if !w.canRepair() || w.probes == nil {
		t.Fatal("missing authorized probe")
	}
	for _, url := range []string{"", profileCheckURL, "http://127.0.0.1:18080/other", repairSecret} {
		w.source.library.options.check.url = url
		w.repairSession(ctx)
		if w.probes != nil {
			t.Fatal("vm endpoint not pinned")
		}
	}
	w.source.library.options.allowPlan = nil
	for _, url := range []string{"", relayHealthURL, profileCheckURL} {
		w.source.library.options.check.url = url
		w.repairSession(t.Context())
		if (w.probes != nil) != (url == profileCheckURL) {
			t.Fatal("unexpected public probe")
		}
	}
	w.result.view = repairView{ID: 1, Status: "busy", Next: 2081}
	w.repairAction(ctx, "fixport", 1)
	if w.repaired != nil {
		t.Fatal("live edit")
	}
	w.state.Phase = "connecting"
	if w.canRepair() {
		t.Fatal("connecting")
	}
	w.state.Phase = "connected"
	w.protectionIssue = "guard_lost"
	if w.canRepair() {
		t.Fatal("guard loss")
	}
	w.protectionIssue = ""
	w.state.Visible = false
	if w.canRepair() {
		t.Fatal("hidden")
	}
}

func TestRepairHealthEvidence(t *testing.T) {
	good := repairReply(0)
	bad := repairReply(1)
	bad.Results[0].Error = proto.String(repairSecret)
	for _, tc := range []struct {
		reply *gen.TestResp
		err   error
		want  repair.Status
	}{
		{good, nil, repair.OK},
		{good, errors.New(repairSecret), repair.Skipped},
		{nil, nil, repair.Skipped},
		{bad, nil, repair.Fail},
		{repairReply(-1), nil, repair.Fail},
		{&gen.TestResp{Results: []*gen.URLTestResp{nil}}, nil, repair.Skipped},
		{&gen.TestResp{Results: []*gen.URLTestResp{good.Results[0], good.Results[0]}}, nil, repair.Skipped},
		{&gen.TestResp{Results: []*gen.URLTestResp{{OutboundTag: proto.String("direct"), LatencyMs: proto.Int32(1)}}}, nil, repair.Skipped},
		{&gen.TestResp{Results: []*gen.URLTestResp{{OutboundTag: proto.String("proxy")}}}, nil, repair.Skipped},
		{&gen.TestResp{Results: []*gen.URLTestResp{{OutboundTag: proto.String("proxy"), Inconclusive: proto.Bool(true), LatencyMs: proto.Int32(1)}}}, nil, repair.Skipped},
	} {
		p := repairProbe{ctx: t.Context(), result: make(chan repair.StepResult, 1)}
		p.complete(tc.reply, tc.err)
		if got := <-p.result; got.Status != tc.want || got.Note != "" {
			t.Fatal("wrong evidence", got)
		}
	}
}

func TestRepairLiveProgressAndReport(t *testing.T) {
	w, ctx := syntheticRepair(t)
	results := make(chan repairResult, 1)
	var progress []repairProgress
	go func() {
		run := repairRun{live: true, probes: w.probes, subscription: repair.Warning(repair.FindingTrafficLow)}
		results <- w.source.runChecks(ctx, w.list, repairResult{}, repairProbes{}, run, func(p repairProgress) { progress = append(progress, p) })
	}()
	req := <-w.probes.requests
	req.complete(repairReply(73), nil)
	r := <-results
	if len(r.checks) != len(repair.Order()) || r.checks[repair.ProxyPort].Status != repair.Skipped || r.view.Next != 0 || r.checks[repair.SitesVPN].Status != repair.OK || r.checks[repair.Servers].Status != repair.Skipped || !strings.Contains(r.text, "delay 73 ms") || len(r.text) > 8192 {
		t.Fatal("scope or report", r.view)
	}
	for _, p := range progress {
		w.applyRepairProgress(p)
		if p.current == repair.ProxyPort || p.checks[p.current].Status != "" {
			t.Fatal("mutated progress")
		}
	}
	if w.result.current != repair.SitesVPN || w.result.checks[repair.Subscription].Status != repair.Warn {
		t.Fatal("missing progress")
	}
	r.view.ID = 4
	w.result = r
	w.repairAction(ctx, "report", 3)
	if w.result.view.Report != "" {
		t.Fatal("stale report")
	}
	w.repairAction(ctx, "report", 4)
	frame, _ := json.Marshal(w.repairDetails())
	if w.result.view.Report == "" || !strings.Contains(string(frame), `"latency":73`) {
		t.Fatal("missing report or timing")
	}
	for _, s := range strings.Fields(repairSecret + " " + relayHealthURL) {
		if strings.Contains(w.result.view.Report, s) || strings.Contains(string(frame), s) {
			t.Fatal("unsafe diagnostic output")
		}
	}
}

func TestRepairCancellationAndDisconnect(t *testing.T) {
	w, ctx := syntheticRepair(t)
	start := func(id int64) *repairProbe {
		t.Helper()
		op, cancel := context.WithCancel(ctx)
		done := make(chan repairResult, 1)
		w.repairID, w.cancelRepair, w.repaired = id, cancel, done
		w.result = repairResult{view: repairView{ID: id, Status: "checking"}}
		go func() {
			r := w.probes.check(op)
			done <- repairResult{view: repairView{ID: id, Status: "clear"}, checks: repair.Results{repair.SitesVPN: r}}
		}()
		return <-w.probes.requests
	}
	old := start(1)
	w.repairAction(ctx, "stoprepair", 2)
	if old.ctx.Err() != nil {
		t.Fatal("stale Stop")
	}
	w.repairAction(ctx, "stoprepair", 1)
	w.finishRepair(<-w.repaired)
	if ctx.Err() != nil || w.result.view.Status != "stopped" || w.result.checks[repair.SitesVPN].Skip != repair.SkipStopped {
		t.Fatal("Stop lost connection")
	}
	w.repairAction(ctx, "report", 1)
	if !strings.Contains(w.result.view.Report, "run was stopped") || w.result.view.Next != 0 {
		t.Fatal("stopped run needs a report without a verdict or offer")
	}
	retry := start(2)
	old.complete(repairReply(8), nil)
	retry.complete(repairReply(17), nil)
	w.finishRepair(<-w.repaired)
	if w.result.checks[repair.SitesVPN].Values[repair.ValueLatencyMs] != 17 {
		t.Fatal("stale measurement")
	}
	inflight := start(3)
	w.handle(ctx, command{Action: "disconnect"})
	inflight.complete(repairReply(34), nil)
	if ctx.Err() == nil || w.repaired != nil || w.repairView() != nil || w.state.Phase != "stopping" {
		t.Fatal("disconnect blocked")
	}
	w.finish(context.Canceled)
	if w.state.Phase != "ready" || w.repairDetails().Probe {
		t.Fatal("stale connection")
	}
}

// The real session worker, an in-memory pipe and a synthetic core. Card,
// scheduled health and Repair requests must share one TestCurrent call.
func TestRepairCoalescedProbe(t *testing.T) {
	w, ctx := syntheticRepair(t)
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	session := proxySession{control: &control{conn: conn}, done: make(chan error)}
	updates := make(chan profileSample, 2)
	done := make(chan error, 1)
	check := w.source.library.options.check
	check.idle = time.Millisecond
	w.cards.ping <- 9
	answer := make(chan repair.StepResult, 1)
	go func() { answer <- w.probes.check(ctx) }()
	go func() { done <- session.streamProfile(ctx, check, updates) }()
	<-updates
	for _, method := range []string{"QueryStats", "Test"} {
		var buf [4096]byte
		n, err := peer.Read(buf[:])
		if err != nil || n < 10+len(method) || string(buf[6:6+len(method)]) != method {
			t.Fatalf("expected %s: %v", method, err)
		}
		var body []byte
		if method == "Test" {
			var req gen.TestReq
			expected := profileHealth{profileCheck: check}
			if proto.Unmarshal(buf[10+len(method):n], &req) != nil || !proto.Equal(expected.request(), &req) {
				t.Fatal("unexpected RPC input")
			}
			body, err = proto.Marshal(repairReply(42))
			if err != nil {
				t.Fatal(err)
			}
		}
		frame := append([]byte(nil), buf[:4]...)
		frame = binary.LittleEndian.AppendUint32(append(frame, 0), uint32(len(body)))
		if _, err := peer.Write(append(frame, body...)); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case sample := <-updates:
		if sample.cardPing != 9 || !sample.cardMeasured || sample.cardMillis != 42 || sample.latency != 42 {
			t.Fatal("card or scheduled probe lost")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("duplicate RPC")
	}
	if r := <-answer; r.Status != repair.OK || r.Values[repair.ValueLatencyMs] != 42 {
		t.Fatal("repair missed shared result")
	}
	w.cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
