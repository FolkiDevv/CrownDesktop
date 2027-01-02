package desktop

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/connection"
	local "ThroneCore/crown/desktop/repair"
)

func repairFixture(t *testing.T, dir string) *profileWindow {
	t.Helper()
	src, err := freshSource(t.Context(), dir, freshOptions(true))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { src.DB.Close() })
	src.systemDir = dir
	l, err := src.load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &profileWindow{source: src, list: l}
	w.state.Visible = true
	w.idle()
	return w
}

const repairSecret = "canary-77f0 https://one.example.test/sub?token=test-only 87f0994c-c2af-4bbc-b155-416767e9338a"

type repairProbes struct{ local.Platform }

func (repairProbes) OS() string                                         { return "windows" }
func (repairProbes) Processes(context.Context) ([]local.Process, error) { return nil, nil }
func (repairProbes) DefaultRouteTunnels(context.Context) ([]local.Adapter, error) {
	return []local.Adapter{{Name: repairSecret}}, nil
}
func (repairProbes) FirewallBlocks(context.Context, []string) ([]string, error) {
	return []string{repairSecret}, nil
}
func (repairProbes) ProxySlots(context.Context) ([]local.ProxySlot, error) { return nil, nil }
func (repairProbes) Listeners(_ context.Context, ports []int) ([]local.Listener, error) {
	return []local.Listener{{Port: ports[0], PID: 54321, Process: repairSecret}}, nil
}

func TestProfileRepairProtocol(t *testing.T) {
	for _, wire := range []string{`{"id":2,"action":"diagnose"}`, `{"id":2,"action":"fixport","question":1}`, `{"id":2,"action":"stoprepair","question":1}`, `{"id":2,"action":"report","question":1}`} {
		if _, e := profileCommand(wire, 1, 4, true); e != nil {
			t.Fatal(wire)
		}
		if _, e := profileCommand(wire, 1, 2, true); e == nil {
			t.Fatal("leaked into v2", wire)
		}
	}
	for _, wire := range []string{`{"id":2,"action":"fixport"}`, `{"id":2,"action":"fixport","question":1,"port":2081}`, `{"id":2,"action":"report","question":0}`, `{"id":2,"action":"stoprepair","question":1,"question":2}`, `{"id":2,"action":"diagnose","question":1}`} {
		if _, e := profileCommand(wire, 1, 4, true); e == nil {
			t.Fatal(wire)
		}
	}
}

func TestProfileRepairTransaction(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "library")
	w := repairFixture(t, dir)
	busy, e := reserveLibraryPort(ctx, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer busy.Close()
	if _, e = w.source.DB.Exec("UPDATE settings SET value=? WHERE key='inbound_socks_port'", fmt.Sprint(busy.Addr().(*net.TCPAddr).Port)); e != nil {
		t.Fatal(e)
	}
	importText(t, w, libA+"\n"+libB)
	src, before := w.source, w.list
	noop := func(string) {}
	r := src.localChecks(ctx, before, repairResult{}, repairProbes{}, noop)
	if r.view.Next == 0 || r.view.Status != "busy" || !strings.Contains(r.text, "proxy_port") {
		t.Fatal("missing port conflict", r.view)
	}
	for _, secret := range strings.Fields(repairSecret + " pass@ secret-field") {
		if strings.Contains(r.text, secret) {
			t.Fatal("unsanitized output")
		}
	}
	r.view.ID = 4
	w.repairID, w.result = 4, r
	w.repairAction(ctx, "fixport", 3)
	w.repairAction(ctx, "report", 3)
	if w.repaired != nil || w.result.view.Report != "" {
		t.Fatal("stale answer")
	}
	w.repairAction(ctx, "report", 4)
	frames, err := w.frames(4)
	if err != nil || !strings.Contains(frames[len(frames)-1], "proxy_port") {
		t.Fatal("missing report", err)
	}
	w.repairAction(ctx, "report", 4)
	if w.result.view.Report != "" {
		t.Fatal("did not hide report")
	}
	assertOld := func() {
		t.Helper()
		l, e := src.load(ctx, nil)
		if e != nil || l.port != before.port || l.generation != before.generation {
			t.Fatal("partial change", e)
		}
	}
	assertOld()
	if !r.view.Conflict || !r.view.Firewall {
		t.Fatal("other findings hidden")
	}
	offer := r
	next := r.view.Next
	held, err := reserveLibraryPort(ctx, next)
	if err != nil {
		t.Fatal(err)
	}
	r = src.localChecks(ctx, before, offer, nil, noop)
	held.Close()
	if r.view.Status != "failed" {
		t.Fatal("lost race", r.view)
	}
	assertOld()
	op, cancel := context.WithCancel(ctx)
	defer cancel()
	r = src.localChecks(op, before, offer, nil, func(phase string) {
		if phase == "verifying" {
			cancel()
		}
	})
	if r.view.Status != "stopped" {
		t.Fatal("missing stop", r.view)
	}
	assertOld()
	r = src.localChecks(ctx, before, offer, nil, noop)
	if !r.view.Conflict || !r.view.Firewall || r.view.Status != "fixed" || r.list.port != next || !strings.Contains(r.text, "fixed") {
		t.Fatal("not confirmed", r.view)
	}
	if _, e := src.changeLibraryPort(ctx, before, next, noop); e == nil {
		t.Fatal("replayed change")
	}
	busy.Close()
	cleared := src.localChecks(ctx, before, offer, repairProbes{}, noop)
	if cleared.view.Next != 0 || cleared.view.Status != "conflict" || cleared.list.port != 0 {
		t.Fatal("obsolete offer", cleared.view)
	}
	src.DB.Close()
	reopened := repairFixture(t, dir)
	if reopened.list.port != next || reopened.list.generation != before.generation+1 || reopened.list.label != before.label {
		t.Fatal("lost selection or port")
	}
	// A newer change of just the port also invalidates the displayed offer.
	if _, e := reopened.source.DB.Exec("UPDATE settings SET value='2180' WHERE key='inbound_socks_port'"); e != nil {
		t.Fatal(e)
	}
	if _, e := reopened.source.changeLibraryPort(ctx, reopened.list, next+1, noop); e == nil {
		t.Fatal("user change overwritten")
	}
	var value string
	if e := reopened.source.DB.QueryRow("SELECT value FROM settings WHERE key='inbound_socks_port'").Scan(&value); e != nil || value != "2180" {
		t.Fatal("unexpected port")
	}
}

func TestProfileRepairOwnerLoss(t *testing.T) {
	w := repairFixture(t, filepath.Join(t.TempDir(), "library"))
	importText(t, w, libA)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan repairResult)
	w.cancelRepair, w.repaired, w.repairID = cancel, done, 9
	w.result.view = repairView{ID: 9, Status: "checking"}
	go func() { <-ctx.Done(); done <- repairResult{view: repairView{ID: 9, Status: "stopped"}} }()
	w.repairAction(t.Context(), "stoprepair", 8)
	w.handle(t.Context(), command{Action: "connect"})
	if ctx.Err() != nil || w.cancel != nil || !w.lockedRows() {
		t.Fatal("operation crossed repair")
	}
	w.stopRepair()
	if ctx.Err() == nil || w.repairView() != nil || w.lockedRows() {
		t.Fatal("renderer loss did not drain worker")
	}
}

func checkRepairJournal(t *testing.T, p uint16) {
	sys := librarySystem(t.TempDir(), true)
	sys.backend = &verifiedProxy{ProxyBackend: &connection.WindowsProxy{Settings: &trialRegistry{}}}
	rec := &connection.Record{Generation: 1, Mode: connection.ModeSystemProxy, Proxy: &connection.ProxyRecord{Applied: sys.backend.Desired(nil, listenAddr, p)}}
	if (sys.validate(t.Context(), rec) == nil) != (p <= lastLibraryPort) {
		t.Fatal("unexpected port accepted or valid journal blocked")
	}
}
func TestProfileRepairJournal(t *testing.T) {
	for _, p := range []uint16{2080, 2081, lastLibraryPort, lastLibraryPort + 1} {
		t.Run(fmt.Sprint(p), func(t *testing.T) { checkRepairJournal(t, p) })
	}
}
