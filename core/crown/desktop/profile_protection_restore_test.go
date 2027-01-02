package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/shortcuts"
	"ThroneCore/crown/subscription"
)

func failedProtection(t *testing.T, kill bool) *protectionFixture {
	t.Helper()
	f := newProtectionFixture(t)
	f.save(t, `"tun":true`)
	if kill {
		f.save(t, `"kill_switch":true`)
	}
	f.failRestore = true
	f.handle(t.Context(), command{Action: "connect"})
	f.progress(protectionReceive(t, f.updates))
	if f.state.Phase != "connected" {
		t.Fatal("no verified synthetic session")
	}
	f.handle(t.Context(), command{Action: "disconnect"})
	err := protectionReceive(t, f.finished)
	f.finish(err)
	f.routeStopped(t.Context())
	if !errors.Is(err, errProxyRestore) || f.state.Error != "restore_required" || !f.b.failed.Load() || f.restores != 1 {
		t.Fatal("failed rollback was not recorded")
	}
	return f
}

func checkRestoreLock(t *testing.T, w *profileWindow) {
	t.Helper()
	v, p := w.cardView(), w.protectionView()
	if w.state.Error != "restore_required" || !w.lockedRows() || w.canRepair() || w.repairDetails().Enabled ||
		w.canEditPages() || v.Edit || v.Refresh || v.Prepare || v.Remove || v.Connect != "" || v.Undo != "" ||
		p.Error != "restore" || p.Editable || p.CanRequest {
		t.Fatal("unsafe actions available during recovery", w.state.Phase, w.state.Error)
	}
}

func TestProfileProtectionRestoreLock(t *testing.T) {
	for _, trigger := range []string{"connect", "hotkey"} {
		t.Run(trigger, func(t *testing.T) {
			f := failedProtection(t, trigger == "hotkey")
			w, ctx := f.profileWindow, t.Context()
			generation, recovers := w.list.generation, f.recovers
			id := personalHandle(w.list.view.Servers.Own[0].ID)
			checkRestoreLock(t, w)
			w.state.Error = "" // a stale display reset must not grant permissions
			if w.canRepair() || !w.lockedRows() || w.cardView().Edit {
				t.Fatal("gates depended on the error text")
			}
			w.idle()
			for _, action := range []string{"select", "manual", "system", "import", "hide", "show"} {
				w.handle(ctx, command{Action: action, Server: id, URL: libA})
			}
			if w.choiceDone != nil || w.finished != nil || w.inboxView() != nil || w.importDone != nil {
				t.Fatal("blocked operation started")
			}
			checkRestoreLock(t, w)
			if trigger == "hotkey" {
				keys := make(chan shortcuts.Action, 2)
				keys <- shortcuts.ToggleConnection
				keys <- shortcuts.ShowMainWindow // end the nil-renderer loop
				if !w.serve(ctx, nil, nil, keys, 0) || len(keys) != 0 {
					t.Fatal("shortcut not dispatched")
				}
			} else {
				w.handle(ctx, command{Action: "connect"})
				checkRestoreLock(t, w)
			}
			if w.finished != nil {
				w.finish(protectionReceive(t, w.finished))
				w.routeStopped(ctx)
			}
			checkRestoreLock(t, w)
			for _, action := range []string{"prepare", "remove", "rename", "connect"} {
				c := cardChange{Action: action, ID: id, Revision: w.cardView().Revision}
				if action == "rename" {
					c.Name = "Test"
				}
				w.cardCommand(ctx, c)
				if w.choiceDone != nil || w.finished != nil {
					t.Fatal("accepted after failed retry", action)
				}
			}
			lines, err := w.frames(profileProtocol)
			var page, last profilePacket
			if err != nil || len(lines) != 2 || json.Unmarshal([]byte(lines[0]), &page) != nil ||
				json.Unmarshal([]byte(lines[1]), &last) != nil || last.State == nil || last.State.Error != "restore_required" {
				t.Fatal("lost recovery warning on renderer replacement", err)
			}
			for _, row := range page.Rows {
				if row.Selectable {
					t.Fatal("selectable row during restore")
				}
			}
			record, err := f.b.journal.Load()
			if err != nil || record == nil || !f.b.failed.Load() || f.starts != 1 || f.asks != 0 || f.restores != 2 ||
				f.recovers != recovers || w.list.generation != generation || w.state.Phase != "failed" {
				t.Fatal("retry changed session, library, grant or journal")
			}
		})
	}
}

func TestProfileProtectionRestoreQueue(t *testing.T) {
	f := failedProtection(t, true)
	w, ctx := f.profileWindow, t.Context()
	due := make(chan time.Time, 1)
	due <- time.Now()
	w.refresh = due
	w.enqueue(libA, subscription.SourceText)
	if w.pending != nil || w.queue.Len() != 1 || w.refreshTimer(true) != nil || len(due) != 1 {
		t.Fatal("prompt or refresh ran before recovery")
	}
	f.failRestore = false
	w.handle(ctx, command{Action: "connect"})
	w.finish(protectionReceive(t, w.finished))
	w.routeStopped(ctx)
	record, err := f.b.journal.Load()
	if err != nil || record != nil || !f.b.ready() || f.starts != 1 || f.restores != 2 || w.cancel != nil ||
		w.state.Phase != "ready" || w.state.Error != "" || !w.canRepair() || !w.cardView().Prepare || !w.cardView().Remove {
		t.Fatal("verified recovery must return to idle without reconnect")
	}
	w.presentNext()
	if w.pending == nil || w.refreshTimer(true) != nil {
		t.Fatal("lost queued question or refreshed during consent")
	}
	w.answer(ctx, w.question, false)
	if w.refreshTimer(true) != due || w.refreshTimer(false) != nil || len(due) != 1 {
		t.Fatal("refresh did not resume after recovery and dismissal")
	}
	importText(t, w, libA)
	w.enqueue(libB, subscription.SourceText)
	first := w.question
	// A lock arriving with a question displayed must not consume consent.
	f.b.failed.Store(true)
	w.answer(ctx, first, true)
	w.answer(ctx, first+1, false)
	if w.pending == nil || w.question != first || w.queue.Len() != 1 || w.importDone != nil {
		t.Fatal("consumed a blocked or unbound answer")
	}
	w.answer(ctx, first, false)
	if w.pending != nil || w.queue.Len() != 0 || w.importDone != nil {
		t.Fatal("dismissal blocked")
	}
}

type waitingRestore struct {
	protectionWatch
	entered chan struct{}
}

func (r waitingRestore) Restore(ctx context.Context) error {
	close(r.entered)
	<-ctx.Done()
	return ctx.Err()
}

func TestProfileProtectionRestoreCancel(t *testing.T) {
	f := failedProtection(t, false)
	wait := waitingRestore{f.b.retry.watch, make(chan struct{})}
	f.b.retry.watch = wait
	f.handle(t.Context(), command{Action: "connect"})
	protectionReceive(t, wait.entered)
	first := f.finished
	f.handle(t.Context(), command{Action: "connect"})
	if f.finished != first {
		t.Fatal("second retry started")
	}
	actions := make(chan activation, 1)
	quit := activation{action: "QUIT", ack: make(chan struct{})}
	actions <- quit
	if f.serve(t.Context(), nil, actions, nil, 0) {
		t.Fatal("quit did not exit")
	}
	protectionReceive(t, quit.ack)
	f.handle(t.Context(), command{Action: "cancel"})
	checkRestoreLock(t, f.profileWindow)
	f.finish(protectionReceive(t, f.finished))
	checkRestoreLock(t, f.profileWindow)
	if record, err := f.b.journal.Load(); err != nil || record == nil || !f.b.failed.Load() || f.cancel != nil {
		t.Fatal("cancel lost rollback state")
	}
}

type unclearedJournal struct{ connection.Journal }

func (unclearedJournal) Clear() error { return errProxyRestore }

func TestProfileProtectionRestoreEvidence(t *testing.T) {
	for _, test := range []string{"missing", "changed", "closed", "clear", "vm"} {
		t.Run(test, func(t *testing.T) {
			f := failedProtection(t, false)
			f.failRestore = false
			switch test {
			case "missing":
				if err := f.b.journal.Clear(); err != nil {
					t.Fatal(err)
				}
			case "changed":
				r := f.b.retry.record
				r.Generation++
				if err := f.b.journal.Save(&r); err != nil {
					t.Fatal(err)
				}
			case "closed":
				close(f.gone)
			case "clear":
				f.b.journal = unclearedJournal{f.b.journal}
			case "vm":
				f.source.library.options.allowPlan = func(context.Context, []byte) bool { return true }
			}
			f.handle(t.Context(), command{Action: "connect"})
			if f.finished != nil {
				f.finish(protectionReceive(t, f.finished))
			}
			checkRestoreLock(t, f.profileWindow)
			r, err := f.b.journal.Load()
			if err != nil || (r == nil) != (test == "missing") || !f.b.failed.Load() || f.starts != 1 || test != "clear" && f.restores != 1 {
				t.Fatal("unverified restore accepted")
			}
		})
	}
	for _, stopErr := range []error{ErrProfileStart, connection.ErrKillSwitch} {
		f := newProtectionFixture(t)
		f.save(t, `"tun":true`, `"kill_switch":true`)
		if err := f.b.journal.Save(&connection.Record{Generation: 1, Mode: connection.ModeTun, CoreStarted: true, GuardArmed: true}); err != nil {
			t.Fatal(err)
		}
		f.cancel = func() {}
		f.finish(f.b.finishRestore(t.Context(), fixtureWatch{f}, stopErr))
		f.handle(t.Context(), command{Action: "connect"})
		checkRestoreLock(t, f.profileWindow)
		if !errors.Is(f.b.recover(t.Context()), errProxyRestore) {
			t.Fatal("startup recovery bypassed a failed live owner")
		}
		if r, err := f.b.journal.Load(); err != nil || r == nil || !r.GuardArmed || !r.CoreStarted || f.finished != nil || f.restores != 0 || !f.b.failed.Load() {
			t.Fatal("unconfirmed stop or disarm allowed recovery")
		}
	}
}

func TestProfileProtectionSystemRetry(t *testing.T) {
	w := newProtectionFixture(t).profileWindow
	w.source.protection = nil
	selectAndWait(w, t.Context(), command{Action: "system"})
	if !w.list.system {
		t.Fatal("missing system fixture")
	}
	// Stop the worker before startProxyWatch. Inject watcher outcomes only
	// at the owner boundary, including the first verified session sample.
	w.source.Probe = nil
	w.cancel = func() {}
	w.finish(errProxyRestore)
	for _, outcome := range []string{"unavailable", "cancel", "verified"} {
		checkRestoreLock(t, w)
		w.handle(t.Context(), command{Action: "connect"})
		if !errors.Is(protectionReceive(t, w.finished), ErrProfileStart) {
			t.Fatal("retry did not enter guarded system path")
		}
		checkRestoreLock(t, w)
		switch outcome {
		case "cancel":
			w.handle(t.Context(), command{Action: "disconnect"})
			w.progress(profileSample{})
			w.finish(context.Canceled)
		case "unavailable":
			w.finish(errSystemProxy)
		case "verified":
			w.progress(profileSample{latency: 1})
			if w.restoreRequired() || w.state.Phase != "connected" {
				t.Fatal("verified system retry still locked")
			}
			w.handle(t.Context(), command{Action: "disconnect"})
			w.finish(context.Canceled)
		}
	}
	if w.lockedRows() || !w.canRepair() || w.state.Phase != "ready" {
		t.Fatal("ordinary disconnect did not return to idle")
	}
}
