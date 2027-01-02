package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/subscription"
)

// Exercise the actual updater and SQLite transactions. No listener, DNS,
// host registration, dispatcher or real peer. Fixtures never log a request.
type batchStub struct {
	calls atomic.Int32
	reply func(*http.Request, int) (int, string, string)
}

func (s *batchStub) dial(_ context.Context, _, _ string) (net.Conn, error) {
	c, p := net.Pipe()
	go func() {
		defer p.Close()
		p.SetDeadline(time.Now().Add(10 * time.Second))
		req, err := http.ReadRequest(bufio.NewReader(p))
		if err != nil {
			return
		}
		defer req.Body.Close()
		n := int(s.calls.Add(1))
		status, body, redirect := s.reply(req, n)
		if status == 0 {
			p.Read(make([]byte, 1))
			return
		}
		if redirect != "" {
			redirect = "Location: " + redirect + "\r\n"
		}
		fmt.Fprintf(p, "HTTP/1.1 %d Reply\r\n%sContent-Length: %d\r\nConnection: close\r\n\r\n%s", status, redirect, len(body), body)
	}()
	return c, nil
}

func batchFixture(t *testing.T, n int) (*profileWindow, *batchStub) {
	t.Helper()
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	t.Cleanup(w.stopImport)
	stub := &batchStub{reply: func(*http.Request, int) (int, string, string) { return 200, libA, "" }}
	opts := &w.source.library.options
	opts.Fetcher.DialContext = stub.dial
	opts.Fetcher.Timeout = 5 * time.Second
	// Seed committed, empty groups without issuing n separate import requests.
	tx, err := w.source.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var raw []byte
	var state subscription.State
	if tx.QueryRow("SELECT records FROM crown_records").Scan(&raw) != nil || json.Unmarshal(raw, &state) != nil {
		t.Fatal("read seed")
	}
	for i := 1; i <= n; i++ {
		id := state.NextID
		state.NextID++
		rawURL := fmt.Sprintf("http://127.0.0.1:18080/sub/%d?token=synthetic-secret", i)
		host, err := subscription.Preview(rawURL)
		if err != nil {
			t.Fatal("preview")
		}
		g := subscription.Group{ID: id, Name: fmt.Sprintf("Source %d", i), URL: rawURL, Host: host, UserAgent: fmt.Sprintf("Fixture/%d", i)}
		state.Groups = append(state.Groups, g)
		if _, err := tx.Exec("INSERT INTO groups(id,name,url,profiles_json) VALUES(?,?,?,'[]')", id, g.Name, g.URL); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec("INSERT INTO groups_order VALUES(?,(SELECT coalesce(max(display_order),-1)+1 FROM groups_order))", id); err != nil {
			t.Fatal(err)
		}
	}
	raw, err = json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("UPDATE crown_records SET records=?", raw); err != nil || tx.Commit() != nil {
		t.Fatal("commit seed")
	}
	w.scheduleRefresh(t.Context())
	if w.cardView().Batch.Total != n {
		t.Fatal("roster")
	}
	return w, stub
}

func sendBatch(t *testing.T, w *profileWindow, action, id, revision string) {
	t.Helper()
	line := fmt.Sprintf(`{"id":2,"action":"pages","value":{"card":{"action":%q,"id":%q,"revision":%q}}}`, action, id, revision)
	cmd, err := profileCommand(line, 1, profileProtocol, true)
	if err != nil {
		t.Fatal("command", err)
	}
	w.clientCommand(t.Context(), cmd)
}

func launchBatch(t *testing.T, w *profileWindow) *cardView {
	t.Helper()
	v := w.cardView()
	if v.Batch.Start == "" || v.Batch.Cancel != "" {
		t.Fatal("missing start", v.Batch.State)
	}
	sendBatch(t, w, "refresh_all", v.Batch.Start, v.Revision)
	if w.importDone == nil || w.cardView().Batch.State != "running" {
		t.Fatal("not running")
	}
	return v
}

func finishAll(t *testing.T, w *profileWindow) *batchView {
	t.Helper()
	limit := w.cardView().Batch.Total
	for i := 0; w.importDone != nil; i++ {
		if i >= limit {
			t.Fatal("unbounded batch")
		}
		importWait(t, w)
	}
	return w.cardView().Batch
}

func TestUpdateAllWire(t *testing.T) {
	for _, action := range []string{"refresh_all", "cancel_all"} {
		good := fmt.Sprintf(`{"id":2,"action":"pages","value":{"card":{"action":%q,"id":"0011aabbccddeeff","revision":"7"}}}`, action)
		for _, bad := range []string{
			strings.Replace(good, "0011", "FFFF", 1), strings.Replace(good, "0011", "", 1),
			strings.Replace(good, `"7"`, `"07"`, 1), strings.Replace(good, `"7"`, `7`, 1),
			strings.Replace(good, `"7"`, `"7","name":""`, 1), strings.Replace(good, `"7"`, `"7","url":"other"`, 1),
			strings.Replace(good, `"7"`, `"7","revision":"8"`, 1),
			strings.Replace(good, action, action+"x", 1),
		} {
			if _, err := profileCommand(bad, 1, profileProtocol, true); err == nil {
				t.Fatal("accepted invalid request")
			}
		}
		if _, err := profileCommand(good, 1, 2, false); err == nil {
			t.Fatal("wrong protocol")
		}
	}
}

func TestUpdateAllEligibility(t *testing.T) {
	w, s := batchFixture(t, 0)
	importText(t, w, libA)
	if v := w.cardView().Batch; v.State != "empty" || v.Total+v.Skipped != 0 || v.Start != "" {
		t.Fatal("personal source offered")
	}
	w, s = batchFixture(t, 3)
	old := w.cardView()
	first := w.browser.items[0].group
	if _, err := w.source.DB.Exec("UPDATE groups SET archive=1 WHERE id=?", first); err != nil {
		t.Fatal(err)
	}
	policy := w.source.library.options.AllowURL
	w.source.library.options.AllowURL = func(raw string) bool { return policy(raw) && !strings.Contains(raw, "/sub/2?") }
	w.scheduleRefresh(t.Context())
	sendBatch(t, w, "refresh_all", old.Batch.Start, old.Revision)
	if v := w.cardView().Batch; w.importDone != nil || v.Total != 1 || v.Skipped != 2 {
		t.Fatal("stale confirmation or bad exclusions")
	}
	s.reply = func(r *http.Request, _ int) (int, string, string) {
		if r.URL.Path != "/sub/3" || r.UserAgent() != "Fixture/3" || r.Header.Get("X-Hwid") != "" {
			t.Error("wrong group, identity or policy")
		}
		return 200, libA, ""
	}
	launchBatch(t, w)
	if v := finishAll(t, w); v.State != "updated" || v.Updated != 1 || v.Skipped != 2 || s.calls.Load() != 1 {
		t.Fatal("eligibility")
	}
	w.source.library.options.AllowURL = func(string) bool { return false }
	w.scheduleRefresh(t.Context())
	if v := w.cardView().Batch; v.State != "empty" || v.Skipped != 3 || v.Start != "" {
		t.Fatal("no eligible subscription")
	}
}

func TestUpdateAllPartialAndRetry(t *testing.T) {
	w, s := batchFixture(t, 3)
	launchBatch(t, w)
	if v := finishAll(t, w); v.Updated != 3 {
		t.Fatal("setup")
	}
	selected := w.list.view.Selection.Stored
	fail := w.browser.items[1].group
	s.reply = func(r *http.Request, _ int) (int, string, string) {
		if r.URL.Path == "/sub/2" {
			return 403, "synthetic-secret", ""
		}
		return 200, libA, ""
	}
	before := launchBatch(t, w)
	current := w.importDone
	sendBatch(t, w, "refresh_all", before.Batch.Start, before.Revision)
	w.browse(t.Context(), "sources", 0)
	if current != w.importDone || w.browser.open || w.refreshTimer(true) != nil {
		t.Fatal("concurrent update admitted")
	}
	v := finishAll(t, w)
	if v.State != "partial" || v.Updated != 2 || v.Failed != 1 || len(v.FailedIDs) != 1 || v.FailedIDs[0] != sourceCard(fail) ||
		v.Start == before.Batch.Start || v.Cancel != "" || s.calls.Load() != 6 || w.list.view.Selection.Stored != selected || len(w.list.ids) != 3 {
		t.Fatal("partial result or destructive update")
	}
	data, _ := json.Marshal(v)
	if bytes.Contains(data, []byte("synthetic-secret")) || bytes.Contains(data, []byte("127.0.0.1")) {
		t.Fatal("private detail in batch")
	}
	if w.browser.items[1].notice != "failed" {
		t.Fatal("missing individual failure")
	}
	sendBatch(t, w, "refresh", v.FailedIDs[0], w.cardView().Revision)
	if w.importDone == nil || w.browser.running != fail {
		t.Fatal("individual retry")
	}
	importWait(t, w)
	if s.calls.Load() != 7 || w.browser.running != 0 || w.sourceView().Notice != "failed" {
		t.Fatal("unexpected retry scope")
	}
}

func TestUpdateAllCancel(t *testing.T) {
	w, s := batchFixture(t, 3)
	entered := make(chan struct{})
	s.reply = func(_ *http.Request, n int) (int, string, string) {
		if n == 2 {
			close(entered)
			return 0, "", ""
		}
		return 200, libA, ""
	}
	original := launchBatch(t, w)
	importWait(t, w)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("second request")
	}
	v := w.cardView()
	sendBatch(t, w, "cancel_all", original.Batch.Start, v.Revision)
	sendBatch(t, w, "cancel_all", v.Batch.Cancel, original.Revision)
	if w.cardView().Batch.State != "running" {
		t.Fatal("stale cancel accepted")
	}
	sendBatch(t, w, "cancel_all", v.Batch.Cancel, v.Revision)
	if x := w.cardView().Batch; x.State != "stopping" || x.Cancel != "" || x.Start != "" {
		t.Fatal("stop state")
	}
	x := finishAll(t, w)
	if x.State != "cancelled" || x.Total != 3 || x.Updated != 1 || x.Failed != 0 || s.calls.Load() != 2 || len(w.list.ids) != 1 {
		t.Fatal("cancellation lost progress or fetched more")
	}
	sendBatch(t, w, "refresh_all", original.Batch.Start, w.cardView().Revision)
	if w.importDone != nil {
		t.Fatal("replayed offer")
	}
}

func TestUpdateAllIdentity(t *testing.T) {
	w, s := batchFixture(t, 2)
	l := w.source.library
	l.options.allowPlan = nil
	l.options.AllowURL = func(raw string) bool {
		return strings.HasPrefix(raw, "http://127.0.0.1:18080/") || strings.HasPrefix(raw, "http://other.invalid/")
	}
	l.options.Fetcher.AllowRedirect = func(from, to *url.URL) bool { return to.Host == "other.invalid" }
	l.peer = &telemetryPeerPolicy{} // evidence only, no launcher or active peer
	group := w.browser.items[0].group
	generation := w.list.generation
	l.identity = func(rev, id int64, raw string) http.Header {
		if id == group && rev == generation && strings.Contains(raw, "/sub/1?") {
			return http.Header{"X-Hwid": {"SYNTHETIC00001"}}
		}
		if id != group && rev == generation+1 && strings.Contains(raw, "/sub/2?") {
			return http.Header{"X-Hwid": {"SYNTHETIC00002"}}
		}
		t.Error("identity used outside its scope")
		return nil
	}
	s.reply = func(r *http.Request, n int) (int, string, string) {
		h := r.Header.Get("X-Hwid")
		switch n {
		case 1:
			if h != "SYNTHETIC00001" {
				t.Error("first binding")
			}
		case 2:
			if h != "SYNTHETIC00002" {
				t.Error("second binding")
			}
			return 302, "", "http://other.invalid/result"
		case 3:
			if h != "" || r.Referer() != "" {
				t.Error("identity leaked on redirect")
			}
		default:
			t.Error("extra request")
		}
		return 200, libA, ""
	}
	launchBatch(t, w)
	v := finishAll(t, w)
	a := w.list.requestIdentities[group]
	if v.State != "updated" || s.calls.Load() != 3 || len(w.list.requestIdentities) != 1 || a.request.HWID != "SYNTHETIC00001" || a.revision != generation+2 {
		t.Fatal("wrong committed identity")
	}
}

func TestUpdateAllLargeRoster(t *testing.T) {
	for _, n := range []int{64, 65} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			w, s := batchFixture(t, n)
			s.reply = func(r *http.Request, i int) (int, string, string) {
				if r.URL.Path != fmt.Sprintf("/sub/%d", i) {
					t.Error("wrong source order")
				}
				return 403, "", ""
			}
			launchBatch(t, w)
			v := finishAll(t, w)
			if v.State != "failed" || v.Total != n || v.Failed != n || v.Updated != 0 || len(v.FailedIDs) != n || int(s.calls.Load()) != n || v.Start == "" {
				t.Fatal("truncated roster or inaccurate count")
			}
		})
	}
}

func TestUpdateAllStale(t *testing.T) {
	for _, name := range []string{"revision", "same-revision records", "archive", "delete", "rollback", "in-flight archive", "in-flight records"} {
		t.Run(name, func(t *testing.T) {
			w, s := batchFixture(t, 2)
			id := w.browser.items[0].group
			rev := w.list.generation
			change := func() {
				var err error
				switch name {
				case "revision":
					_, err = w.source.DB.Exec("UPDATE crown_library SET revision=revision+1")
				case "same-revision records", "in-flight records":
					_, err = w.source.DB.Exec("UPDATE crown_records SET records=CAST(records||' ' AS BLOB)")
				case "archive", "in-flight archive":
					_, err = w.source.DB.Exec("UPDATE groups SET archive=1 WHERE id=?", id)
				case "delete":
					_, err = w.source.DB.Exec("DELETE FROM groups_order WHERE group_id=?", id)
					if err == nil {
						_, err = w.source.DB.Exec("DELETE FROM groups WHERE id=?", id)
					}
				case "rollback":
					_, err = w.source.DB.Exec("CREATE TRIGGER stop_batch BEFORE UPDATE ON crown_records BEGIN SELECT RAISE(ABORT,'rollback'); END")
				}
				if err != nil {
					t.Error("fixture", err)
				}
			}
			var calls int32
			if strings.HasPrefix(name, "in-flight") {
				calls = 1
				s.reply = func(*http.Request, int) (int, string, string) { change(); return 403, "", "" }
			} else {
				change()
				if name == "rollback" {
					calls = 1
				}
			}
			launchBatch(t, w)
			v := finishAll(t, w)
			if v.State != "interrupted" || v.Updated+v.Failed != 0 || v.Start != "" || s.calls.Load() != calls || w.list.generation != rev {
				t.Fatal("stale or rolled back batch continued", v.State, s.calls.Load())
			}
		})
	}
}

func TestUpdateAllBlockedAndLateCancel(t *testing.T) {
	w, s := batchFixture(t, 2)
	old := w.cardView()
	w.choiceDone = make(chan choiceResult)
	sendBatch(t, w, "refresh_all", old.Batch.Start, old.Revision)
	if w.importDone != nil || w.cardView().Batch.State != "busy" {
		t.Fatal("accepted during choice")
	}
	w.choiceDone = nil
	sendBatch(t, w, "refresh_all", old.Batch.Start, old.Revision)
	if w.importDone != nil {
		t.Fatal("offer survived busy state")
	}
	w.enqueue(libA, subscription.SourceText)
	if w.pending == nil || w.cardView().Batch.Start != "" {
		t.Fatal("prompt bypassed")
	}
	w.answer(t.Context(), w.question, false)
	launchBatch(t, w)
	v := w.cardView()
	result := <-w.importDone
	sendBatch(t, w, "cancel_all", v.Batch.Cancel, v.Revision)
	w.finishImport(t.Context(), result)
	x := w.cardView().Batch
	if w.importDone != nil || x.State != "cancelled" || x.Updated != 1 || s.calls.Load() != 1 || w.list.requestIdentities != nil {
		t.Fatal("late cancel lost a commit or began the next request")
	}
}

func TestUpdateAllHeader(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(fmt.Sprint(running), func(t *testing.T) {
			w, s := batchFixture(t, 1)
			w.state.Revision = 100
			w.preferences.current.Language = "ru"
			w.state.Server = strings.Repeat("Ж", maxNameSize/2)
			w.state.Group = strings.Repeat("Я", maxNameSize/2)
			w.state.Error = "Не удалось обновить подписку. Список серверов сохранён."
			// Use real owner serialization with a synthetic many-failure summary.
			b := &w.batch
			v := &b.view
			*v = batchView{State: "partial", Total: 900, Updated: 100, Failed: 500, Skipped: 11, Start: batchHandle()}
			if running {
				b.confirmed = b.roster
				v.State, v.Start, v.Cancel = "running", "", batchHandle()
				w.importDone = make(chan importResult)
				defer func() { w.importDone = nil }()
				w.state.Phase = "importing"
			}
			setIDs := func(n int) {
				v.Failed = n
				if !running {
					v.Updated = v.Total - n
				}
				v.FailedIDs = make([]string, n)
				for i := range v.FailedIDs {
					v.FailedIDs[i] = sourceCard(int64(i + 1))
				}
			}
			frame := func(want int) int {
				t.Helper()
				before := w.state.Revision
				rev := w.cardView().Revision
				lines, err := w.frames(profileProtocol)
				if err != nil || len(lines) != 1 || w.state.Revision != before+1 {
					t.Fatal("header failure or duplicate stream advance", err)
				}
				var packet profilePacket
				if json.Unmarshal([]byte(lines[0]), &packet) != nil || packet.Pages == nil || packet.Pages.Cards == nil || packet.Pages.Cards.Batch == nil || packet.Revision != before+1 || packet.Pages.Cards.Revision != rev {
					t.Fatal("missing card revision")
				}
				got := packet.Pages.Cards.Batch
				if got.State != v.State || got.Start != v.Start || got.Cancel != v.Cancel || got.Total != v.Total || got.Skipped != v.Skipped || got.Failed != v.Failed || got.Updated != v.Updated || len(got.FailedIDs) != want || len(v.FailedIDs) != v.Failed || s.calls.Load() != 0 {
					t.Fatal("lossy or repeated fallback", got.State, len(got.FailedIDs), want)
				}
				return len(lines[0]) + 1
			}
			setIDs(500)
			size := frame(500)
			n := 500 + (jsonLimit-size)/19
			setIDs(n)
			pad := jsonLimit - frame(n)
			if pad < 0 || pad > 19 {
				t.Fatal("invalid header size", pad)
			}
			w.state.Error += strings.Repeat("!", pad)
			if frame(n) != jsonLimit {
				t.Fatal("newline not included")
			}
			w.state.Error += "!"
			if frame(0) >= jsonLimit {
				t.Fatal("hints still on wire")
			}
			w.state.Error = strings.TrimSuffix(w.state.Error, "!")
			if frame(n) != jsonLimit {
				t.Fatal("fallback consumed the offer")
			}
		})
	}
}

func TestUpdateAllUnrepresentableHeader(t *testing.T) {
	w, _ := batchFixture(t, 0)
	w.state.Error = strings.Repeat("Я", jsonLimit)
	if _, err := w.frames(profileProtocol); err != errProfileList {
		t.Fatal("oversized mandatory state accepted")
	}
}

func TestUpdateAllPolicyBoundaries(t *testing.T) {
	for _, policy := range []string{"proxy-required", "stand", "redirect-denied", "invalid-identity"} {
		t.Run(policy, func(t *testing.T) {
			w, s := batchFixture(t, 1)
			l := w.source.library
			l.peer = &telemetryPeerPolicy{}
			l.identity = func(int64, int64, string) http.Header {
				if policy == "stand" {
					t.Error("identity consulted in stand")
				}
				if policy == "invalid-identity" {
					return http.Header{"X-Hwid": {"duplicated", "synthetic"}}
				}
				return nil
			}
			if policy != "stand" {
				l.options.allowPlan = nil
			}
			l.options.Fetcher.RequireProxy = policy == "proxy-required"
			s.reply = func(r *http.Request, i int) (int, string, string) {
				if i != 1 || r.Header.Get("X-Hwid") != "" {
					t.Error("extra hop or unapproved header")
				}
				if policy == "redirect-denied" {
					return 302, "", "http://other.invalid/new"
				}
				return 200, libA, ""
			}
			launchBatch(t, w)
			v := finishAll(t, w)
			want, calls := "updated", int32(1)
			switch policy {
			case "proxy-required":
				want, calls = "failed", 0
			case "redirect-denied":
				want = "failed"
			}
			if v.State != want || s.calls.Load() != calls || len(w.list.requestIdentities) != 0 {
				t.Fatal("request policy changed", v.State, s.calls.Load())
			}
		})
	}
}

func TestUpdateAllFlagsFallback(t *testing.T) {
	w, s := batchFixture(t, 1)
	w.state.Servers = sampleRows(profileMaxRows)
	w.sentRows = w.state.Servers
	w.sentList, w.state.Revision = 9, 10
	w.sentLocked = true // permission change would normally send flags alone
	w.state.Error = strings.Repeat("Б", 2600)
	before := w.cardView()
	lines, err := w.frames(profileProtocol)
	if err != nil || len(lines) < 2 || w.state.Revision != 11 {
		t.Fatal("expected one full stream fallback", err, len(lines), w.state.Revision)
	}
	for _, line := range lines {
		if len(line)+1 > jsonLimit {
			t.Fatal("oversized fallback")
		}
	}
	var packet profilePacket
	if json.Unmarshal([]byte(lines[len(lines)-1]), &packet) != nil || packet.Pages == nil || packet.Pages.Cards == nil || packet.Pages.Cards.Batch == nil || packet.Revision != 11 || packet.List != 11 || packet.Pages.Cards.Revision != before.Revision || packet.Pages.Cards.Batch.Start != before.Batch.Start || s.calls.Load() != 0 {
		t.Fatal("offer, list or revision changed on fallback")
	}
}
