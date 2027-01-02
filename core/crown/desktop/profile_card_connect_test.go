package desktop

import (
	"context"
	"path/filepath"
	"testing"

	"ThroneCore/crown/desktop/routing"
)

func TestCardConnectWire(t *testing.T) {
	for _, a := range []string{"prepare", "connect", "remove", "undo"} {
		base := `{"id":2,"action":"pages","value":{"card":{"revision":"11","action":"` + a + `","id":"0011aabbccddeeff"`
		line := base + `}}}`
		if r, err := profileCommand(line, 1, profileProtocol, true); err != nil || r.page.card.Action != a {
			t.Fatalf("rejected %s", a)
		}
		for _, bad := range []string{base + `,"name":"West"}}}`, base + `,"address":"host"}}}`, base + `,"id":"0011aabbccddeeff"}}}`} {
			if _, err := profileCommand(bad, 1, profileProtocol, true); err == nil {
				t.Fatalf("accepted extra field on %s", a)
			}
		}
		if _, err := profileCommand(line, 1, protocolVersion, false); err == nil {
			t.Fatal("accepted a v4 action on v2")
		}
	}
}

// Exercise selection and the confirmed offer without invoking a live connector.
func TestCardPrepareRequiresConfirmedPersonalChoice(t *testing.T) {
	ctx := t.Context()
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	// run returns ErrProfileStart before creating any connector without a probe.
	w.source.Probe = nil
	importText(t, w, libA+"\n"+libB)
	defer w.stopChoice()
	before := w.cardView()
	if before == nil || !before.Prepare || !before.Edit || before.Connect != "" || w.list.view.Selection.Stored != routing.AutoChoice() {
		t.Fatal("automatic choice exposed a fixed confirmation")
	}
	var own []string
	for _, r := range w.list.rows {
		if w.personalCard(r.ID) {
			own = append(own, r.ID)
		}
	}
	if len(own) != 2 {
		t.Fatal("fixture")
	}
	send := func(action, key, revision string) {
		w.cardCommand(ctx, cardChange{Action: action, ID: key, Revision: revision})
	}
	send("prepare", w.list.rows[0].ID, before.Revision)
	send("prepare", own[0], "0")
	if w.choiceDone != nil {
		t.Fatal("accepted stale or managed row")
	}
	send("prepare", own[1], before.Revision)
	if w.choiceDone == nil || w.cardView().Connect != "" {
		t.Fatal("offered before commit")
	}
	w.finishChoice(<-w.choiceDone)
	after := w.cardView()
	if after.Connect != own[1] || after.Revision == before.Revision || w.list.view.Selection.Stored != routing.ServerChoice(w.list.ids[own[1]]) || w.cancel != nil {
		t.Fatal("selection did not produce an exact, inactive confirmation")
	}
	send("connect", own[1], before.Revision)
	send("connect", own[0], after.Revision)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	w.cardCommand(cancelled, cardChange{Action: "connect", ID: own[1], Revision: after.Revision})
	w.state.Visible = false
	send("connect", own[1], after.Revision)
	if w.cancel != nil || w.finished != nil || w.cardView().Connect != "" {
		t.Fatal("invalid confirmation started a session")
	}
	w.state.Visible = true
	w.browser.open = true
	if w.cardView().Connect != "" {
		t.Fatal("confirmation while another dialog was open")
	}
	w.browser.open = false
	w.state.Error = "restore_required"
	if w.cardView().Prepare || w.cardView().Connect != "" {
		t.Fatal("confirmation during system restore")
	}
	w.state.Error = ""
	port := w.list.port
	w.list.port = 0
	if w.cardView().Connect != "" {
		t.Fatal("unavailable connection offer")
	}
	w.list.port = port
	send("connect", own[1], after.Revision)
	if w.finished == nil || w.state.Phase != "connecting" || w.list.view.Selection.Stored != routing.ServerChoice(w.list.ids[own[1]]) {
		t.Fatal("explicit confirmation did not enter the normal connection path")
	}
	err := <-w.finished
	w.finish(err)
	if err != ErrProfileStart || w.cancel != nil || w.cardView().Revision == after.Revision {
		t.Fatal("did not expire confirmation on failed attempt")
	}
	send("connect", own[1], after.Revision)
	if w.cancel != nil {
		t.Fatal("replayed a previous connection confirmation")
	}
}

// The subscription fixture is local SQLite data. With no probe the ordinary
// connector must stop before any process or network operation.
func TestCardSubscriptionConnect(t *testing.T) {
	ctx := t.Context()
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	localSubscriptionFixture(t, w)
	defer w.stopChoice()
	w.source.Probe = nil
	if len(w.list.view.Servers.Subscriptions) != 1 {
		t.Fatal("expected one provider server")
	}
	member := w.list.view.Servers.Subscriptions[0]
	key := personalHandle(member.ID)
	offer := func() *pagesView {
		var p profilePacket
		w.clientViews(&p)
		return p.Pages
	}
	send := func(action, target, revision string) {
		w.cardCommand(ctx, cardChange{Action: action, ID: target, Revision: revision})
	}
	selected := offer()
	if !selected.ProviderConnect || selected.Cards.Connect != key || w.personalCard(key) {
		t.Fatal("missing fixed provider confirmation or leaked ownership")
	}
	w.browser.disabled[member.Group] = true
	send("connect", key, selected.Cards.Revision)
	if w.finished != nil || offer().ProviderConnect || offer().Cards.Connect != "" {
		t.Fatal("disabled source could connect")
	}
	delete(w.browser.disabled, member.Group)
	w.browser.unavailable = true
	if offer().ProviderConnect || offer().Cards.Connect != "" {
		t.Fatal("unreadable sources could connect")
	}
	w.browser.unavailable = false
	w.cardCommand(ctx, cardChange{Action: "rename", ID: key, Revision: selected.Cards.Revision, Name: "Other"})
	send("remove", key, selected.Cards.Revision)
	if w.choiceDone != nil {
		t.Fatal("provider row acquired personal editing rights")
	}

	// Start preparation from a different committed choice.
	auto := serverID("managed:"+routing.AutoChoice().Encode(), 0)
	w.handle(ctx, command{Action: "select", Server: auto})
	if w.choiceDone == nil {
		t.Fatal("could not select Auto")
	}
	w.finishChoice(<-w.choiceDone)
	before := offer()
	if !before.ProviderConnect || before.Cards.Connect != "" || w.list.view.Selection.Stored != routing.AutoChoice() {
		t.Fatal("unexpected Auto offer")
	}
	send("prepare", key, selected.Cards.Revision)
	send("prepare", auto, before.Cards.Revision)
	send("prepare", personalHandle(member.ID+1000), before.Cards.Revision)
	w.browser.disabled[member.Group] = true
	send("prepare", key, before.Cards.Revision)
	delete(w.browser.disabled, member.Group)
	if w.choiceDone != nil {
		t.Fatal("stale, managed, missing or disabled row was prepared")
	}
	send("prepare", key, before.Cards.Revision)
	if w.choiceDone == nil || offer().ProviderConnect || offer().Cards.Connect != "" {
		t.Fatal("missing save or early confirmation")
	}
	w.finishChoice(<-w.choiceDone)
	after := offer()
	if after.Cards.Revision == before.Cards.Revision || after.Cards.Connect != key ||
		w.list.view.Selection.Stored != routing.ServerChoice(member.ID) || w.cancel != nil {
		t.Fatal("preparation must only save the selected server")
	}
	send("connect", key, before.Cards.Revision)
	send("connect", auto, after.Cards.Revision)
	w.state.Visible = false
	send("connect", key, after.Cards.Revision)
	if w.finished != nil || offer().ProviderConnect {
		t.Fatal("invalid confirmation started a session")
	}
	w.state.Visible = true
	send("connect", key, after.Cards.Revision)
	if w.finished == nil || w.state.Phase != "connecting" || offer().ProviderConnect {
		t.Fatal("confirmation did not use the normal connection path")
	}
	err := <-w.finished
	w.finish(err)
	send("connect", key, after.Cards.Revision)
	if err != ErrProfileStart || w.cancel != nil {
		t.Fatal("failed attempt did not expire the confirmation")
	}
}
