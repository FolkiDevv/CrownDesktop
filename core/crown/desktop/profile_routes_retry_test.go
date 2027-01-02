package desktop

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"ThroneCore/crown/desktop/catalog"
)

const failSavedCommit = `CREATE TABLE reject_saved(id INTEGER REFERENCES route_profiles(id) DEFERRABLE INITIALLY DEFERRED);
 CREATE TRIGGER reject_update AFTER UPDATE OF prefs ON crown_library BEGIN INSERT INTO reject_saved VALUES(-1); END`

func savedRetryCommand(t *testing.T, w *profileWindow, index int) string {
	t.Helper()
	v := routeSnapshot(t, w)
	if v.Saved == nil || index >= len(v.Saved.Items) || !v.Saved.Items[index].Available {
		t.Fatal("missing eligible target")
	}
	return fmt.Sprintf(`"saved":%q`, v.Saved.Items[index].Key)
}

func finishSavedRetry(t *testing.T, w *profileWindow, result choiceResult) {
	t.Helper()
	if result.err == nil || w.routePreflight(t.Context(), result.err) {
		t.Fatal("expected disconnected save failure")
	}
	w.finishChoice(result)
	w.routeSaved(t.Context(), result.err)
	w.protectionSaved(result.err)
	if w.choiceDone != nil || w.routeJob != nil {
		t.Fatal("automatic retry")
	}
}

func TestSavedRetryConfirmedRollback(t *testing.T) {
	w := structuredFixture(t, failSavedCommit)
	read := func() string {
		var value string
		if err := w.source.DB.QueryRow(`SELECT json_array(revision,hex(prefs),
 (SELECT value FROM settings WHERE key='current_route_id'),
 (SELECT hex(records) FROM crown_records),
 (SELECT count(*) FROM reject_saved)) FROM crown_library`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := read()
	initial := w.list.routes.saved.Digest
	stale := routeAction(t, w, savedRetryCommand(t, w, 0))
	w.routeCommand(t.Context(), stale)
	if w.choiceDone == nil {
		t.Fatal("save refused before SQL")
	}
	finishSavedRetry(t, w, <-w.choiceDone)
	if read() != before || w.list.routes.saved.Digest != initial || w.state.Phase != "ready" || w.state.Error != "" || w.routeError != "save" {
		t.Fatal("rollback was not confirmed")
	}
	routeSQL(t, w, "DROP TRIGGER reject_update")
	w.routeCommand(t.Context(), stale)
	if w.routeError != "changed" || w.choiceDone != nil || read() != before {
		t.Fatal("replayed old answer")
	}
	routeWrite(t, w, savedRetryCommand(t, w, 0))
	if w.list.view.Routes.GlobalRoute != 2 || w.state.Phase != "ready" || w.routeError != "" {
		t.Fatal("explicit retry did not persist")
	}
}

func TestSavedRetryChangedSource(t *testing.T) {
	w := structuredFixture(t, "")
	key := savedRetryCommand(t, w, 0)
	old := routeAction(t, w, key)
	routeSQL(t, w, `UPDATE route_rules SET domain_json='["changed.example"]' WHERE disabled=1`)
	w.routeCommand(t.Context(), old)
	if w.choiceDone == nil {
		t.Fatal("no validation")
	}
	result := <-w.choiceDone
	if !errors.Is(result.err, catalog.ErrChanged) {
		t.Fatal("wrong failure")
	}
	finishSavedRetry(t, w, result)
	next := savedRetryCommand(t, w, 0)
	if key == next || w.routeError != "changed" || w.state.Phase != "ready" {
		t.Fatal("stale offer was retained")
	}
	w.routeCommand(t.Context(), routeAction(t, w, key))
	if w.choiceDone != nil || w.routeError != "unsupported" {
		t.Fatal("accepted revoked key with fresh revision")
	}
}

func TestSavedRetryChangedContext(t *testing.T) {
	for _, q := range []string{
		"UPDATE groups SET route_id=2",
		"UPDATE profiles SET outbound_json='{}'",
		"UPDATE route_profiles SET is_raw=1 WHERE id=2",
		"UPDATE crown_library SET revision=revision+1",
		"UPDATE settings SET value='2' WHERE key='current_route_id'",
	} {
		w := structuredFixture(t, "")
		old := routeAction(t, w, savedRetryCommand(t, w, 0))
		routeSQL(t, w, q)
		w.routeCommand(t.Context(), old)
		if w.choiceDone == nil {
			t.Fatal("not submitted")
		}
		finishSavedRetry(t, w, <-w.choiceDone)
		v := routeSnapshot(t, w)
		if w.state.Phase != "failed" || w.list.port != 0 || v.Saved == nil || v.Saved.Reason != "changed" || len(v.Saved.Items) > 0 {
			t.Fatal("changed context unlocked", q)
		}
	}
}

func TestSavedRetryUnconfirmedRollback(t *testing.T) {
	w := structuredFixture(t, "")
	// A plausible snapshot with no successful rollback cannot authorize retry.
	w.routeJob = &routeEdit{key: "pending", owner: w.list.routes}
	w.cancelChoice = func() {}
	finishSavedRetry(t, w, choiceResult{list: w.list, err: errProfileData})
	if w.state.Phase != "failed" || w.state.Port != 0 || len(routeSnapshot(t, w).Saved.Items) > 0 {
		t.Fatal("unconfirmed rollback unlocked")
	}
}

func TestSavedRetryConcurrentLock(t *testing.T) {
	for _, lock := range []string{"connected", "restoring", "restore_required", "failed", "pending", "startup"} {
		t.Run(lock, func(t *testing.T) {
			w := structuredFixture(t, failSavedCommit)
			old := routeAction(t, w, savedRetryCommand(t, w, 0))
			w.routeCommand(t.Context(), old)
			if w.choiceDone == nil {
				t.Fatal("not submitted")
			}
			result := <-w.choiceDone
			live, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch lock {
			case "connected":
				w.cancel = cancel
				w.state.Phase = "connected"
			case "restoring":
				w.restoring = true
			case "restore_required":
				w.state.Phase, w.state.Error = "failed", "restore_required"
			case "failed":
				w.state.Phase, w.state.Error = "failed", "existing failure"
			case "pending":
				w.protectionPending = true
			case "startup":
				w.startupPending = true
			}
			phase, message, port := w.state.Phase, w.state.Error, w.list.port
			finishSavedRetry(t, w, result)
			if live.Err() != nil || w.state.Phase != phase || w.state.Error != message || w.list.port != port || len(routeSnapshot(t, w).Saved.Items) != 0 {
				t.Fatal("overrode a competing state")
			}
			w.routeCommand(t.Context(), old)
			if w.choiceDone != nil || live.Err() != nil {
				t.Fatal("old answer escaped lock")
			}
		})
	}
}

func TestSavedRetryFailedPhaseBlocks(t *testing.T) {
	w := structuredFixture(t, "")
	cmd := routeAction(t, w, savedRetryCommand(t, w, 0))
	w.state.Phase, w.state.Error = "failed", "unrelated failure"
	if routeSnapshot(t, w).Saved.Items[0].Available {
		t.Fatal("offer during failure")
	}
	w.routeCommand(t.Context(), cmd)
	if w.choiceDone != nil || w.state.Error != "unrelated failure" {
		t.Fatal("cleared unrelated failure")
	}
}
