package desktop

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/subscription"
)

// An otherwise valid native outbound with a resolver override is accepted
// by the subscription reader but cannot replace a working desktop group.
const refusedProjection = `{"type":"shadowsocks","tag":"DE","server":"one.example.test","server_port":444,"method":"aes-128-gcm","password":"trial","domain_resolver":"custom"}`
const siblingURL = "http://127.0.0.1:18080/second"

func fairnessPair(t *testing.T) (*profileWindow, *batchStub) {
	t.Helper()
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	t.Cleanup(w.stopImport)
	stub := &batchStub{reply: func(*http.Request, int) (int, string, string) { return 200, libA, "" }}
	w.source.library.options.Fetcher.DialContext = stub.dial
	importText(t, w, parameterURL)
	providerSend(t, w, "refresh_hours", 1)
	w.flushSettings()
	if w.refreshInterval() != time.Hour {
		t.Fatal("missing global setting")
	}
	w.scheduleRefresh(t.Context())
	<-time.After(time.Minute)
	importText(t, w, siblingURL)
	if stub.calls.Load() != 2 || w.due != parameterPair(t, w).Groups[0].ID {
		t.Fatal("missing pair")
	}
	return w, stub
}

// Receive the real owner channel before dispatch, just as serve does.
func fairnessTurn(t *testing.T, w *profileWindow, at time.Time, id int64, success bool) {
	t.Helper()
	select {
	case <-w.refreshTimer(true):
		if w.due != id || !time.Now().Equal(at) {
			t.Fatalf("automatic target %d at %v, want %d at %v", w.due, time.Now(), id, at)
		}
		w.refresh = nil
		w.startDue(t.Context())
	case <-time.After(3 * time.Hour):
		t.Fatal("no automatic refresh")
	}
	r := eligibilityResult(t, w)
	w.finishImport(t.Context(), r)
	if !r.automatic || (r.err == nil) != success || success && (r.fetch == nil || r.fetch.group != id) {
		t.Fatal("unexpected automatic result")
	}
}

func TestRefreshFairness(t *testing.T) {
	for _, mode := range []string{"projection", "write", "policy"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				w, s := fairnessPair(t)
				pair := parameterPair(t, w)
				a, b := pair.Groups[0], pair.Groups[1]
				switch mode {
				case "projection":
					entries := subscription.ParseBody([]byte(refusedProjection))
					if len(entries) != 1 || !entries[0].Check().Available() {
						t.Fatal("invalid fixture")
					}
					if _, _, ok := catalog.ImportedOutbound(entries[0]); ok {
						t.Fatal("resolver override accepted")
					}
					s.reply = func(r *http.Request, _ int) (int, string, string) {
						if r.URL.Path == "/parameters" {
							return 200, refusedProjection, ""
						}
						return 200, libB, ""
					}
				case "write":
					if _, err := w.source.DB.Exec(`CREATE TRIGGER reject_one BEFORE UPDATE ON groups WHEN OLD.id=(SELECT min(id) FROM groups) BEGIN SELECT RAISE(ABORT,'test'); END`); err != nil {
						t.Fatal(err)
					}
				case "policy":
					allow := w.source.library.options.AllowURL
					w.source.library.options.AllowURL = func(u string) bool { return u != parameterURL && allow(u) }
				}
				fairnessTurn(t, w, start.Add(time.Hour), a.ID, false)
				if mode == "policy" && s.calls.Load() != 2 {
					t.Fatal("contacted denied provider")
				}
				fairnessTurn(t, w, start.Add(90*time.Minute), b.ID, true)
				after := parameterPair(t, w)
				if !after.Groups[0].UpdatedAt.Equal(a.UpdatedAt) || !after.Groups[0].TriedAt.IsZero() || !after.Groups[1].UpdatedAt.Equal(time.Now()) {
					t.Fatal("wrong committed state")
				}
			})
		})
	}
}

func TestRefreshFairnessSharedFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		w, s := fairnessPair(t)
		pair := parameterPair(t, w)
		if _, err := w.source.DB.Exec("PRAGMA query_only=ON"); err != nil {
			t.Fatal(err)
		}
		for i := range 4 {
			fairnessTurn(t, w, start.Add(time.Hour+time.Duration(i)*subscription.RetryAfter), pair.Groups[i%2].ID, false)
			if int(s.calls.Load()) != 3+i {
				t.Fatal("unexpected attempts")
			}
		}
		if _, err := w.source.DB.Exec("PRAGMA query_only=OFF"); err != nil {
			t.Fatal(err)
		}
		fairnessTurn(t, w, start.Add(3*time.Hour), pair.Groups[0].ID, true)
		fairnessTurn(t, w, time.Now().Add(time.Second), pair.Groups[1].ID, true)
	})
}

func TestRefreshFairnessRearm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		w, s := fairnessPair(t)
		pair := parameterPair(t, w)
		s.reply = func(r *http.Request, _ int) (int, string, string) {
			if r.URL.Path == "/parameters" {
				return 200, refusedProjection, ""
			}
			return 200, libB, ""
		}
		fairnessTurn(t, w, start.Add(time.Hour), pair.Groups[0].ID, false)
		w.browse(t.Context(), "sources", 0)
		w.browse(t.Context(), "nextsource", w.sourceView().ID)
		eligibilityManual(t, w)
		importWait(t, w)
		if w.lastFetch == nil || w.lastFetch.origin != manualRefresh || w.lastFetch.group != pair.Groups[1].ID {
			t.Fatal("manual sibling blocked")
		}
		providerSend(t, w, "refresh_hours", 0)
		w.flushSettings()
		w.scheduleRefresh(t.Context())
		if w.refreshTimer(true) != nil {
			t.Fatal("Off armed")
		}
		<-time.After(5 * time.Minute)
		providerSend(t, w, "refresh_hours", 1)
		w.flushSettings()
		w.scheduleRefresh(t.Context())
		// Neither another commit nor enabling refresh may bypass the failed
		// provider's cooldown. A new success restores the normal schedule.
		s.reply = func(*http.Request, int) (int, string, string) { return 200, libA, "" }
		fairnessTurn(t, w, start.Add(90*time.Minute), pair.Groups[0].ID, true)
		fairnessTurn(t, w, start.Add(2*time.Hour), pair.Groups[1].ID, true)
		fairnessTurn(t, w, start.Add(150*time.Minute), pair.Groups[0].ID, true)
	})
}

// Exercise multiple complete cycles. A retry that only swaps the first
// two providers would never reach the third one.
func TestRefreshFairnessRepeated(t *testing.T) {
	for _, n := range []int{2, 3} {
		t.Run([]string{"pair", "trio"}[n-2], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				w, s := fairnessPair(t)
				healthy := "/second"
				if n == 3 {
					<-time.After(time.Minute)
					healthy = "/third"
					importText(t, w, "http://127.0.0.1:18080/third")
				}
				ids := w.batch.roster.ids
				if len(ids) != n {
					t.Fatal("roster")
				}
				s.reply = func(r *http.Request, _ int) (int, string, string) {
					if r.URL.Path == healthy {
						return 200, libB, ""
					}
					return 200, refusedProjection, ""
				}
				previous := map[int64]time.Time{}
				seen := map[int64]int{}
				for i := 0; i < 18; i++ {
					select {
					case <-w.refreshTimer(true):
					case <-time.After(2 * time.Hour):
						t.Fatal("stalled timer")
					}
					id := w.due
					now := time.Now()
					isHealthy := id == ids[n-1]
					minWait := subscription.RetryAfter
					if isHealthy {
						minWait = time.Hour
					}
					if now.Sub(previous[id]) < minWait {
						t.Fatal("premature retry", id)
					}
					previous[id] = now
					seen[id]++
					t.Log("automatic", id, "elapsed", now.Sub(start))
					w.refresh = nil
					w.startDue(t.Context())
					r := eligibilityResult(t, w)
					w.finishImport(t.Context(), r)
					if !r.automatic || (r.err == nil) != isHealthy || isHealthy && (r.fetch == nil || r.fetch.group != id) {
						t.Fatal("unexpected target result")
					}
					if i == n-1 && len(seen) != n {
						t.Fatal("starved first round")
					}
				}
				for _, id := range ids {
					if seen[id] < 3 {
						t.Fatal("starved provider", id)
					}
				}
				if s.calls.Load() != int32(n+18) {
					t.Fatal("unexpected fetch count")
				}
			})
		})
	}
}

func TestRefreshFairnessIdentity(t *testing.T) {
	for _, mode := range []string{"edit", "archive", "remove", "replace", "stale"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				w, s := fairnessPair(t)
				a := parameterPair(t, w).Groups[0]
				s.reply = func(*http.Request, int) (int, string, string) { return 200, refusedProjection, "" }
				fairnessTurn(t, w, start.Add(time.Hour), a.ID, false)
				s.reply = func(*http.Request, int) (int, string, string) { return 200, libA, "" }
				w.browse(t.Context(), "sources", 0)
				commit := func() {
					t.Helper()
					if w.choiceDone == nil {
						t.Fatal("missing choice")
					}
					r := protectionReceive(t, w.choiceDone)
					if r.err != nil || !r.sourcesChanged {
						t.Fatal("choice failed", r.err)
					}
					w.finishChoice(r)
					w.scheduleAfterCommit(t.Context(), r.removed)
				}
				switch mode {
				case "edit", "archive":
					w.browse(t.Context(), "nextsource", w.sourceView().ID)
					providerSend(t, w, "save_source_parameters", parameterEdit{parameterToken(t, w), "keep", "", 6})
					parameterFinish(t, w, true)
					if mode == "archive" {
						w.browse(t.Context(), "prevsource", w.sourceView().ID)
						providerSend(t, w, "disable_source", providerPages(t, w).SourceID)
						commit()
						providerSend(t, w, "restore_source", providerPages(t, w).SourceID)
						commit()
					}
					fairnessTurn(t, w, start.Add(90*time.Minute), a.ID, true)
				case "remove":
					providerSend(t, w, "confirm_remove_source", providerAsk(t, w))
					commit()
					if len(w.retryAt) != 0 || w.due == a.ID {
						t.Fatal("retained removed target")
					}
					importText(t, w, "http://127.0.0.1:18080/new")
					if parameterPair(t, w).Groups[1].ID == a.ID {
						t.Fatal("allocator reused removed id")
					}
					fairnessTurn(t, w, start.Add(61*time.Minute), w.due, true)
				case "replace", "stale":
					// A fresh re-add allocates a new ID. Separately simulate replacement
					// with identical IDs and timestamps and a different URL.
					state := parameterPair(t, w)
					state.Groups[0].URL = "http://127.0.0.1:18080/new"
					raw, err := json.Marshal(state)
					if err != nil {
						t.Fatal(err)
					}
					if _, err = w.source.DB.Exec("UPDATE crown_records SET records=?", raw); err != nil {
						t.Fatal(err)
					}
					if _, err = w.source.DB.Exec("UPDATE groups SET url=? WHERE id=?", state.Groups[0].URL, a.ID); err != nil {
						t.Fatal(err)
					}
					if mode == "stale" {
						fairnessTurn(t, w, start.Add(90*time.Minute), state.Groups[1].ID, false)
						if s.calls.Load() != 3 {
							t.Fatal("stale roster caused a fetch")
						}
					} else {
						w.scheduleRefresh(t.Context())
						fairnessTurn(t, w, start.Add(time.Hour+time.Second), a.ID, true)
					}
				}
			})
		})
	}
}
