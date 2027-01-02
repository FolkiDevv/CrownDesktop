package desktop

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/subscription"
)

// Exercise three owners of one private SQLite library. The second import
// uses the identical URL and even contains one identical server.
func TestProviderReaddSameURL(t *testing.T) {
	const (
		oldLink = "ss://aes-128-gcm:retired-password@old.example.test:8388#Old"
		shared  = "socks://west.example.test:1081#West"
		newLink = "socks://north.example.test:1083#North"
		headers = "Profile-Title: Retired\r\nAnnounce: retired-announcement\r\n" +
			"Profile-Update-Interval: 3\r\nSubscription-Userinfo: upload=1; download=2; total=10737418240\r\n"
	)
	ctx := t.Context()
	dir := sqliteFixtureDir(t, "copy")
	// batchStub and intervalReply below both use net.Pipe exclusively.
	readd := &batchStub{reply: func(r *http.Request, n int) (int, string, string) {
		if n != 1 || r.Method != http.MethodGet || "http://"+r.Host+r.RequestURI != parameterURL ||
			r.UserAgent() != subscription.DefaultUserAgent || r.Header.Values("X-Hwid") != nil {
			t.Error("unexpected request or inherited provider settings")
			return 403, "", ""
		}
		return 200, shared + "\n" + newLink, ""
	}}
	open := func() *profileWindow {
		t.Helper()
		// clientFixture opens freshSource through repairFixture, including
		// the ordinary database load on both subsequent calls.
		w := clientFixture(t, dir)
		t.Cleanup(w.stopImport)
		w.source.library.options.AllowURL = func(raw string) bool { return raw == parameterURL }
		w.source.library.options.Fetcher.DialContext = readd.dial
		return w
	}
	w := open()
	restart := func() {
		t.Helper()
		before := providerSnapshot(t, w)
		w.closeClient()
		w.runner, w.telemetry = nil, nil
		if w.source.DB.Close() != nil {
			t.Fatal("close library")
		}
		w = open()
		if providerSnapshot(t, w) != before || w.browser.removal != nil {
			t.Fatal("reopen changed the library or revived a pending removal")
		}
	}

	first := intervalReply(&w.source.library.options.Fetcher, 200, headers, oldLink+"\n"+shared)
	importText(t, w, parameterURL)
	importText(t, w, libB)
	managedPick(t, w, available, "NL")
	w.scheduleRefresh(ctx)
	w.browse(ctx, "sources", 0)
	providerSend(t, w, "save_source_parameters", parameterEdit{parameterToken(t, w), "set", "Retired/1", 6})
	parameterFinish(t, w, true)
	cards := providerPages(t, w).Cards
	if cards == nil || cards.Source == "" {
		t.Fatal("missing original provider")
	}
	providerSend(t, w, "card", cardChange{Action: "rename", ID: cards.Source, Revision: cards.Revision, Name: "Old alias"})
	rename := protectionReceive(t, w.choiceDone)
	w.finishChoice(rename)
	w.scheduleRefresh(ctx)
	before := parameterPair(t, w)
	old, personal := before.Groups[0], before.Groups[1]
	if rename.err != nil || first.Load() != 1 || old.URL != parameterURL || old.Name != "Retired" ||
		old.UserAgent != "Retired/1" || old.IntervalHours != 6 || old.Info.IntervalHours != 3 ||
		old.Info.Announce != "retired-announcement" || !old.Info.HasQuota || len(old.Records) != 2 ||
		old.Records[0].Raw != oldLink || old.Records[1].Raw != shared || w.list.groups[old.ID] != "Old alias" ||
		!personal.Own || len(personal.Records) != 1 || personal.Records[0].Raw != libB {
		t.Fatal("incomplete original subscription or personal entry")
	}
	selected := routing.ServerChoice(personal.Records[0].ID)
	checkPersonal := func() {
		t.Helper()
		c := w.list.view.Selection
		if c.Stored != selected || c.Effective != selected || c.Lost != "" || w.list.label != "NL" ||
			len(w.list.view.Servers.Own) != 1 || w.list.view.Servers.Own[0].ID != selected.Server ||
			w.state.Phase != "ready" || w.list.port == 0 || w.cancel != nil || w.peer != nil || w.stand != nil {
			t.Fatal("personal choice or disconnected owner changed")
		}
	}
	checkPersonal()
	token := providerAsk(t, w)
	providerSend(t, w, "confirm_remove_source", token)
	r := protectionReceive(t, w.choiceDone)
	if r.err != nil || r.removed == nil || r.removed.group != old.ID || !r.sourcesChanged {
		t.Fatal("confirmed removal did not commit")
	}
	w.finishChoice(r)
	w.scheduleAfterCommit(ctx, r.removed)

	// Inspect live logical records and projections, not deleted SQLite pages.
	checkGone := func() {
		t.Helper()
		checkPersonal()
		var absent bool
		if w.source.DB.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM groups WHERE id=?)
 AND NOT EXISTS(SELECT 1 FROM groups_order WHERE group_id=?)
 AND NOT EXISTS(SELECT 1 FROM profiles WHERE gid=? OR id IN (?,?))
 AND NOT EXISTS(SELECT 1 FROM crown_card_names WHERE handle=?)
 AND NOT EXISTS(SELECT 1 FROM profiles WHERE instr(outbound_json,'retired-password')>0)
 AND NOT EXISTS(SELECT 1 FROM crown_records WHERE instr(CAST(records AS TEXT),'retired-')>0)`,
			old.ID, old.ID, old.ID, old.Records[0].ID, old.Records[1].ID, sourceCard(old.ID)).Scan(&absent) != nil || !absent {
			t.Fatal("retained old provider rows, alias or credentials")
		}
	}
	checkGone()
	restart()
	checkGone()
	remaining := ownerState(t, w)
	if len(w.browser.items) != 0 || len(w.list.view.Servers.Subscriptions) != 0 || len(w.list.view.Servers.Unavailable) != 0 ||
		remaining.NextID != before.NextID || !reflect.DeepEqual(remaining.Groups[0], personal) {
		t.Fatal("deletion changed the allocator or surviving group")
	}
	w.handle(ctx, command{Action: "import", URL: parameterURL})
	if w.pending == nil || w.question <= 0 || w.importDone != nil || readd.calls.Load() != 0 {
		t.Fatal("reimport skipped explicit confirmation")
	}
	w.answer(ctx, w.question, true)
	importWait(t, w)
	checkNew := func() {
		t.Helper()
		checkGone()
		state := parameterPair(t, w)
		g := state.Groups[1]
		if first.Load() != 1 || readd.calls.Load() != 1 || !reflect.DeepEqual(state.Groups[0], personal) ||
			g.ID < before.NextID || g.URL != old.URL || g.Name != g.Host || g.UserAgent != "" || g.IntervalHours != 0 ||
			g.Info != (subscription.Info{}) || g.Notice != "" || g.Failure != "" || len(g.Records) != 2 ||
			g.Records[0].Raw != shared || g.Records[1].Raw != newLink || g.Records[0].ID < before.NextID ||
			g.Records[1].ID < before.NextID || g.Records[0].ID == g.Records[1].ID ||
			len(w.browser.items) != 1 || w.browser.items[0].group != g.ID || w.browser.items[0].hasQuota ||
			len(w.list.view.Servers.Subscriptions) != 2 || len(w.list.view.Servers.Unavailable) != 0 {
			t.Fatal("reimport reused provider state or identifiers")
		}
		for i, server := range w.list.view.Servers.Subscriptions {
			if server.Group != g.ID || server.ID != g.Records[i].ID {
				t.Fatal("replacement catalog disagrees with stored provider")
			}
		}
		w.browse(ctx, "sources", 0)
		p := providerPages(t, w)
		if p.Cards == nil || p.Cards.Source == "" || p.Cards.Label == "Old alias" || p.Parameters == nil ||
			p.Parameters.Custom || p.Parameters.Hours != 0 || p.Parameters.Provider != 0 {
			t.Fatal("stale provider card or overrides")
		}
		for _, line := range mustParameterFrames(t, w) {
			for _, secret := range []string{"?test=private", "retired-", "Retired/1", "Old alias", "old.example.test", "ss://", "socks://"} {
				if strings.Contains(line, secret) {
					t.Fatal("private provider data in renderer packet")
				}
			}
		}
		current := providerAsk(t, w)
		snapshot := providerSnapshot(t, w)
		providerSend(t, w, "confirm_remove_source", token)
		if current == token || w.choiceDone != nil || providerPages(t, w).RemoveSourceToken != current || providerSnapshot(t, w) != snapshot {
			t.Fatal("stale approval affected the replacement")
		}
		providerSend(t, w, "cancel_remove_source", current)
	}
	checkNew()
	restart()
	checkNew()
}
