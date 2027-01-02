package desktop

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"ThroneCore/crown/subscription"
)

// Exercise the actual queue, SQLite owner and fetcher. batchStub uses net.Pipe.
func eligibilityOwner(t *testing.T) (*profileWindow, *batchStub) {
	t.Helper()
	w := repairFixture(t, filepath.Join(t.TempDir(), "copy"))
	t.Cleanup(w.stopImport)
	stub := &batchStub{reply: func(*http.Request, int) (int, string, string) { return 200, libA, "" }}
	w.source.library.options = LibraryOptions{AllowURL: func(raw string) bool {
		return raw == ownerURL || raw == ownerURL+"/next" || raw == "http://two.example.test/sub/b"
	}, RefreshInterval: time.Hour, Fetcher: subscription.Fetcher{DialContext: stub.dial, Timeout: 3 * time.Second}}
	return w, stub
}

func eligibilityResult(t *testing.T, w *profileWindow) importResult {
	t.Helper()
	select {
	case r := <-w.importDone:
		return r
	case <-time.After(4 * time.Second):
		t.Fatal("missing import result")
		return importResult{}
	}
}

func eligibilityManual(t *testing.T, w *profileWindow) {
	t.Helper()
	w.browse(t.Context(), "sources", 0)
	v := w.sourceView()
	if v == nil || v.Action != "refresh" {
		t.Fatal("no refresh offer")
	}
	w.browse(t.Context(), "refreshsource", v.ID)
}

func TestEligibilityOrigin(t *testing.T) {
	w, _ := eligibilityOwner(t)
	importText(t, w, ownerURL)
	eligibilityManual(t, w)
	r := eligibilityResult(t, w)
	w.finishImport(t.Context(), r)
	if r.err != nil || r.notice != "" || r.automatic {
		t.Error("confirmed manual refresh reported as scheduled")
	}
	w.startDue(t.Context())
	r = eligibilityResult(t, w)
	w.finishImport(t.Context(), r)
	if r.err != nil || r.notice != "" || !r.automatic {
		t.Error("missing scheduled result")
	}
}

func TestEligibilityAgent(t *testing.T) {
	w, stub := eligibilityOwner(t)
	if _, err := w.source.DB.Exec("INSERT INTO settings VALUES('user_agent2','Global/1')"); err != nil {
		t.Fatal(err)
	}
	seen := make(chan string, 2)
	stub.reply = func(r *http.Request, _ int) (int, string, string) { seen <- r.UserAgent(); return 200, libA, "" }
	importText(t, w, ownerURL)
	if w.state.Phase == "failed" || len(seen) != 1 || <-seen != "Global/1" {
		t.Error("global User-Agent ignored")
	}
	if _, err := w.source.DB.Exec(`ALTER TABLE groups ADD COLUMN sub_options_json TEXT NOT NULL DEFAULT '{}';
 UPDATE groups SET sub_options_json='{"user_agent":"Group/1"}'`); err != nil {
		t.Fatal(err)
	}
	eligibilityManual(t, w)
	importWait(t, w)
	if w.state.Phase == "failed" || len(seen) != 1 || <-seen != "Group/1" {
		t.Error("group User-Agent ignored")
	}
}

func TestEligibilityReplacedOffer(t *testing.T) {
	w, stub := eligibilityOwner(t)
	importText(t, w, ownerURL)
	w.browse(t.Context(), "sources", 0)
	v := w.sourceView()
	s := ownerState(t, w)
	s.Groups[0].URL = ownerURL + "/next"
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	db := w.source.DB
	if _, err = db.Exec("UPDATE crown_records SET records=?", raw); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE groups SET url=?", s.Groups[0].URL); err != nil {
		t.Fatal(err)
	}
	w.browse(t.Context(), "refreshsource", v.ID)
	r := eligibilityResult(t, w)
	w.finishImport(t.Context(), r)
	if r.err == nil || stub.calls.Load() != 1 {
		t.Error("stale offer fetched a coherently replaced URL")
	}
}
