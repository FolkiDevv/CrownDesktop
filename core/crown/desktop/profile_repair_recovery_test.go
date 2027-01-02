package desktop

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/repair"
)

// Only Close is used. Neither the old-port conflict nor the new-port
// reservation in these tests requires a socket or a platform probe.
type repairReservation struct {
	net.Listener
	closed int
}

func (r *repairReservation) Close() error { r.closed++; return nil }

func repairPortOffer() repairResult {
	return repairResult{
		view:   repairView{ID: 5, Status: "busy", Next: 2081},
		checks: repair.Results{repair.ProxyPort: repair.Failed(repair.FindingPortBusy)},
	}
}

func repairPortRow(t *testing.T, src ProfileSource) (int, int64, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var port int
	var rev int64
	var prefs string
	if err := src.DB.QueryRowContext(ctx, `SELECT value,revision,prefs FROM settings,crown_library
 WHERE key='inbound_socks_port' AND crown_library.id=1`).Scan(&port, &rev, &prefs); err != nil {
		t.Fatal(err)
	}
	return port, rev, prefs
}

func TestRepairPortCommitRetry(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "library")
	w := repairFixture(t, dir)
	importText(t, w, libA)
	src, before := w.source, w.list
	port, rev, prefs := repairPortRow(t, src)
	if port != 2080 || rev != before.generation {
		t.Fatal("missing initial port or revision")
	}
	// Both writes and the listener readback succeed. Only COMMIT fails.
	if _, err := src.DB.Exec(`CREATE TABLE fail_port(id INTEGER REFERENCES route_profiles(id) DEFERRABLE INITIALLY DEFERRED);
 CREATE TRIGGER reject_port AFTER UPDATE OF prefs ON crown_library BEGIN INSERT INTO fail_port VALUES(-1); END`); err != nil {
		t.Fatal(err)
	}
	// An independent interface edit must survive failure, retry and reopen.
	if _, err := readInterfaceSettings(t.Context(), src.DB); err != nil {
		t.Fatal(err)
	}
	if _, err := src.DB.Exec("UPDATE crown_interface SET language='en' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if i == 1 {
			if _, err := src.DB.Exec("DROP TRIGGER reject_port"); err != nil {
				t.Fatal(err)
			}
		}
		held := new(repairReservation)
		run := repairRun{reserve: func(_ context.Context, p uint16) (net.Listener, error) {
			if p == 2080 {
				return nil, libraryAddressInUse
			}
			if p != 2081 {
				t.Fatal("unapproved port", p)
			}
			return held, nil
		}}
		ctx, cancel := context.WithCancel(t.Context())
		w.cancelRepair = cancel
		w.repairID = int64(6 + i)
		w.result.view = repairView{ID: w.repairID, Status: "checking"}
		r := src.runChecks(ctx, before, repairPortOffer(), nil, run, func(repairProgress) {})
		r.view.ID = w.repairID
		if held.closed != 1 {
			t.Fatal("reservation was not released once", held.closed)
		}
		if i == 1 {
			// A Stop arriving after COMMIT cannot undo an approved save.
			w.repairAction(t.Context(), "stoprepair", w.repairID)
			if w.result.view.Status != "stopping" {
				t.Fatal("late stop was not delivered")
			}
		}
		w.finishRepair(r)
		w.repairAction(t.Context(), "report", w.repairID-1)
		if w.result.view.Report != "" {
			t.Fatal("stale report request accepted")
		}
		w.repairAction(t.Context(), "report", w.repairID)
		p, v, b := repairPortRow(t, src)
		if i == 0 {
			if w.result.view.Status != "failed" || w.result.view.Report != "" || w.list.port != before.port {
				t.Fatal("rejected save presented as a change")
			}
			if p != port || v != rev || b != prefs {
				t.Fatalf("failed COMMIT leaked port=%d revision=%d to next reader, want %d and %d", p, v, port, rev)
			}
			loaded, err := src.load(t.Context(), nil)
			if err != nil || loaded.port != before.port || loaded.generation != rev {
				t.Fatal("cannot start fresh transaction", err)
			}
			continue
		}
		if p != 2081 || v != rev+1 || b != prefs || w.list.port != 2081 || w.list.generation != v || w.result.view.Status != "fixed" ||
			!strings.Contains(w.result.view.Report, "port changed to a free one") {
			t.Fatal("retry or post-commit reporting failed", w.result.view.Status)
		}
	}
	if err := src.DB.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := repairFixture(t, dir)
	if ui, err := readInterfaceSettings(t.Context(), reopened.source.DB); err != nil || ui.Language != "en" {
		t.Fatal("unrelated interface edit lost", err)
	}
	if reopened.list.port != 2081 || reopened.list.generation != rev+1 || reopened.list.settings != before.settings || reopened.list.label != before.label {
		t.Fatal("approved save did not survive reopen")
	}
}

func TestRepairPortInterrupted(t *testing.T) {
	for _, step := range []string{"verifying", "reserved", "busy"} {
		t.Run(step, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "library")
			w := repairFixture(t, dir)
			importText(t, w, libA)
			src, before := w.source, w.list
			port, rev, prefs := repairPortRow(t, src)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			w.repairID, w.cancelRepair = 6, cancel
			w.result.view = repairView{ID: 6, Status: "checking"}
			held := new(repairReservation)
			run := repairRun{reserve: func(_ context.Context, p uint16) (net.Listener, error) {
				if p == 2080 || step == "busy" {
					return nil, libraryAddressInUse
				}
				if step != "reserved" || p != 2081 {
					t.Fatal("unexpected reservation")
				}
				w.repairAction(t.Context(), "stoprepair", 6)
				return held, nil
			}}
			result := src.runChecks(ctx, before, repairPortOffer(), nil, run, func(v repairProgress) {
				if step == "verifying" && v.stage == step {
					w.repairAction(t.Context(), "stoprepair", 6)
				}
			})
			result.view.ID = 6
			w.finishRepair(result)
			w.repairAction(t.Context(), "report", 6)
			r := w.result.view
			if step == "busy" {
				if r.Status != "failed" || r.Report != "" {
					t.Fatal("lost reservation reported as a save")
				}
			} else if r.Status != "stopped" || r.Report == "" || strings.Contains(r.Report, "port changed to a free one") {
				t.Fatal("incorrect cancellation report", r.Status)
			}
			wantClosed := 0
			if step == "reserved" {
				wantClosed = 1
			}
			if held.closed != wantClosed || r.Next != 0 || w.list.port != before.port {
				t.Fatal("stale offer or reservation")
			}
			if p, v, b := repairPortRow(t, src); p != port || v != rev || b != prefs {
				t.Fatal("change survived interruption")
			}
			if err := src.DB.Close(); err != nil {
				t.Fatal(err)
			}
			reopened := repairFixture(t, dir)
			if reopened.list.port != before.port || reopened.list.generation != rev || reopened.list.settings != before.settings {
				t.Fatal("partial change on reopen")
			}
		})
	}
}

func TestRepairPortStale(t *testing.T) {
	for _, edit := range []string{
		"UPDATE crown_library SET revision=revision+1",
		"UPDATE crown_library SET prefs=CAST(prefs || ' ' AS BLOB)",
		"UPDATE settings SET value='2082' WHERE key='inbound_socks_port'",
	} {
		w := repairFixture(t, filepath.Join(t.TempDir(), "library"))
		importText(t, w, libA)
		src, before := w.source, w.list
		if _, err := src.DB.Exec(edit); err != nil {
			t.Fatal(err)
		}
		port, rev, prefs := repairPortRow(t, src)
		run := repairRun{reserve: func(_ context.Context, p uint16) (net.Listener, error) {
			if p != before.port {
				t.Fatal("tried to reserve a stale offer")
			}
			return nil, libraryAddressInUse
		}}
		r := src.runChecks(t.Context(), before, repairPortOffer(), nil, run, func(repairProgress) {})
		if r.view.Status != "failed" || r.view.Next != 0 || r.list.port != 0 {
			t.Fatal("stale save accepted", edit)
		}
		if p, v, b := repairPortRow(t, src); p != port || v != rev || b != prefs {
			t.Fatal("newer edit overwritten", edit)
		}
	}
}

func TestRepairPortGuards(t *testing.T) {
	w := repairFixture(t, filepath.Join(t.TempDir(), "library"))
	importText(t, w, libA)
	if !w.canRepair() {
		t.Fatal("fixture cannot run repair")
	}
	w.restorePending = true
	if w.canRepair() {
		t.Fatal("bypassed restore")
	}
	w.restorePending = false
	for _, issue := range []string{"guard_lost", "blocked"} {
		w.protectionIssue = issue
		if w.canRepair() {
			t.Fatal("bypassed protection", issue)
		}
	}
	w.protectionIssue = ""
	run := repairRun{live: true, reserve: func(context.Context, uint16) (net.Listener, error) {
		t.Fatal("checked a port on a live session")
		return nil, nil
	}}
	r := w.source.runChecks(t.Context(), w.list, repairPortOffer(), nil, run, func(repairProgress) {})
	if r.view.Status != "failed" || r.list.port != 0 {
		t.Fatal("accepted live change")
	}
}
