package desktop

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/desktop/telemetryclient"
)

// No request, including an accidental fallback to the ordinary subscription
// path, can use a real dialer. Only the test's private pipe may accept a GET.
func guardedUpdateOwner(t *testing.T) (*profileWindow, *ownerPeer, *atomic.Int32) {
	t.Helper()
	w, p := enabledOwner(t, telemetryOwnerDir(t))
	t.Cleanup(func() { closeStandOwner(t, w, p) })
	t.Cleanup(w.stopImport)
	t.Cleanup(w.stopChoice)
	fallback := new(atomic.Int32)
	w.source.library.options.Fetcher.DialContext = func(context.Context, string, string) (net.Conn, error) {
		fallback.Add(1)
		return nil, errTelemetryPipe
	}
	return w, p, fallback
}

func checkUpdateReply(t *testing.T, w *profileWindow, r standRequest, want bool) {
	t.Helper()
	if w.importDone != nil {
		w.finishImport(t.Context(), eligibilityResult(t, w))
	}
	select {
	case got := <-r.done:
		if got != want {
			t.Fatalf("update result=%v want %v", got, want)
		}
	default:
		t.Fatal("missing update result")
	}
	if w.importDone != nil || w.importCancel != nil || w.choiceDone != nil || w.cancelChoice != nil || w.cancel != nil {
		t.Fatal("update left a worker running")
	}
}

func TestStandUpdateRefuses(t *testing.T) {
	for _, test := range []string{
		"missing_dial", "proxy", "require_proxy", "connected", "busy", "pending", "disabled",
		"rejoined", "revision", "settings", "records", "archived", "replaced", "projection", "schema",
	} {
		t.Run(test, func(t *testing.T) {
			w, p, dials := guardedUpdateOwner(t)
			// A refused request must never reach either dialer.
			if test != "missing_dial" {
				w.stand.refreshDial = w.source.library.options.Fetcher.DialContext
			}
			a := w.bindStandApplier().(*standApplier)
			queries := map[string]string{
				"revision":   "UPDATE crown_library SET revision=revision+1",
				"settings":   "UPDATE crown_library SET prefs=CAST(prefs||' ' AS BLOB)",
				"records":    "UPDATE crown_records SET records=CAST(records||' ' AS BLOB)",
				"archived":   "UPDATE groups SET archive=1 WHERE url<>''",
				"replaced":   "UPDATE groups SET url=url||'/changed' WHERE url<>''",
				"projection": "UPDATE profiles SET name='changed' WHERE id=(SELECT min(id) FROM profiles)",
				"schema":     "CREATE TABLE synthetic_extra (payload TEXT)",
			}
			if query := queries[test]; query != "" {
				if _, err := w.source.DB.Exec(query); err != nil {
					t.Fatal(err)
				}
			}
			switch test {
			case "proxy":
				w.source.library.options.Fetcher.Proxy = func(*http.Request) (*url.URL, error) {
					dials.Add(1)
					return nil, errTelemetryPipe
				}
			case "require_proxy":
				w.source.library.options.Fetcher.RequireProxy = true
			case "connected":
				w.state.Phase = "connected"
			case "busy":
				w.protectionPending = true
			case "pending":
				w.finished = make(chan error)
			case "disabled":
				w.browser.disabled[a.group] = true
			case "rejoined":
				toggleStandGroup(t, w, true)
				p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
				toggleStandGroup(t, w, false)
				p.until(t, w, func(v telemetryclient.View) bool { return v.CanSend })
				if a.consent.Err() == nil || w.telemetry.RemoteConsent() == nil || w.telemetry.RemoteConsent() == a.consent {
					t.Fatal("missing renewed consent")
				}
			}
			before, writes := w.list, reconnectWrites(t, w)
			r := standRequest{ctx: a.consent, binding: a, update: true, event: newStandUpdateEvent(), done: make(chan bool, 1)}
			w.beginStandRequest(t.Context(), r)
			checkUpdateReply(t, w, r, false)
			if dials.Load() != 0 || reconnectWrites(t, w) != writes || w.list.generation != before.generation ||
				w.list.settings != before.settings || w.list.view.Selection != before.view.Selection {
				t.Fatal("refusal contacted a provider or changed the library")
			}
		})
	}
}

func TestStandUpdateInFlight(t *testing.T) {
	for _, test := range []string{"cancelled", "revoked", "shutdown", "revision", "archived", "redirect"} {
		t.Run(test, func(t *testing.T) {
			w, _, fallback := guardedUpdateOwner(t)
			ready, release := make(chan struct{}), make(chan struct{})
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			stub := &batchStub{reply: func(req *http.Request, n int) (int, string, string) {
				if n != 1 || req.Method != "GET" || req.Host != "127.0.0.1:18080" || req.RequestURI != "/sub" {
					return 400, "", ""
				}
				close(ready)
				select {
				case <-release:
				case <-ctx.Done():
					return 0, "", ""
				}
				if test == "redirect" {
					// Even an exact URL match cannot authorize a second request.
					return 302, "", standSubscription
				}
				return 200, libB, ""
			}}
			w.stand.refreshDial = stub.dial
			a := w.bindStandApplier().(*standApplier)
			op, cancel := context.WithCancel(a.consent)
			defer cancel()
			r := standRequest{ctx: op, binding: a, update: true, event: newStandUpdateEvent(), done: make(chan bool, 1)}
			before, writes := w.list, reconnectWrites(t, w)
			w.beginStandRequest(ctx, r)
			select {
			case <-ready:
			case <-ctx.Done():
				t.Fatal("missing subscription GET")
			}
			switch test {
			case "cancelled":
				cancel()
			case "revoked":
				w.telemetry.SubscriptionsChanged(nil)
				if op.Err() == nil {
					t.Fatal("consent survived withdrawal")
				}
			case "shutdown":
				w.stopImport()
			case "revision", "archived":
				query := "UPDATE crown_library SET revision=revision+1"
				if test == "archived" {
					query = "UPDATE groups SET archive=1 WHERE url<>''"
				}
				if !changedOne(w.source.DB.ExecContext(ctx, query)) {
					t.Fatal("failed to change provider during fetch")
				}
				writes++
			}
			close(release)
			checkUpdateReply(t, w, r, test == "redirect")
			if fallback.Load() != 0 || stub.calls.Load() != 1 || w.list.view.Selection != before.view.Selection ||
				w.list.settings != before.settings || w.lastFetch != nil {
				t.Fatal("unexpected fallback, redirect, selection or refresh receipt")
			}
			// A rejected redirect may commit the attempted refresh time. A stale
			// or cancelled update cannot write even that timestamp.
			if test != "redirect" && (reconnectWrites(t, w) != writes || w.list.generation != before.generation) {
				t.Fatal("stale response changed the library")
			}
		})
	}
}
