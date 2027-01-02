package desktop

import (
	"context"
	"testing"
	"time"

	"ThroneCore/crown/api"
	store "ThroneCore/crown/desktop/telemetry"
)

func TestStandClientGates(t *testing.T) {
	w, p, q := watchSessionFixture(t)
	ctx := t.Context()
	start := time.Now()
	u := &ui{child: &child{done: make(chan struct{}), exitCode: 86}, closed: make(chan struct{}), exitReport: true}
	close(u.done)
	close(u.closed)
	w.finishRenderer(ctx, u, start, true, true)
	if q.clientDone != nil {
		t.Fatal("unpinned consent")
	}
	w.offerStandCrashes()
	<-q.done
	w.finishRenderer(ctx, u, start, false, true)
	w.finishRenderer(ctx, u, start, true, false)
	w.finishRenderer(ctx, u, time.Time{}, true, true)
	w.finishRenderer(ctx, u, start.Add(time.Hour), true, true)
	u.exitCode = 101
	w.finishRenderer(ctx, u, start, true, true)
	u.exitCode = 86
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	w.finishRenderer(cancelled, u, start, true, true)
	w.list.generation++
	w.finishRenderer(ctx, u, start, true, true)
	w.list.generation--
	w.telemetry.SubscriptionsChanged(nil)
	if q.consent.Err() == nil {
		t.Fatal("consent survived withdrawal")
	}
	w.finishRenderer(ctx, u, start, true, true)
	func() {
		defer func() {
			if recover() != 42 {
				t.Fatal("panic changed")
			}
		}()
		defer w.coordinatorExit(ctx, start)
		panic(42)
	}()
	if rows, ok := q.read(time.Now()); !ok || len(rows) != 0 || q.clientDone != nil {
		t.Fatal("unwarranted report")
	}
	closeStandOwner(t, w, p)
}

func TestStandClientDuringDelivery(t *testing.T) {
	q := &standCrashFolder{files: store.Dir(telemetryOwnerDir(t)), epoch: 42, group: 1, revision: 1}
	req := &api.TelemetryReportCrashRequest{Source: "core_stderr", ExitCode: 2, Payload: []byte("panic: synthetic\n")}
	if !q.record(time.Now(), req) {
		t.Fatal("first report")
	}
	seen := 0
	q.drain(time.Now(), func(r *api.TelemetryReportCrashRequest) bool {
		seen++
		if r.UptimeS != 0 {
			t.Fatal("out of order")
		}
		req.UptimeS = 2
		if !q.appendReport(t.Context(), req) {
			t.Fatal("append during export")
		}
		return true
	})
	if seen != 1 {
		t.Fatal("unexpected batch")
	}
	q.drain(time.Now(), func(r *api.TelemetryReportCrashRequest) bool {
		seen++
		if r.UptimeS != 2 {
			t.Fatal("lost appended report")
		}
		return true
	})
	if rows, ok := q.read(time.Now()); !ok || len(rows) != 0 || seen != 2 {
		t.Fatal("retirement")
	}
}

func TestStandClientFirstRoster(t *testing.T) {
	w := clientFixture(t, telemetryOwnerDir(t))
	localSubscriptionFixture(t, w)
	writeStandSource(t, w)
	w.source.library.options.allowPlan = func(context.Context, []byte) bool { return false }
	w.source.library.standCrashEpoch = 61
	p := attachStandPeer(t, w, nil)
	q := w.clientCrashFolder()
	if q == nil || q.epoch != 61 || q.files != w.stand.files || q.group != w.stand.group || q.revision != w.list.generation || q.consent != nil {
		t.Fatal("missing or premature grant")
	}
	closeStandOwner(t, w, p)
}
