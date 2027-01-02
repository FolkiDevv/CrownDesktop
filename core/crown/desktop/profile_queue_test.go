package desktop

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"ThroneCore/crown/subscription"
)

func TestProfileQueueBinding(t *testing.T) {
	ctx := t.Context()
	var calls atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "token=second-private" {
			t.Error("wrong plan fetched")
		}
		calls.Add(1)
		fmt.Fprint(out, libA)
	}))
	defer origin.Close()
	w := libraryFixture(t, filepath.Join(t.TempDir(), "copy.db"), "")
	w.source.library.options.AllowURL = func(raw string) bool { return strings.HasPrefix(raw, origin.URL+"/") }
	add := func(key string) {
		w.enqueue("crown://addsub?url="+url.QueryEscape(origin.URL+"/sub?token="+key)+"&name=secret-title", subscription.SourceLink)
	}
	add("first-private")
	first := w.question
	add("first-private#duplicate")
	add("second-private")
	add("third-private")
	w.enqueue("crown://unknown", subscription.SourceLink)
	if v := w.inboxView(); v == nil || v.Count != 3 || v.Question != first || first <= 0 || v.Rejected != "invalid" || w.state.Pending != "127.0.0.1" {
		t.Fatal("wrong preview", v)
	}
	for range 2 {
		w.sentList = 0 // a fresh pipe must receive the same prompt and no token
		frames, err := w.frames(profileProtocol)
		if err != nil || len(frames) != 1 || !strings.Contains(frames[0], `"question":1`) || strings.Contains(frames[0], "private") || strings.Contains(frames[0], "secret-title") || strings.Contains(frames[0], "token") {
			t.Fatal("invalid replay")
		}
	}
	for _, action := range []string{"confirm", "disconnect", "cancel", "connect"} {
		w.handle(ctx, command{Action: action})
	}
	w.answer(ctx, first+1, true)
	if w.question != first || w.cancel != nil || w.importDone != nil {
		t.Fatal("unbound or future answer")
	}
	w.answer(ctx, first, false)
	second := w.question
	w.answer(ctx, first, true)
	w.answer(ctx, first, false)
	if second != first+1 || w.question != second || w.importDone != nil || calls.Load() != 0 {
		t.Fatal("stale answer")
	}
	w.answer(ctx, second, true)
	w.answer(ctx, second, false)
	add("second-private")
	add("fourth-private")
	if w.pending != nil || w.inboxView().Count != 2 || w.importDone == nil {
		t.Fatal("queue while fetching")
	}
	importWait(t, w)
	w.presentNext()
	if calls.Load() != 1 || w.question != second+1 || w.state.Phase != "ready" || len(w.list.rows) != 1 {
		t.Fatal("binding, recovery or save")
	}
	w.answer(ctx, w.question, false)
	w.answer(ctx, w.question, false)
	if w.inboxView() != nil || w.state.Pending != "" {
		t.Fatal("drain")
	}
	add("first-private")
	if w.question != first+4 {
		t.Fatal("reused a question after draining")
	}
}

func TestProfileQueueBusy(t *testing.T) {
	w := libraryFixture(t, filepath.Join(t.TempDir(), "copy.db"), "")
	w.source.library.options.AllowURL = func(string) bool { return true }
	w.cancel = func() { t.Fatal("link interrupted connection") }
	for i := 0; i <= subscription.MaxPending; i++ {
		w.enqueue(fmt.Sprintf("crown://addsub?url=https://a.test/%d", i), subscription.SourceLink)
	}
	if v := w.inboxView(); v == nil || v.Count != subscription.MaxPending || v.Question != 0 || v.Rejected != "full" || w.pending != nil {
		t.Fatal("lost overflow or interrupted", v)
	}
	w.cancel = nil
	w.choiceDone = make(chan choiceResult)
	w.presentNext()
	if w.pending != nil {
		t.Fatal("question before save")
	}
	w.choiceDone = nil
	w.presentNext()
	for i := 0; i < subscription.MaxPending; i++ {
		if w.pending == nil || w.pending.URL != fmt.Sprintf("https://a.test/%d", i) || w.pending.Source != subscription.SourceLink {
			t.Fatal("queue order", i)
		}
		w.answer(t.Context(), w.question, false)
	}
	if w.inboxView() != nil || w.importDone != nil {
		t.Fatal("queue not drained")
	}
}

func TestProfileQueueWire(t *testing.T) {
	for _, action := range []string{"cancel", "confirm"} {
		wire := fmt.Sprintf(`{"id":2,"action":%q,"question":7}`, action)
		r, err := profileCommand(wire, 1, profileProtocol, true)
		if err != nil || r.question != 7 || r.Action != action || r.ID != 2 {
			t.Fatal("answer rejected", action)
		}
		if _, err := profileCommand(wire, 1, 2, false); err == nil {
			t.Fatal("changed v2")
		}
	}
	for _, bad := range []string{`"action":"confirm","question":0`, `"action":"cancel","question":-1`, `"action":"confirm","question":1,"question":2`, `"action":"confirm","question":7,"url":"x"`, `"action":"select","question":1`, `"action":"manual","question":2`, `"action":"confirm","question":null`} {
		if _, err := profileCommand(`{"id":2,`+bad+`}`, 1, profileProtocol, true); err == nil {
			t.Error("bad command", bad)
		}
	}
}
