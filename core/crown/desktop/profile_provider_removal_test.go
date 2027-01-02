package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/desktop/game"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
)

func providerOwner(t *testing.T, personal bool) *withdrawalOwner {
	t.Helper()
	x := withdrawalFixture(t, personal)
	x.runner = game.New(t.TempDir()) // no inputs or renderer
	x.browse(t.Context(), "sources", 0)
	return x
}

func providerPages(t *testing.T, w *profileWindow) *pagesView {
	t.Helper()
	lines, err := w.frames(profileProtocol)
	if err != nil || len(lines) == 0 {
		t.Fatal("no owner frame", err)
	}
	var header struct {
		Source *sourceView
		Pages  *pagesView
	}
	line := lines[len(lines)-1]
	if json.Unmarshal([]byte(line), &header) != nil || header.Source == nil || header.Pages == nil ||
		header.Source.ID != header.Pages.SourceID || strings.Contains(line, ownerURL) || strings.Contains(line, ownerFirst) {
		t.Fatal("bad projection")
	}
	return header.Pages
}
func providerWire(body string) (profileRequest, error) {
	return profileCommand(`{"id":2,"action":"pages","value":{`+body+`}}`, 1, profileProtocol, true)
}
func providerSend(t *testing.T, w *profileWindow, action string, arg any) {
	t.Helper()
	raw, err := json.Marshal(arg)
	if err != nil {
		t.Fatal(err)
	}
	c, err := providerWire(fmt.Sprintf("%q:%s", action, raw))
	if err != nil {
		t.Fatal("wire rejected", action, err)
	}
	w.clientCommand(t.Context(), c)
}

func providerAsk(t *testing.T, w *profileWindow) string {
	t.Helper()
	before := providerPages(t, w)
	if !before.CanRemoveSource || before.RemoveSourceToken != "" || before.SourceID <= 0 {
		t.Fatal("ineligible")
	}
	providerSend(t, w, "request_remove_source", before.SourceID)
	after := providerPages(t, w)
	if !after.CanRemoveSource || len(after.RemoveSourceToken) != 32 || before.SourceID != after.SourceID || w.choiceDone != nil {
		t.Fatal("unstable prompt")
	}
	if again := providerPages(t, w); again.SourceID != after.SourceID || again.RemoveSourceToken != after.RemoveSourceToken {
		t.Fatal("offer changed on projection")
	}
	return after.RemoveSourceToken
}
func providerSnapshot(t *testing.T, w *profileWindow) string {
	t.Helper()
	var raw string
	if err := w.source.DB.QueryRow(`SELECT json_array(revision,hex(prefs),hex(records),
 (SELECT json_group_array(json_array(id,name,url,archive,profiles_json,route_id)) FROM groups),
 (SELECT json_group_array(json_array(group_id,display_order)) FROM groups_order),
 (SELECT json_group_array(json_array(id,gid,name,type,outbound_json,test_country)) FROM profiles))
 FROM crown_records JOIN crown_library USING(id)`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}
func TestProviderRemovalWire(t *testing.T) {
	for _, bad := range []string{
		`"request_remove_source":0`, `"request_remove_source":-1`, `"request_remove_source":"1"`, `"request_remove_source":1.5`, `"request_remove_source":null`,
		`"confirm_remove_source":1`, `"confirm_remove_source":""`, `"confirm_remove_source":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"`,
		`"cancel_remove_source":null`, `"confirm_remove_source":"abcdef"`, `"request_remove_source":3,"request_remove_source":3`,
		`"request_remove_source":3,"disable_source":3`, `"remove_source":1`, `"confirm_remove_source":{"id":1}`,
	} {
		if _, err := providerWire(bad); err == nil {
			t.Error("accepted", bad)
		}
	}
	if _, err := profileCommand(`{"id":2,"action":"pages","value":{"request_remove_source":1}}`, 1, protocolVersion, false); err == nil {
		t.Fatal("legacy accepted")
	}
}

func TestProviderRemovalLastEligible(t *testing.T) {
	x := providerOwner(t, true)
	w := x.profileWindow
	prior := w.list
	before := providerSnapshot(t, w)
	w.source.library.options.RefreshInterval = time.Hour
	w.scheduleRefresh(t.Context())
	if w.refresh == nil || w.due != 1 || prior.view.Selection.Stored.Server == 0 {
		t.Fatal("initial selection or refresh")
	}
	token := providerAsk(t, w)
	if providerSnapshot(t, w) != before {
		t.Fatal("prompt changed repository")
	}
	providerSend(t, w, "confirm_remove_source", token)
	x.finish()
	if w.list.generation != prior.generation+1 || w.list.view.Selection.Stored != routing.AutoChoice() || len(w.list.view.Servers.Subscriptions) != 0 ||
		!reflect.DeepEqual(prior.view.Servers.Own, w.list.view.Servers.Own) || len(w.browser.items) != 0 || w.due != 0 || w.refresh != nil || len(w.batch.roster.ids) != 0 ||
		w.cards.removal.token != "" || len(w.cards.links) != 0 || w.peer.ctx.Err() != nil || w.peer.revision != w.list.generation || len(w.peer.members) != 0 || len(w.list.requestIdentities) != 0 || w.telemetry.View().Mode != "blocked" {
		t.Fatal("commit or withdrawal lost")
	}
	var count int
	if w.source.DB.QueryRow("SELECT (SELECT count(*) FROM profiles WHERE gid=1)+(SELECT count(*) FROM groups_order WHERE group_id=1)+(SELECT count(*) FROM groups WHERE id=1)").Scan(&count) != nil || count != 0 {
		t.Fatal("dangling rows")
	}
	next, err := w.source.load(t.Context(), nil)
	if err != nil || next.generation != w.list.generation || !reflect.DeepEqual(next.view, w.list.view) || len(next.requestIdentities) > 0 {
		t.Fatal("reload", err)
	}
	providerSend(t, w, "confirm_remove_source", token)
	if w.choiceDone != nil {
		t.Fatal("replay")
	}
}

func TestProviderRemovalLastTab(t *testing.T) {
	x := providerOwner(t, false)
	w := x.profileWindow
	p := providerPages(t, w)
	providerSend(t, w, "request_remove_source", p.SourceID)
	if p.CanRemoveSource || w.browser.removal != nil || w.choiceDone != nil {
		t.Fatal("last tab offered")
	}
	// Even a corrupted presentation count cannot defeat the transaction guard.
	w.cards.builtinOwn = 99
	token := providerAsk(t, w)
	before := providerSnapshot(t, w)
	providerSend(t, w, "confirm_remove_source", token)
	res := protectionReceive(t, w.choiceDone)
	w.finishChoice(res)
	if res.err == nil || res.removed != nil || providerSnapshot(t, w) != before || w.peer.ctx.Err() != nil || len(w.peer.members) != 1 {
		t.Fatal("deleted last tab")
	}
}

func TestProviderRemovalPrompt(t *testing.T) {
	for _, kind := range []string{"cancel", "wrong", "stale", "revision", "lost", "rotated", "expired", "hide", "disabled", "archive", "connection", "worker", "editing", "repair", "restore", "startup", "batch", "queue", "roster", "closed"} {
		t.Run(kind, func(t *testing.T) {
			x := providerOwner(t, true)
			w := x.profileWindow
			token := providerAsk(t, w)
			before := providerSnapshot(t, w)
			switch kind {
			case "cancel":
				providerSend(t, w, "cancel_remove_source", token)
				if providerAsk(t, w) == token {
					t.Fatal("reused token")
				}
			case "wrong":
				token = strings.Repeat("a", 32)
			case "stale":
				w.browse(t.Context(), "closesources", w.browser.offer.ID)
				w.browse(t.Context(), "sources", 0)
				providerPages(t, w)
			case "revision":
				w.list.generation++
				providerPages(t, w)
			case "lost":
				w.browser.offer = nil
			case "rotated":
				w.browser.offer = nil
				providerPages(t, w)
			case "expired":
				w.browser.removal.expires = time.Now().Add(-time.Second)
			case "hide":
				w.handle(t.Context(), command{Action: "hide"})
				w.handle(t.Context(), command{Action: "show"})
			case "disabled":
				w.browser.disabled[1] = true
			case "archive":
				w.browser.offer.Action = "blocked"
			case "connection":
				w.cancel = func() { t.Fatal("connection stopped") }
				w.state.Phase = "connected"
			case "worker":
				w.importDone = make(chan importResult)
			case "editing":
				w.routeJob = &routeEdit{}
			case "repair":
				w.repaired = make(chan repairResult)
			case "restore":
				w.restorePending = true
			case "startup":
				w.startupState.Connect = true
			case "batch":
				w.batch.confirmed = w.batch.roster
			case "queue":
				w.enqueue(libA, subscription.SourceText)
			case "roster":
				w.scheduleRefresh(t.Context())
			case "closed":
				w.browser.close()
			}
			providerSend(t, w, "confirm_remove_source", token)
			if w.choiceDone != nil || providerSnapshot(t, w) != before || w.peer.ctx.Err() != nil {
				t.Fatal("unsafe confirmation")
			}
			if kind == "queue" && (w.queue.Len() != 1 || w.pending == nil) {
				t.Fatal("import lost")
			}
		})
	}
}

func TestProviderRemovalSelection(t *testing.T) {
	for _, kind := range []string{"personal", "country", "auto", "archived", "aliases", "queued_during_commit"} {
		t.Run(kind, func(t *testing.T) {
			x := providerOwner(t, true)
			w := x.profileWindow
			w.browser.close()
			want := routing.AutoChoice()
			switch kind {
			case "personal":
				x.rev++
				managedPick(t, w, available, "NL")
				want = w.list.view.Selection.Stored
			case "country":
				x.rev++
				managedPick(t, w, "country", "")
			case "auto":
				x.rev++
				managedPick(t, w, "auto", "")
			case "archived":
				w.browse(t.Context(), "sources", 0)
				w.toggleSource(t.Context(), pageChange{sourceID: w.sourceView().ID, disable: true})
				x.finish()
				x.closed()
			case "aliases":
				for i, key := range []string{sourceCard(1), personalHandle(w.list.view.Servers.Own[0].ID)} {
					x.rev++
					w.saveCardName(t.Context(), key, []string{"Provider", "Private"}[i])
					x.finish()
				}
			}
			w.browse(t.Context(), "sources", 0)
			token := providerAsk(t, w)
			providerSend(t, w, "confirm_remove_source", token)
			if kind == "queued_during_commit" {
				w.enqueue(libA, subscription.SourceText)
				if w.queue.Len() != 1 || w.pending != nil {
					t.Fatal("overlapping edit")
				}
			}
			x.finish()
			if w.list.view.Selection.Stored != want || len(w.list.view.Servers.Own) != 1 || w.cards.removal.token != "" {
				t.Fatal("wrong selection or Undo")
			}
			if kind == "queued_during_commit" && (w.queue.Len() != 1 || w.pending == nil || w.question == 0) {
				t.Fatal("lost waiting input")
			}
			if kind == "aliases" {
				var count int
				var alias string
				if w.source.DB.QueryRow("SELECT count(*),min(label) FROM crown_card_names").Scan(&count, &alias) != nil || count != 1 || alias != "Private" {
					t.Fatal("aliases")
				}
			}
			if kind == "archived" {
				x.closed()
			}
		})
	}
}

func TestProviderRemovalRollback(t *testing.T) {
	for _, test := range []struct{ name, sql string }{
		{"revision", "UPDATE crown_library SET revision=revision+1"},
		{"settings", "UPDATE crown_library SET prefs=CAST(prefs||' ' AS BLOB)"},
		{"records", "UPDATE crown_records SET records=CAST(records||' ' AS BLOB)"},
		{"identity", "UPDATE groups SET url=url||'/x' WHERE id=1"},
		{"archive", "UPDATE groups SET archive=1 WHERE id=1"},
		{"moved", "UPDATE profiles SET gid=3 WHERE gid=1"},
		{"row", "UPDATE profiles SET name='changed' WHERE gid=1"},
		{"order", "DELETE FROM groups_order WHERE group_id=1"},
		{"reordered", "UPDATE groups_order SET display_order=100 WHERE group_id=1"},
		{"route", "UPDATE groups SET route_id=1 WHERE id=1"},
		{"protected_other", "UPDATE groups SET route_id=1 WHERE id<>1"},
		{"local", "INSERT INTO route_profiles(id) VALUES(2)"},
		{"dns", "UPDATE route_profiles SET custom_dns=1"},
		{"disabled_rule", "INSERT INTO route_rules VALUES(1,1)"},
		{"endpoint", "UPDATE route_profiles SET endpoint_profile_ids='[2]'"},
		{"chain", "UPDATE groups SET front_proxy_id=2 WHERE id<>1"},
		{"startup", "CREATE TABLE crown_startup(id INTEGER PRIMARY KEY,connect INTEGER);INSERT INTO crown_startup VALUES(1,1)"},
		{"cascade", "CREATE TABLE crown_startup(id INTEGER PRIMARY KEY REFERENCES groups(id) ON DELETE CASCADE,connect INTEGER);INSERT INTO crown_startup VALUES(1,0)"},
		{"trigger", "CREATE TEMP TRIGGER unrelated AFTER DELETE ON groups BEGIN DELETE FROM profiles; END"},
		// SQLite rejects the revision write after all DELETEs and the records update.
		{"last_write", `CREATE INDEX reject_revision ON crown_library(json(CASE WHEN revision>3 THEN 'invalid' ELSE '{}' END))`},
	} {
		t.Run(test.name, func(t *testing.T) {
			x := providerOwner(t, true)
			w := x.profileWindow
			token := providerAsk(t, w)
			if _, err := w.source.DB.Exec(test.sql); err != nil {
				t.Fatal(err)
			}
			before := providerSnapshot(t, w)
			old := w.list.generation
			providerSend(t, w, "confirm_remove_source", token)
			r := protectionReceive(t, w.choiceDone)
			w.finishChoice(r)
			if r.err == nil || r.removed != nil || r.sourcesChanged || providerSnapshot(t, w) != before ||
				w.list.generation != old || len(w.peer.members) != 1 || w.state.Phase != "failed" {
				t.Fatal("failure changed repository or peer")
			}
			if test.name == "last_write" && (r.err != errProfileData || old != 3 || w.peer.ctx.Err() != nil) {
				t.Fatal("did not reach revision write")
			}
			providerSend(t, w, "confirm_remove_source", token)
			if w.choiceDone != nil {
				t.Fatal("retry without confirmation")
			}
		})
	}
}

func TestProviderRemovalPeer(t *testing.T) {
	for _, kind := range []string{"pending", "dormant", "authority_before", "authority_after", "invalidated", "ambiguous", "cancel", "lost_receipt", "reopen"} {
		t.Run(kind, func(t *testing.T) {
			x := providerOwner(t, true)
			w, p := x.profileWindow, x.peer
			token := providerAsk(t, w)
			switch kind {
			case "pending":
				p.active = false
				p.ready = make(chan *telemetryPipe)
			case "dormant":
				p.active = false
				p.members = nil
				p.revision = 0
			case "authority_before":
				w.source.library.peer = refusingPeer()
			case "invalidated":
				x.expected = ownerNext
			}
			providerSend(t, w, "confirm_remove_source", token)
			r := protectionReceive(t, w.choiceDone)
			if r.err != nil || r.removed == nil {
				t.Fatal("expected local commit", r.err)
			}
			switch kind {
			case "authority_after":
				w.source.library.peer = refusingPeer()
			case "cancel":
				p.cancel()
			case "ambiguous":
				if _, err := w.source.DB.Exec("UPDATE crown_records SET records=CAST(records||' ' AS BLOB)"); err != nil {
					t.Fatal(err)
				}
			case "lost_receipt":
				r.removed = nil
			case "reopen":
				// Shutdown raced an already committed save. The result is discarded
				// like stopChoice, without synthesizing withdrawal during a restart.
				done := make(chan choiceResult, 1)
				done <- r
				w.choiceDone = done
				w.stopChoice()
				w.closeClient()
				l, err := w.source.load(t.Context(), nil)
				if err != nil || l.generation != r.list.generation || len(l.view.Servers.Subscriptions) != 0 {
					t.Fatal("restart", err)
				}
				next := &profileWindow{list: l, source: w.source}
				next.prepareTelemetryPeer(t.Context())
				defer next.closeClient()
				next.scheduleRefresh(t.Context())
				if p.ctx.Err() == nil || next.peer == nil || next.peer.active || next.peer.ready != nil || len(next.peer.members) != 0 || len(l.requestIdentities) != 0 {
					t.Fatal("replayed after exit")
				}
				return
			}
			w.finishChoice(r)
			w.scheduleAfterCommit(t.Context(), r.removed)
			if kind == "dormant" {
				if p.ready != nil || p.active || len(p.members) > 0 {
					t.Fatal("launched on deletion")
				}
				return
			}
			if p.ctx.Err() == nil || len(p.members) != 1 || w.telemetry.RunScores() != nil {
				t.Fatal("ambiguous removal dispatched")
			}
		})
	}
}

func TestProviderRemovalSurvivor(t *testing.T) {
	for _, kind := range []string{"keep", "revoke", "unknown", "wrong", "other_view", "page_back", "declined"} {
		t.Run(kind, func(t *testing.T) {
			x := providerOwner(t, false)
			w := x.profileWindow
			w.browser.close()
			l := w.source.library
			const second = "http://one.example.test/sub/b"
			l.options.AllowURL = func(raw string) bool { return raw == ownerURL || raw == second }
			ownerReply(w, ownerNext, "", libB)
			rev := w.list.generation
			l.identity = func(version, id int64, raw string) http.Header {
				if version == rev && id == 3 && raw == second {
					return http.Header{"X-Hwid": {ownerNext}}
				}
				return nil
			}
			l.peer.decision = func(version, id int64, raw string) (peerDecision, string) {
				if version != rev+1 && version != rev+2 {
					return 0, ""
				}
				if id == 1 && raw == ownerURL {
					return peerGranted, ownerFirst
				}
				if id != 3 || raw != second {
					return 0, ""
				}
				if version == rev+2 {
					switch kind {
					case "unknown":
						return 0, ""
					case "wrong":
						return peerGranted, ownerFirst
					case "revoke":
						return peerRevoked, ""
					}
				} else if kind == "declined" {
					return peerRevoked, ""
				}
				return peerGranted, ownerNext
			}
			importText(t, w, second)
			if len(w.peer.members) != 2 || w.peer.ctx.Err() != nil {
				t.Fatal("second subscription missing")
			}
			w.browse(t.Context(), "sources", 0)
			first := providerAsk(t, w)
			wantID := int64(3)
			if kind == "other_view" || kind == "page_back" {
				w.browse(t.Context(), "nextsource", w.browser.offer.ID)
				if kind == "page_back" {
					w.browse(t.Context(), "prevsource", w.sourceView().ID)
				} else {
					wantID = 1
				}
				secondToken := providerAsk(t, w)
				providerSend(t, w, "confirm_remove_source", first)
				if w.choiceDone != nil || providerPages(t, w).RemoveSourceToken != secondToken {
					t.Fatal("retargeted")
				}
				first = secondToken
			}
			providerSend(t, w, "confirm_remove_source", first)
			x.finish()
			if len(w.browser.items) != 1 || w.browser.items[0].group != wantID || len(w.batch.roster.ids) != 1 || w.batch.roster.ids[0] != wantID {
				t.Fatal("wrong surviving provider")
			}
			if kind == "unknown" || kind == "wrong" || kind == "declined" {
				x.closed()
				return
			}
			if w.peer.ctx.Err() != nil || w.peer.revision != rev+2 || len(w.peer.members) != 1 || w.peer.members[0].id != wantID {
				t.Fatal("incorrect membership")
			}
			if kind == "revoke" {
				if len(peerSubscriptions(w.peer.members)) != 0 || len(w.list.requestIdentities) != 0 {
					t.Fatal("ignored denial")
				}
			} else if len(peerSubscriptions(w.peer.members)) != 1 || len(w.list.requestIdentities) != 1 || w.list.requestIdentities[wantID].revision != rev+2 {
				t.Fatal("unconfirmed membership")
			}
		})
	}
}

// Use the pinned Qt schema inside the private in-memory library. A real
// read-only route must block both a fresh prompt and a stale writer.
func TestProviderRemovalSavedRoutes(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "experiments", "qt-296", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"local", "group"} {
		t.Run(kind, func(t *testing.T) {
			x := providerOwner(t, true)
			w := x.profileWindow
			token := providerAsk(t, w)
			q := "DROP TABLE route_rules; DROP TABLE route_profiles;"
			for _, table := range []string{"route_profiles", "route_rules"} {
				_, tail, ok := strings.Cut(string(raw), "CREATE TABLE "+table+" (")
				body, _, end := strings.Cut(tail, "\n);")
				if !ok || !end {
					t.Fatal("missing fixture")
				}
				q += "CREATE TABLE " + table + " (" + body + "\n);"
			}
			q += `INSERT INTO route_profiles(id,name,display_order) VALUES(1,'local',1),(2,'secondary',2);
  INSERT INTO route_rules(route_profile_id,rule_order,type,domain_json,outbound_id) VALUES(2,1,1,'["private.example"]',-1);`
			if kind == "group" {
				q += "UPDATE groups SET route_id=2 WHERE id=1"
			}
			if _, err := w.source.DB.Exec(q); err != nil {
				t.Fatal(err)
			}
			before := providerSnapshot(t, w)
			providerSend(t, w, "confirm_remove_source", token)
			r := protectionReceive(t, w.choiceDone)
			w.finishChoice(r)
			if r.err == nil || r.removed != nil || providerSnapshot(t, w) != before {
				t.Fatal("deleted protected provider")
			}
			var intact bool
			if w.source.DB.QueryRow("SELECT (SELECT count(*) FROM route_profiles)=2 AND (SELECT count(*) FROM route_rules WHERE route_profile_id=2)=1").Scan(&intact) != nil || !intact {
				t.Fatal("lost route")
			}
			loaded, err := w.source.load(t.Context(), nil)
			if err != nil || loaded.routes == nil || loaded.routes.saved == nil || loaded.routes.group != (kind == "group") {
				t.Fatal("missing read-only route", err)
			}
			w.list = loaded
			p := providerPages(t, w)
			providerSend(t, w, "request_remove_source", p.SourceID)
			if p.CanRemoveSource || w.browser.removal != nil {
				t.Fatal("offered read-only deletion")
			}
		})
	}
}

func TestProviderRemovalConcurrentConfirm(t *testing.T) {
	x := providerOwner(t, true)
	w := x.profileWindow
	token := providerAsk(t, w)
	r := w.browser.removal
	// Only the event loop dispatches commands. Keep the sole database
	// connection busy while cancellation races the worker before BEGIN.
	p := w.peer
	p.active = false
	p.ready = make(chan *telemetryPipe)
	conn, err := w.source.DB.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.providerCommand(ctx, providerChange{action: "confirm_remove_source", token: token})
	first := w.choiceDone
	if first == nil {
		t.Fatal("no worker")
	}
	providerSend(t, w, "confirm_remove_source", token)
	if w.choiceDone != first || w.browser.removal != nil || r == nil {
		t.Fatal("second worker")
	}
	cancel()
	result := protectionReceive(t, first)
	w.finishChoice(result)
	if result.err == nil || result.removed != nil || w.list.generation != r.offer.revision {
		t.Fatal("commit after cancellation")
	}
}

// Ordinary owner with neither identity nor peer. Synthetic private SQLite
// is closed and reopened twice. HTTP is confined to the net.Pipe fixture.
func TestProviderRemovalPrivateRestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "copy")
	open := func() *profileWindow {
		opts := freshOptions(false)
		opts.AllowURL = func(raw string) bool { return raw == ownerURL }
		src, err := freshSource(t.Context(), dir, opts)
		if err != nil {
			t.Fatal(err)
		}
		src.systemDir = dir
		list, err := src.load(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		w := &profileWindow{source: src, list: list}
		w.state.Visible = true
		w.idle()
		w.runner = game.New(t.TempDir())
		w.telemetry = telemetryclient.New(t.Context(), telemetryclient.Options{})
		w.prepareTelemetryPeer(t.Context())
		w.scheduleRefresh(t.Context())
		if w.peer != nil || len(w.list.requestIdentities) != 0 {
			t.Fatal("unexpected authority")
		}
		return w
	}
	closeOwner := func(w *profileWindow) {
		w.closeClient()
		if err := w.source.DB.Close(); err != nil {
			t.Fatal(err)
		}
	}
	w := open()
	ownerReply(w, "", "", libA)
	w.source.library.identity = nil
	importText(t, w, ownerURL)
	importText(t, w, libB)
	w.browse(t.Context(), "sources", 0)
	first := providerAsk(t, w)
	closeOwner(w)

	w = open()
	w.browse(t.Context(), "sources", 0)
	token := providerAsk(t, w)
	providerSend(t, w, "confirm_remove_source", first)
	if token == first || w.choiceDone != nil {
		t.Fatal("replayed after reopen")
	}
	providerSend(t, w, "confirm_remove_source", token)
	r := protectionReceive(t, w.choiceDone)
	if r.err != nil || r.removed == nil || r.removed.peer != nil {
		t.Fatal("ordinary commit", r.err)
	}
	w.finishChoice(r)
	w.scheduleAfterCommit(t.Context(), r.removed)
	after := providerSnapshot(t, w)
	if len(w.browser.items) != 0 || w.peer != nil || len(w.list.view.Servers.Own) != 1 || w.list.view.Selection.Stored != routing.AutoChoice() {
		t.Fatal("ordinary result")
	}
	closeOwner(w)

	w = open()
	defer closeOwner(w)
	if providerSnapshot(t, w) != after || len(w.browser.items) != 0 || len(w.list.view.Servers.Own) != 1 || w.browser.removal != nil {
		t.Fatal("did not survive restart")
	}
	var raw []byte
	var s subscription.State
	if w.source.DB.QueryRow("SELECT records FROM crown_records").Scan(&raw) != nil || json.Unmarshal(raw, &s) != nil || len(s.Groups) != 1 || !s.Groups[0].Own || s.NextID != 5 || strings.Contains(string(raw), ownerURL) {
		t.Fatal("unexpected records or allocator")
	}
}

// A deferred reference rejects COMMIT after the provider and its servers
// have been deleted. The very next reader must see the original selection.
func TestProviderRemovalFailedCommit(t *testing.T) {
	ctx := t.Context()
	w := repairFixture(t, filepath.Join(t.TempDir(), "copy"))
	w.source.library.options = freshOptions(false)
	w.source.library.options.AllowURL = func(raw string) bool { return raw == ownerURL }
	w.runner = game.New(t.TempDir())
	w.telemetry = telemetryclient.New(ctx, telemetryclient.Options{})
	defer w.closeClient()
	ownerReply(w, "", "", libA) // net.Pipe only
	w.source.library.identity = nil
	importText(t, w, ownerURL)
	importText(t, w, libB)
	w.browse(ctx, "sources", 0)
	db := w.source.DB
	if _, err := db.Exec(`CREATE UNIQUE INDEX one_rev ON crown_library(revision);
 CREATE TABLE crown_card_names(handle TEXT PRIMARY KEY,label TEXT NOT NULL REFERENCES crown_library(revision) DEFERRABLE INITIALLY DEFERRED) STRICT;
 INSERT INTO crown_card_names SELECT 'unrelated',revision FROM crown_library`); err != nil {
		t.Fatal(err)
	}
	before := providerSnapshot(t, w)
	prior := w.list
	remove := func() choiceResult {
		providerSend(t, w, "confirm_remove_source", providerAsk(t, w))
		r := protectionReceive(t, w.choiceDone)
		w.finishChoice(r)
		return r
	}
	if r := remove(); r.err != errProfileData || r.removed != nil || r.sourcesChanged || w.list.generation != prior.generation {
		t.Fatal("failed commit published a removal", r.err)
	}
	if providerSnapshot(t, w) != before {
		t.Error("uncommitted deletion visible on the pooled connection")
	}
	next, err := w.source.load(ctx, nil)
	if err != nil || next.generation != prior.generation || !reflect.DeepEqual(next.view, prior.view) {
		t.Fatal("next transaction did not see the original catalog", err)
	}
	if _, err := db.Exec("DELETE FROM crown_card_names WHERE handle='unrelated'"); err != nil {
		t.Fatal(err)
	}
	r := remove()
	if r.err != nil || r.removed == nil || !r.sourcesChanged {
		t.Fatal("fresh confirmation failed", r.err)
	}
	w.scheduleAfterCommit(ctx, r.removed)
	next, err = w.source.load(ctx, nil)
	if err != nil || next.generation != prior.generation+1 || len(next.view.Servers.Subscriptions) != 0 ||
		!reflect.DeepEqual(next.view.Servers.Own, prior.view.Servers.Own) || next.view.Selection.Stored != routing.AutoChoice() {
		t.Fatal("retry did not commit exactly one removal", err)
	}
}
