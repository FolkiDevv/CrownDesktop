package desktop

import (
	"context"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"ThroneCore/crown/subscription"
)

// Inspect the actual final packet, including the absence of provider fields.
func recoveryResult(t *testing.T, w *profileWindow, attempt int64) string {
	t.Helper()
	lines, err := w.frames(profileProtocol)
	if err != nil || len(lines) == 0 {
		t.Fatal("no owner state")
	}
	for i, line := range lines {
		if len(line) >= jsonLimit || strings.Contains(line, "_added") || strings.Contains(line, "provider-secret") || strings.Contains(line, "://") ||
			i != len(lines)-1 && (strings.Contains(line, "subscription_add_failed") || strings.Contains(line, "add_failure_detail")) {
			t.Fatal("unsafe or ambiguous result")
		}
	}
	var packet struct {
		Pages map[string]json.RawMessage `json:"pages"`
	}
	if json.Unmarshal([]byte(lines[len(lines)-1]), &packet) != nil || packet.Pages == nil {
		t.Fatal("no final pages")
	}
	raw := packet.Pages["subscription_add_failed"]
	detail := packet.Pages["add_failure_detail"]
	if attempt == 0 {
		if raw != nil || detail != nil {
			t.Fatal("unexpected failure")
		}
		return ""
	}
	generation := strconv.FormatInt(w.list.generation, 10)
	var fields map[string]string
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 2 || fields["generation"] != generation || fields["attempt"] != strconv.FormatInt(attempt, 10) ||
		w.state.Error != "" || w.state.Phase != "empty" && w.state.Phase != "ready" {
		t.Fatal("wrong recovery or idle state")
	}
	if detail == nil {
		return ""
	}
	var hint map[string]string
	if json.Unmarshal(detail, &hint) != nil || len(hint) != 3 || hint["generation"] != generation ||
		hint["attempt"] != fields["attempt"] || hint["reason"] == "" {
		t.Fatal("unbound failure detail")
	}
	return hint["reason"]
}

func TestRecoveryRetry(t *testing.T) {
	for _, phase := range []string{"empty", "ready"} {
		t.Run(phase, func(t *testing.T) {
			w := additionWindow(t)
			ctx := t.Context()
			if phase == "ready" {
				importText(t, w, libB)
				additionPages(t, w)
				selectFirstFixed(t, w)
			}
			records := func() string {
				var rev int64
				var prefs, raw []byte
				if w.source.DB.QueryRow(readLibrary).Scan(&rev, &prefs, &raw) != nil || rev != w.list.generation {
					t.Fatal("revision mismatch")
				}
				return string(raw)
			}
			before, revision, selection := records(), w.list.generation, w.list.view.Selection
			stub := &batchStub{reply: func(_ *http.Request, n int) (int, string, string) {
				if n == 1 {
					return 403, "provider-secret", ""
				}
				return 200, libA, ""
			}}
			w.source.library.options.Fetcher.DialContext = stub.dial
			add := command{Action: "import", URL: ownerURL}
			w.handle(ctx, add)
			first := w.question
			if first == 0 || stub.calls.Load() != 0 {
				t.Fatal("missing approval")
			}
			w.answer(ctx, first, true)
			importWait(t, w)
			w.presentNext()
			recoveryResult(t, w, 1)
			w.answer(ctx, first, true)
			recoveryResult(t, w, 0)
			if w.state.Phase != phase || revision != w.list.generation || records() != before || selection != w.list.view.Selection ||
				w.cancel != nil || w.fetching != "" || w.pending != nil || w.importDone != nil || w.refresh != nil || len(w.browser.items) != 0 || stub.calls.Load() != 1 {
				t.Fatal("failed add changed owner or retried")
			}
			w.handle(ctx, add)
			retry := w.question
			w.answer(ctx, first, true)
			w.answer(ctx, first, false)
			if retry <= first || w.question != retry || w.pending == nil || w.importDone != nil || stub.calls.Load() != 1 {
				t.Fatal("stale answer consumed retry")
			}
			w.answer(ctx, retry, true)
			importWait(t, w)
			p := additionPages(t, w)
			if p.SubscriptionAddFailed != nil || p.AddFailureDetail != nil || p.PersonalAdded != nil || p.SubscriptionAdded == nil || !p.SubscriptionAdded.Sole || p.SubscriptionAdded.Servers != 1 ||
				w.cancel != nil || len(w.browser.items) != 1 || w.list.generation != revision+1 || stub.calls.Load() != 2 {
				t.Fatal("expected one approved retry and one addition")
			}
			recoveryResult(t, w, 0)
		})
	}
}

func TestRecoveryRepeated(t *testing.T) {
	w := additionWindow(t)
	ctx := t.Context()
	for i, err := range []error{context.DeadlineExceeded, net.ErrClosed} {
		w.source.library.options.Fetcher.DialContext = func(context.Context, string, string) (net.Conn, error) { return nil, err }
		importText(t, w, ownerURL)
		if got := recoveryResult(t, w, int64(i+1)); got != []string{"timeout", ""}[i] {
			t.Fatal("reason carried over to a different attempt")
		}
		recoveryResult(t, w, 0)
	}
	calls := intervalReply(&w.source.library.options.Fetcher, 403, "X-Hwid-Limit: true\r\n", "provider-secret")
	w.handle(ctx, command{Action: "import", URL: ownerURL})
	q := w.question
	w.enqueue(libB, subscription.SourceDrop)
	w.answer(ctx, q, true)
	importWait(t, w)
	w.presentNext()
	if recoveryResult(t, w, 3) != "limit" {
		t.Fatal("missing limit alongside queued approval")
	}
	if w.question <= q || w.pending == nil || w.state.Pending == "" || w.list.generation != 1 || calls.Load() != 1 {
		t.Fatal("lost queued approval")
	}
	w.answer(ctx, w.question, false)
	recoveryResult(t, w, 0)
}

func TestRecoverySuppressed(t *testing.T) {
	for _, mode := range []string{"cancel", "late", "closing", "replacement", "restore", "revision", "records", "overflow", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			w := additionWindow(t)
			intervalReply(&w.source.library.options.Fetcher, 403, "", "")
			w.handle(ctx, command{Action: "import", URL: ownerURL})
			w.answer(ctx, w.question, true)
			r := eligibilityResult(t, w)
			switch mode {
			case "cancel":
				w.importCommand(ctx, command{Action: "cancel"})
			case "late":
				r.cancelled = true
			case "closing":
				closed, cancel := context.WithCancel(ctx)
				cancel()
				ctx = closed
			case "replacement":
				w.reportImport = false
			case "restore":
				w.restorePending = true
			case "revision", "records":
				query := "UPDATE crown_library SET revision=revision+1"
				if mode == "records" {
					query = "UPDATE crown_records SET records=CAST(records || ' ' AS BLOB)"
				}
				if _, err := w.source.DB.Exec(query); err != nil {
					t.Fatal(err)
				}
			case "overflow":
				w.failedAttempts = math.MaxInt64
			}
			w.finishImport(ctx, r)
			if mode == "legacy" {
				lines, err := w.frames(protocolVersion)
				wire := strings.Join(lines, "")
				if err != nil || strings.Contains(wire, "subscription_add_failed") || strings.Contains(wire, "add_failure_detail") {
					t.Fatal("legacy result")
				}
			}
			recoveryResult(t, w, 0)
			if mode == "restore" {
				if w.state.Error != "restore_required" || w.state.Phase != "failed" {
					t.Fatal("restore masked")
				}
			} else if w.state.Phase != "empty" || w.state.Error != "" {
				t.Fatal("spurious connection failure")
			}
		})
	}
}

func TestRecoveryOtherOutcomes(t *testing.T) {
	for _, mode := range []string{"decline", "denied", "proxy", "stored", "existing", "manual", "scheduled", "rollback"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			w := additionWindow(t)
			if mode == "existing" || mode == "manual" || mode == "scheduled" {
				importText(t, w, ownerURL)
				additionPages(t, w)
			}
			calls := intervalReply(&w.source.library.options.Fetcher, 403, "", "")
			switch mode {
			case "decline", "denied":
				raw := ownerURL
				if mode == "denied" {
					raw += "/forbidden"
				}
				w.handle(ctx, command{Action: "import", URL: raw})
				w.answer(ctx, w.question, false)
			case "proxy":
				w.source.library.options.Fetcher.RequireProxy = true
				importText(t, w, ownerURL)
			case "stored":
				intervalReply(&w.source.library.options.Fetcher, 200, "X-Hwid-Limit: true\r\n", libA)
				importText(t, w, ownerURL)
				if len(w.browser.items) != 1 || w.list.generation != 2 {
					t.Fatal("stored-only response lost")
				}
			case "rollback":
				if _, err := w.source.DB.Exec("CREATE TRIGGER reject_update BEFORE UPDATE ON crown_records BEGIN SELECT RAISE(ABORT,'rollback'); END"); err != nil {
					t.Fatal(err)
				}
				intervalReply(&w.source.library.options.Fetcher, 200, "", libA)
				importText(t, w, ownerURL)
				if w.state.Phase != "failed" || w.list.generation != 1 {
					t.Fatal("commit error masked")
				}
			case "manual":
				eligibilityManual(t, w)
				importWait(t, w)
			case "scheduled":
				w.startDue(ctx)
				importWait(t, w)
			case "existing":
				importText(t, w, ownerURL)
			}
			if (mode == "decline" || mode == "denied" || mode == "proxy") && (calls.Load() != 0 || w.importDone != nil) {
				t.Fatal("unapproved request")
			}
			if (mode == "existing" || mode == "manual" || mode == "scheduled") && (calls.Load() != 1 || w.state.Phase != "failed" || len(w.browser.items) != 1) {
				t.Fatal("refresh changed")
			}
			recoveryResult(t, w, 0)
		})
	}
}

func TestRecoveryKeepsExistingSource(t *testing.T) {
	w := additionWindow(t)
	importText(t, w, libB)
	selectFirstFixed(t, w)
	importText(t, w, ownerURL)
	additionPages(t, w)
	prev, selected, refresh, last := w.list.generation, w.list.view.Selection, w.refresh, w.lastFetch
	calls := intervalReply(&w.source.library.options.Fetcher, 403, "", "")
	importText(t, w, ownerURL+"/next")
	recoveryResult(t, w, 1)
	if calls.Load() != 1 || w.list.generation != prev || w.list.view.Selection != selected || len(w.browser.items) != 1 || w.refresh != refresh || last == nil || w.lastFetch != last {
		t.Fatal("failed second subscription changed the committed source")
	}
}

func TestRecoveryFailureDetail(t *testing.T) {
	w := additionWindow(t)
	for i, tc := range []struct {
		status                int
		headers, body, reason string
	}{
		{403, "", "provider-secret", "forbidden"},
		{403, "", "Device limit reached\nprovider-secret", "limit"},
		{403, "X-Hwid-Max-Devices-Reached: true\r\n", libA, "limit"},
		{503, "", "Device limit reached\nprovider-secret", ""},
		{206, "", libA, "incomplete"},
		{401, "", "provider-secret", ""},
	} {
		calls := intervalReply(&w.source.library.options.Fetcher, tc.status, tc.headers+"Profile-Title: provider-secret\r\n", tc.body)
		importText(t, w, ownerURL)
		if got := recoveryResult(t, w, int64(i+1)); got != tc.reason {
			t.Fatalf("case %d: unexpected failure detail", i)
		}
		recoveryResult(t, w, 0)
		if calls.Load() != 1 || w.list.generation != 1 || w.state.Phase != "empty" || len(w.browser.items) != 0 || w.refresh != nil {
			t.Fatal("failed download retried or changed the library")
		}
	}
}

func TestRecoveryDetailBudget(t *testing.T) {
	w := additionWindow(t)
	intervalReply(&w.source.library.options.Fetcher, 403, "", "provider-secret")
	importText(t, w, ownerURL)
	// Measure the same pending prompt and revision, including the final LF.
	w.state.Revision++
	size := func(event, detail bool) int {
		t.Helper()
		lines, err := w.streamFrames(profileProtocol)
		var p profilePacket
		if err != nil || len(lines) != 1 || json.Unmarshal([]byte(lines[0]), &p) != nil || p.State == nil ||
			p.State.Pending != w.state.Pending || p.Pages == nil || p.Pages.Experience == nil ||
			(p.Pages.SubscriptionAddFailed != nil) != event || (p.Pages.AddFailureDetail != nil) != detail {
			t.Fatal("incorrect delivery under packet pressure", err)
		}
		return len(lines[0]) + 1
	}
	w.state.Pending = strings.Repeat("x", jsonLimit-size(true, true))
	if size(true, true) != jsonLimit {
		t.Fatal("detail lost at exact limit")
	}
	w.state.Pending += "x"
	w.state.Pending += strings.Repeat("x", jsonLimit-size(true, false))
	if size(true, false) != jsonLimit {
		t.Fatal("recovery lost before detail")
	}
	w.state.Pending += "x"
	if size(false, false) >= jsonLimit {
		t.Fatal("recovery displaced the prompt")
	}
	w.state.Pending = ""
	recoveryResult(t, w, 0)
}
