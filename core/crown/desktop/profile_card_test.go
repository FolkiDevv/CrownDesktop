package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/subscription"
	"ThroneCore/gen"
	"google.golang.org/protobuf/proto"
)

func TestHomeRefreshTargets(t *testing.T) {
	ctx := t.Context()
	w := additionWindow(t)
	f := &w.source.library.options.Fetcher
	// Identical titles and hosts must not be used to address either card.
	const title = "Profile-Title: Both\r\n"
	intervalReply(f, 200, title, libA)
	importText(t, w, ownerURL)
	intervalReply(f, 200, title, libB)
	importText(t, w, ownerURL+"/next")
	if len(w.browser.items) != 2 {
		t.Fatal("missing providers")
	}
	first, second := w.browser.items[0].group, w.browser.items[1].group
	if w.list.groups[first] != w.list.groups[second] {
		t.Fatal("expected equal titles")
	}
	calls := intervalReply(f, 206, title, libB)
	w.beginImport(ctx, subscription.Plan{}, second)
	importWait(t, w)
	p := additionPages(t, w)
	if p.Plan == nil || p.Cards == nil || p.Plan.Card != sourceCard(first) || p.ProblemCard != sourceCard(second) || p.Plan.Notice != "" ||
		p.RefreshFailure != "incomplete" || p.Plan.Failure != "" || p.SourceFailure != "" ||
		p.ProblemCard == p.Plan.Card || calls.Load() != 1 || w.lastFetch != nil {
		t.Fatal("refresh problem not bound to second subscription")
	}
	if p.PlanSource != nil || p.ProblemSource == nil || *p.ProblemSource != (warningSourceView{Position: 2, Count: 2, Name: "Both"}) {
		t.Fatal("wrong warning label for equally named subscriptions")
	}
	show := cardChange{Action: "show", ID: p.ProblemCard, Revision: p.Cards.Revision}
	w.cardCommand(ctx, show)
	if view := w.sourceView(); view == nil || view.group != second || view.Notice != "incomplete" || w.importDone != nil || calls.Load() != 1 {
		t.Fatal("wrong subscription or automatic request")
	}
	if shown := additionPages(t, w); shown.SourceID != w.sourceView().ID || shown.SourceFailure != "incomplete" ||
		shown.RefreshFailure != "incomplete" || shown.Plan == nil || shown.Plan.Failure != "" {
		t.Fatal("wrong failure on the open provider or unrelated Home plan")
	}
	w.browse(ctx, "prevsource", w.sourceView().ID)
	if other := additionPages(t, w); other.SourceID != w.sourceView().ID || w.sourceView().group != first ||
		other.SourceFailure != "" || other.RefreshFailure != "incomplete" {
		t.Fatal("source detail followed the browser to the wrong provider")
	}
	w.browse(ctx, "closesources", w.sourceView().ID)
	w.browser.disabled[second] = true
	if p := additionPages(t, w); p.ProblemCard != "" || p.ProblemSource != nil || p.RefreshFailure != "" {
		t.Fatal("disabled source offered")
	}
	delete(w.browser.disabled, second)
	w.batch.roster.records[0] ^= 1
	if p := additionPages(t, w); p.ProblemCard != "" || p.ProblemSource != nil || p.RefreshFailure != "" {
		t.Fatal("replacement roster")
	}
	w.batch.roster.records[0] ^= 1
	w.list.generation++
	if p := additionPages(t, w); p.ProblemCard != "" || p.ProblemSource != nil || p.RefreshFailure != "" {
		t.Fatal("stale revision")
	}
	w.list.generation--
	intervalReply(f, 200, title, libB)
	w.beginImport(ctx, subscription.Plan{}, second)
	importWait(t, w)
	if p := additionPages(t, w); p.ProblemCard != "" || p.ProblemSource != nil || p.RefreshFailure != "" || w.problem != nil || w.state.Phase != "ready" {
		t.Fatal("problem survived recovery")
	}
	w.cardCommand(ctx, show)
	if w.browser.open {
		t.Fatal("stale show accepted")
	}
}

func TestWarningSourceName(t *testing.T) {
	w := new(profileWindow)
	w.browser.items = []sourceSummary{{group: 1, host: "a.test"}, {group: 2, host: "Provider", notice: "failed"}}
	w.browser.disabled = map[int64]bool{1: true}
	w.list.groups = map[int64]string{}
	check := func(input, want string) {
		t.Helper()
		w.list.groups[2] = input
		got := w.warningSource(2)
		if got == nil || *got != (warningSourceView{Position: 2, Count: 2, Name: want}) {
			t.Fatalf("warning for %q: %+v", input, got)
		}
	}
	for _, name := range []string{"North", "Север-2", strings.Repeat("Long ", 18) + "Coast1"} {
		check(name, name)
	}
	for _, name := range []string{"", "provider", "A.test", "https://x.test/private", "support@example.test", "key=value", "a\u202eb", "a\u200bb",
		"abcd0123456789ef", strings.Repeat("Z", 25), "123456", "North\nWest", strings.Repeat("Long ", 18) + "Coast12"} {
		check(name, "")
	}
	if w.warningSource(1) != nil || w.warningSource(3) != nil {
		t.Fatal("unavailable label")
	}
	w.browser.items = w.browser.items[1:]
	if w.warningSource(2) != nil {
		t.Fatal("unnecessary single source label")
	}
}

func TestWarningSourceBudget(t *testing.T) {
	w := additionWindow(t)
	f := &w.source.library.options.Fetcher
	const title = "Profile-Title: Both\r\n"
	intervalReply(f, 200, title, libA)
	importText(t, w, ownerURL)
	intervalReply(f, 200, title, libB)
	importText(t, w, ownerURL+"/next")
	first, second := w.browser.items[0].group, w.browser.items[1].group
	for _, group := range []int64{first, second} {
		intervalReply(f, 206, title, libA)
		w.beginImport(t.Context(), subscription.Plan{}, group)
		importWait(t, w)
	}
	// Hold the revision constant while measuring the final NDJSON line.
	w.browse(t.Context(), "sources", 0)
	additionPages(t, w)
	packet := func(detail string) (*pagesView, int) {
		t.Helper()
		lines, err := w.streamFrames(profileProtocol)
		var p profilePacket
		if err != nil || len(lines) != 1 || json.Unmarshal([]byte(lines[0]), &p) != nil || p.Pages == nil || p.State == nil ||
			p.State.Error != legacyRefreshError || p.State.Pending != w.state.Pending || p.Source == nil || p.Source.Notice != "failed" ||
			p.Pages.SourceID != p.Source.ID || p.Source.Action != "refresh" {
			t.Fatal("invalid packet", err)
		}
		if len(p.Pages.Sections) != 2 || p.Pages.Cards == nil || p.Pages.Plan == nil || p.Pages.Plan.Card != sourceCard(first) || p.Pages.ProblemCard != sourceCard(second) {
			t.Fatal("original fields displaced")
		}
		plans := 0
		if detail != "" {
			plans = 3
		}
		if p.Pages.Plan.Notice != "failed" || p.Pages.RefreshFailure != detail || p.Pages.SourceFailure != detail || p.Pages.Plan.Failure != detail ||
			strings.Count(lines[0], `"notice":"failed"`) != 4 || strings.Count(lines[0], `"failure":"incomplete"`) != plans {
			t.Fatal("inconsistent fallback for source, Home or sections")
		}
		return p.Pages, len(lines[0]) + 1
	}
	labels := func(p *pagesView) {
		t.Helper()
		if p.PlanSource == nil || *p.PlanSource != (warningSourceView{Position: 1, Count: 2, Name: "Both"}) ||
			p.ProblemSource == nil || *p.ProblemSource != (warningSourceView{Position: 2, Count: 2, Name: "Both"}) {
			t.Fatal("simultaneous warnings not preserved at limit")
		}
	}
	_, size := packet("incomplete")
	w.state.Pending += strings.Repeat("x", jsonLimit-size)
	p, size := packet("incomplete")
	if size != jsonLimit || p.Plan.UpdatedUnix == 0 {
		t.Fatal("details lost at the exact limit")
	}
	labels(p)
	w.state.Pending += "x"
	p, size = packet("incomplete")
	if size >= jsonLimit || p.Plan.UpdatedUnix != 0 || p.Plan.Updated == "" {
		t.Fatal("expected absolute update times before dropping failure details")
	}
	labels(p)
	w.state.Pending += strings.Repeat("x", jsonLimit-size+1)
	p, size = packet("")
	if size >= jsonLimit {
		t.Fatal("failure details not dropped on overflow")
	}
	labels(p)
	w.state.Pending += strings.Repeat("x", jsonLimit-size)
	p, size = packet("")
	if size != jsonLimit {
		t.Fatal("wrong packet size without failure details")
	}
	labels(p)
	w.state.Pending += "x"
	p, size = packet("")
	if size > jsonLimit || p.PlanSource != nil || p.ProblemSource != nil {
		t.Fatal("optional labels not dropped on overflow")
	}
	w.state.Pending = ""
	packet("incomplete")
}

func TestCardWire(t *testing.T) {
	const base = `"revision":"7","id":"0011aabbccddeeff","action":`
	for _, test := range []struct {
		body  string
		valid bool
	}{
		{base + `"show"`, true}, {base + `"refresh"`, true}, {base + `"ping"`, true}, {base + `"account"`, true}, {base + `"support"`, true},
		{base + `"rename","name":"Запад"`, true},
		{base + `"rename","name":"x","name":"y"`, false}, {base + `"rename","name":"https://example.test/"`, false},
		{base + `"rename","name":"\u202eabc"`, false}, {base + `"rename","name":" "`, false},
		{base + `"ping","url":"https://example.test/"`, false}, {base + `"ping","name":null`, false},
		{base + `"delete"`, false}, {strings.Replace(base, "0011", "ABC2", 1) + `"show"`, false},
	} {
		line := `{"id":2,"action":"pages","value":{"card":{` + test.body + `}}}`
		if _, err := profileCommand(line, 1, profileProtocol, true); (err == nil) != test.valid {
			t.Error(test.body, err)
		}
		if _, err := profileCommand(line, 1, protocolVersion, false); err == nil {
			t.Error("accepted on v2")
		}
	}
}

func TestCardAliasIsDisplayOnly(t *testing.T) {
	ctx := t.Context()
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	importText(t, w, libA+"\n"+libB)
	selectFirstFixed(t, w)
	if !w.ownGroup() {
		t.Fatal("missing built-in identity")
	}
	raw := func() []byte {
		var b []byte
		if err := w.source.DB.QueryRow("SELECT records FROM crown_records").Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	before := raw()
	original := w.list
	var key string
	for _, r := range w.list.rows {
		if r.Selected {
			key = r.ID
		}
	}
	cmd := cardChange{Action: "rename", Name: "Запад", ID: key, Revision: w.cardView().Revision}
	w.cardCommand(ctx, cmd)
	if w.choiceDone == nil {
		t.Fatal("rename not scheduled")
	}
	result := <-w.choiceDone
	if result.err != nil {
		t.Fatal(result.err)
	}
	w.finishChoice(result)
	loaded, err := w.source.load(ctx, nil)
	if err != nil || loaded.label != cmd.Name || original.label == cmd.Name || loaded.view.Selection.Stored != original.view.Selection.Stored ||
		loaded.view.Servers.Own[0].Name != original.view.Servers.Own[0].Name || !bytes.Equal(raw(), before) ||
		loaded.settings != original.settings || loaded.port != original.port || loaded.generation != original.generation+1 {
		t.Fatal("rename did not persist independently of connection state", err)
	}
	w.cardCommand(ctx, cmd)
	if w.choiceDone != nil {
		t.Fatal("accepted stale alias edit")
	}
	w.cards.builtinOwn++
	if w.ownGroup() {
		t.Fatal("matched built-in by text alone")
	}
}

func TestCardSubscriptionByIdentity(t *testing.T) {
	ctx := t.Context()
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	localSubscriptionFixture(t, w)
	if w.ownGroup() {
		t.Fatal("subscription with built-in name")
	}
	var packet profilePacket
	w.clientViews(&packet)
	if len(packet.Pages.Sections) == 0 {
		t.Fatal("no subscription section")
	}
	plan, ok := packet.Pages.Sections[0].Plan.(*planView)
	if !ok || plan.Card == "" {
		t.Fatal("missing card handle")
	}
	group := w.browser.items[0].group
	other := w.browser.items[0]
	other.group += 100
	w.browser.items = append([]sourceSummary{other}, w.browser.items...)
	cmd := cardChange{Action: "show", ID: plan.Card, Revision: w.cardView().Revision}
	w.cardCommand(ctx, cmd)
	if v := w.sourceView(); v == nil || v.group != group || v.Position != 2 || w.importDone != nil {
		t.Fatal("card picked wrong source or fetched automatically")
	}
	old := w.cardView().Source
	w.browse(ctx, "prevsource", w.sourceView().ID)
	w.cardCommand(ctx, cardChange{Action: "rename", ID: old, Revision: cmd.Revision, Name: "Wrong"})
	if w.choiceDone != nil {
		t.Fatal("rename followed navigation")
	}
	w.browse(ctx, "closesources", w.sourceView().ID)
	w.browser.disabled[group] = true
	w.cardCommand(ctx, cmd)
	if w.browser.open {
		t.Fatal("disabled source opened through stale card")
	}
	delete(w.browser.disabled, group)
	w.source.library.options.Fetcher.DialContext = func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("synthetic transport refusal")
	}
	cmd.Action = "refresh"
	w.cardCommand(ctx, cmd)
	if w.browser.running != group || w.importDone == nil {
		t.Fatal("refresh did not use selected source")
	}
	w.finishImport(ctx, <-w.importDone)
	if w.browser.running != 0 || w.sourceView() == nil || w.list.port == 0 {
		t.Fatal("failed refresh lost choice")
	}
	w.browse(ctx, "closesources", w.sourceView().ID)
	for id := range w.list.ids {
		w.cardCommand(ctx, cardChange{Action: "rename", ID: id, Revision: w.cardView().Revision, Name: "Managed"})
		if w.choiceDone != nil {
			t.Fatal("managed row accepted")
		}
	}
}

func TestCardPublicPages(t *testing.T) {
	const origin = "https://provider.test"
	const source = origin + "/sub?token=hidden"
	if publicPage(source, origin+"/cabinet") != origin+"/cabinet" {
		t.Fatal("ordinary cabinet rejected")
	}
	for _, page := range []string{source, origin + "/sub", origin + "/support?secret=yes", origin + "/help#secret", origin + "/account/hash", origin + "/%68elp", "https://other.test/help", "https://user@provider.test/help", "http://provider.test/help", "file:///tmp/local", "https://127.0.0.1/help"} {
		if publicPage(source, page) != "" {
			t.Fatal("unsafe provider link")
		}
	}
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	g := subscription.Group{ID: 1, URL: source}
	g.Info.WebPageURL = origin + "/cabinet"
	w.cardProviders([]subscription.Group{g})
	if len(w.cards.links) != 0 {
		t.Fatal("VM exposed provider links")
	}
	w.source.library.options = freshOptions(false)
	w.cardProviders([]subscription.Group{g})
	w.browser.items = []sourceSummary{{group: g.ID, host: "provider.test"}}
	w.browser.open = true
	w.sourceView()
	v := w.cardView()
	raw, _ := json.Marshal(v)
	if !v.Account || v.Support || bytes.Contains(raw, []byte("provider.test")) || bytes.Contains(raw, []byte("hidden")) {
		t.Fatal("link leaked to renderer or missing action")
	}
}

func TestCardPingInMemory(t *testing.T) {
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	importText(t, w, libA)
	selectFirstFixed(t, w)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.cancel = cancel
	w.state.Phase = "connected"
	op := w.cardSession(ctx)
	view := w.cardView()
	if view.Current == "" || view.Ping != "ready" || view.Millis != 0 {
		t.Fatal("ping preconditions")
	}
	cmd := cardChange{Action: "ping", ID: view.Current, Revision: view.Revision}
	w.cardCommand(ctx, cmd)
	w.cardCommand(ctx, cmd)
	if w.cards.requested != 1 || w.cardView().Ping != "checking" || cardPingRequested(op, profileCheckURL) != 0 {
		t.Fatal("duplicate or misrouted ping")
	}
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	server.SetDeadline(time.Now().Add(6 * time.Second))
	session := proxySession{control: &control{conn: client}, done: make(chan error)}
	updates := make(chan profileSample, 1)
	done := make(chan error, 1)
	go func() { done <- session.streamProfile(op, w.source.library.options.check, updates) }()
	<-updates
	for _, method := range []string{"QueryStats", "Test"} {
		var buf [4096]byte
		n, err := server.Read(buf[:])
		if err != nil || n < 10+len(method) || string(buf[6:6+len(method)]) != method {
			t.Fatal("unexpected IPC", err)
		}
		var body []byte
		if method == "Test" {
			var req gen.TestReq
			if proto.Unmarshal(buf[10+len(method):n], &req) != nil || req.GetUrl() != relayHealthURL || !req.GetTestCurrent() || len(req.OutboundTags) != 1 || req.OutboundTags[0] != "proxy" {
				t.Fatal("unverified ping")
			}
			body, _ = proto.Marshal(&gen.TestResp{Results: []*gen.URLTestResp{{OutboundTag: proto.String("proxy"), LatencyMs: proto.Int32(27)}}})
		}
		frame := append(buf[:4:4], 0)
		frame = binary.LittleEndian.AppendUint32(frame, uint32(len(body)))
		if _, err = server.Write(append(frame, body...)); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case s := <-updates:
		w.progress(s)
	case <-time.After(4 * time.Second):
		t.Fatal("no ping sample")
	}
	if got := w.cardView(); got.Ping != "measured" || got.Millis != 27 {
		t.Fatal("no real measurement")
	}
	cancel()
	<-done
	w.idle()
	if w.cardView().Ping != "" {
		t.Fatal("stale measurement")
	}
	w.state.Phase = "connected"
	w.cardSession(t.Context())
	w.cardCommand(t.Context(), cmd)
	if w.cards.requested != 0 {
		t.Fatal("old ping followed a reconnect")
	}
	w.source.library.options.check = profileCheck{}
	w.cardSession(t.Context())
	if w.cards.ping != nil {
		t.Fatal("public ping without opt-in")
	}
}
