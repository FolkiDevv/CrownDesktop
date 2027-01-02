package desktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/subscription"
)

func TestSourcesBoundRefreshAndFailures(t *testing.T) {
	ctx := t.Context()
	var first, second atomic.Int32
	blocked := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/first" {
			first.Add(1)
			fmt.Fprintln(out, libA)
			return
		}
		switch second.Add(1) {
		case 1:
			out.Header().Set("subscription-userinfo", "upload=2; download=4; total=100; expire=1900000000")
			out.Header().Set("profile-web-page-url", "https://sensitive.example/")
			fmt.Fprintln(out, libB)
		case 2:
			out.WriteHeader(http.StatusForbidden)
		case 3:
			close(blocked)
			<-r.Context().Done()
		case 4:
			fmt.Fprintln(out, strings.Replace(libB, "NL", "NL-new", 1))
		default:
			t.Error("unexpected provider request")
		}
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "state.db")
	w := libraryFixture(t, file, "")
	w.source.library.options.AllowURL = func(s string) bool { return strings.HasPrefix(s, server.URL+"/") }
	w.source.library.options.RefreshInterval = 0
	w.state.Visible = true
	w.scheduleRefresh(ctx)
	w.browse(ctx, "sources", 0)
	if v := w.sourceView(); v == nil || v.Count != 0 || v.Action != "none" {
		t.Fatal("empty page")
	}
	importText(t, w, server.URL+"/first?key=private-value")
	importText(t, w, server.URL+"/second?token=private-value")
	importText(t, w, strings.Replace(libA, "one.example", "own.example", 1))
	a := w.sourceView()
	if a == nil || a.Count != 2 || a.Position != 1 || a.Action != "refresh" || w.refresh != nil {
		t.Fatal("group count or automatic request")
	}
	w.browse(ctx, "nextsource", a.ID)
	b := w.sourceView()
	if b == nil || b.Position != 2 || b.ID == a.ID || b.Host != "127.0.0.1" || b.Expires != "2030-03-17 17:46" || b.Used == nil || *b.Used != 6 || b.Total != 100 || b.Records != 1 || b.Updated == "" {
		t.Fatalf("group projection %+v", b)
	}
	lines, err := w.frames(profileProtocol)
	if err != nil || !strings.Contains(lines[len(lines)-1], `"source":`) {
		t.Fatal("atomic status missing")
	}
	for i, line := range lines {
		if strings.Contains(line, "private-value") || strings.Contains(line, "sensitive.example") || strings.Contains(line, "/second") || i < len(lines)-1 && strings.Contains(line, `"source":`) {
			t.Fatal("unexpected data in frame")
		}
	}
	w.browse(ctx, "refreshsource", a.ID)
	if w.importDone != nil {
		t.Fatal("stale click fetched another subscription")
	}
	w.cancel = func() {}
	w.browse(ctx, "refreshsource", b.ID)
	if w.importDone != nil || w.sourceView().Action != "blocked" {
		t.Fatal("manual request while connected")
	}
	w.cancel = nil
	before := w.list.rows[1].ID
	selection := w.list.label
	w.browse(ctx, "refreshsource", w.sourceView().ID)
	w.browse(ctx, "refreshsource", b.ID)
	importWait(t, w)
	failed := w.sourceView()
	if failed.Notice != "failed" || w.list.rows[1].ID != before || w.list.label != selection || first.Load() != 1 || second.Load() != 2 {
		t.Fatal("403 lost working data")
	}
	w.browse(ctx, "refreshsource", failed.ID)
	defer w.stopImport()
	select {
	case <-blocked:
	case <-time.After(4 * time.Second):
		t.Fatal("manual retry did not start")
	}
	progress := w.sourceView()
	w.browse(ctx, "cancelrefresh", failed.ID)
	w.browse(ctx, "prevsource", progress.ID)
	if w.sourceView().Action != "running" || w.sourceView().Position != 2 {
		t.Fatal("unrelated control affected request")
	}
	w.browse(ctx, "cancelrefresh", progress.ID)
	if w.sourceView().Action != "stopping" {
		t.Fatal("no cancellation")
	}
	importWait(t, w)
	if w.sourceView().Notice != "cancelled" || w.list.rows[1].ID != before || w.list.label != selection {
		t.Fatal("cancel lost data")
	}
	w.browse(ctx, "refreshsource", w.sourceView().ID)
	importWait(t, w)
	if w.sourceView().Notice != "updated" || w.list.rows[1].Name != "NL-new" || w.list.rows[1].ID != before || w.list.label != selection || second.Load() != 4 || first.Load() != 1 {
		t.Fatal("retry or retained selection")
	}
	w.browse(ctx, "closesources", w.sourceView().ID)
	if w.sourceView() != nil {
		t.Fatal("close")
	}
	reopened := libraryFixture(t, file, "")
	reopened.state.Visible = true
	reopened.scheduleRefresh(ctx)
	reopened.browse(ctx, "sources", 0)
	reopened.browse(ctx, "nextsource", reopened.sourceView().ID)
	if reopened.sourceView().Updated == "" || reopened.sourceView().Notice != "" || reopened.list.rows[1].ID != before || reopened.list.rows[1].Name != "NL-new" || reopened.list.label != selection {
		t.Fatal("data after reopen")
	}
}

func TestSourcesWire(t *testing.T) {
	for _, name := range []string{"prevsource", "nextsource", "closesources", "refreshsource", "cancelrefresh"} {
		wire := `{"id":2,"action":"` + name + `","question":6}`
		if r, e := profileCommand(wire, 1, profileProtocol, true); e != nil || r.question != 6 {
			t.Fatal(name)
		}
		for _, wrong := range []string{strings.Replace(wire, `,"question":6`, "", 1), strings.Replace(wire, "6", "0", 1), strings.Replace(wire, "6", `6,"url":"secret"`, 1), strings.Replace(wire, "6", `6,"question":9`, 1)} {
			if _, e := profileCommand(wrong, 1, profileProtocol, true); e == nil {
				t.Fatal("bad request accepted", name)
			}
		}
		if _, e := profileCommand(wire, 1, 2, false); e == nil {
			t.Fatal("legacy stream accepted new action")
		}
	}
}

func TestSourcesPrivacyAndInvalidation(t *testing.T) {
	w := libraryFixture(t, filepath.Join(t.TempDir(), "b.db"), "")
	w.state.Visible = true
	w.browser.replace([]subscription.Group{{ID: 7, URL: "https://redacted.example?token=hidden", Host: "redacted.example", Notice: "hidden", Info: subscription.Info{Upload: 1<<63 - 1, Download: 1<<63 - 1, HasQuota: true, Title: "hidden", Announce: "hidden"}}})
	w.browse(t.Context(), "sources", 0)
	v := w.sourceView()
	if v == nil || v.Notice != "failed" || *v.Used != ^uint64(0)-1 {
		t.Fatal("overflow or untrusted notice")
	}
	w.state.Visible = false
	if w.sourceView() != nil {
		t.Fatal("hidden page exposed")
	}
	w.state.Visible = true
	w.browse(t.Context(), "refreshsource", v.ID)
	if w.importDone != nil || w.sourceView().ID == v.ID {
		t.Fatal("old offer after hide")
	}
	w.pending = &subscription.Plan{}
	if w.sourceView() != nil {
		t.Fatal("confirmation must take priority")
	}
	w.pending = nil
	w.browser.close()
	w.browse(context.Background(), "cancelrefresh", v.ID)
	if w.sourceView() != nil {
		t.Fatal("old renderer reopened panel")
	}
}

func TestSourcesCacheReplacement(t *testing.T) {
	w := profileWindow{source: ProfileSource{library: &profileLibrary{}}}
	w.state.Visible = true
	w.browser.open = true
	host := strings.Repeat("longname.", 12) + "test"
	groups := []subscription.Group{{ID: 1, Host: host, Info: subscription.Info{HasQuota: true, Upload: 32}}, {ID: 2, Host: "provider.test"}}
	w.browser.replace(groups)
	first := w.sourceView()
	if first.Host != host || first.Action != "refresh" || first.Used == nil || *first.Used != 32 {
		t.Fatal("long host or quota lost")
	}
	w.browse(t.Context(), "nextsource", first.ID)
	second := w.sourceView()
	old := w.browser.items
	w.browser.replace(groups[1:])
	if old[1] != (sourceSummary{}) {
		t.Fatal("removed group retained")
	}
	v := w.sourceView()
	if v.ID == second.ID || v.Position != 1 || v.Host != "provider.test" || v.Used != nil || first.Host != host || *first.Used != 32 {
		t.Fatal("replaced data aliased an old page")
	}
	w.browse(t.Context(), "refreshsource", second.ID)
	if w.importDone != nil {
		t.Fatal("replayed replaced offer")
	}
	for _, host := range []string{"[::1%bad zone]", "a@b", "a/b", "a?token", "bad#fragment", string([]byte{0xff}), strings.Repeat("a", 256)} {
		if sourceHost(host) != "" {
			t.Fatal("unsafe display host")
		}
	}
}

func TestSourcesUTCWireBounds(t *testing.T) {
	var info subscription.Info
	if !subscription.ParseUserInfo("expire=253402300800", &info) || info.Expire != 253402300800 {
		t.Fatal("expiry not parsed")
	}
	edge := time.Unix(info.Expire, 0)
	west := time.FixedZone("W", -5*3600)
	east := time.FixedZone("E", 5*3600)
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{edge.In(west), ""},
		{edge.Add(-time.Second).In(east), "9999-12-31 23:59"},
		{time.Date(1, 1, 1, 1, 0, 0, 0, east), ""},
		{time.Time{}, ""},
	} {
		if s := sourceTime(tc.at); s != tc.want {
			t.Errorf("%v returned %q want %q", tc.at, s, tc.want)
		}
	}
}
