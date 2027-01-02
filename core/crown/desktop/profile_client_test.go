package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/subscription"
)

func TestClientWire(t *testing.T) {
	for _, fields := range []string{
		`"language","value":"ru"`, `"theme","value":"dark"`, `"onboarded"`,
		`"pages","value":{"disable_source":1}`, `"pages","value":{"restore_source":2}`,
		`"pages","value":{"port":2095}`, `"pages","value":{"refresh_hours":0}`,
		`"routing","value":{"revision":"1","reconnect":false,"mode":"proxy"}`,
		`"protection","value":{"revision":"1","tun":true}`,
		`"startup","value":{"revision":"1","login":true}`,
		`"game","value":{"op":"press"}`, `"leaderboard"`, `"gamename","value":"Example"`,
		`"telemetryrefresh"`, `"telemetryhistory"`, `"telemetrysend"`, `"telemetrynext"`, `"telemetryprev"`,
	} {
		line := `{"id":2,"action":` + fields + "}"
		if _, err := profileCommand(line, 1, profileProtocol, true); err != nil {
			t.Errorf("rejected %s", line)
		}
		if _, err := profileCommand(line, 1, protocolVersion, false); err == nil {
			t.Errorf("accepted on v2: %s", line)
		}
		if _, err := profileCommand(line, 2, profileProtocol, true); err == nil {
			t.Errorf("accepted replay: %s", line)
		}
	}
	for _, fields := range []string{
		`"language","value":"xx"`, `"theme","value":"dark","question":1`, `"theme","value":null`,
		`"pages","value":{"port":2080,"refresh_hours":6}`, `"pages","value":{"port":2096}`,
		`"pages","value":{"disable_source":0}`, `"pages","value":{"restore_source":-1}`,
		`"pages","value":{"port":2079}`, `"pages","value":{"refresh_hours":3}`,
		`"pages","value":{"refresh_hours":null}`, `"pages","value":{"port":2081,"port":2082}`,
		`"pages","value":{"route":"direct"}`, `"pages","value":{}`, `"onboarded","value":true`,
		`"routing","value":null`, `"routing","value":"direct"`, `"routing","value":{},"question":1`,
		`"protection","value":true`, `"protection","value":null`, `"protection","value":{},"question":1`,
		`"startup","value":true`, `"startup","value":null`, `"startup","value":{},"question":1`,
		`"game","value":7`, `"gamescore","value":123`, `"gamebest","value":10`,
		`"telemetrysend","value":"log"`, `"telemetryrefresh","url":"https://example.test/"`,
		`"leaderboard","question":7`, `"gamename","value":{}`, `"system","value":{}`,
		`"confirm","question":1,"value":"surprise"`,
	} {
		line := `{"id":2,"action":` + fields + "}"
		if _, err := profileCommand(line, 1, profileProtocol, true); err == nil {
			t.Errorf("accepted %s", line)
		}
	}
}

func clientFixture(t *testing.T, dir string) *profileWindow {
	t.Helper()
	w := repairFixture(t, dir)
	if err := w.openClient(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.closeClient)
	w.scheduleRefresh(t.Context())
	return w
}

func TestClientPreferencesAndHome(t *testing.T) {
	ctx := t.Context()
	dir := telemetryOwnerDir(t)
	w := clientFixture(t, dir)
	importText(t, w, libA+"\n"+libB)
	generation := w.list.generation
	// Hold the only SQLite handle to simulate a connection starting.
	tx, err := w.source.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	w.clientCommand(ctx, profileRequest{command: command{Action: "theme"}, text: "dark"})
	w.clientCommand(ctx, profileRequest{command: command{Action: "language"}, text: "en"})
	w.clientCommand(ctx, profileRequest{command: command{Action: "onboarded"}})
	w.clientCommand(ctx, profileRequest{command: command{Action: "pages"}, page: pageChange{hours: 12}})
	if w.preferences.current.Theme != "system" || w.preferences.written == nil {
		t.Fatal("uncommitted preference")
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	w.flushSettings()
	want := interfaceSettings{"en", "dark", true, 12}
	if w.preferences.current != want || w.refreshInterval() != 12*time.Hour || w.list.generation != generation {
		t.Fatal("incorrect preference commit", w.preferences)
	}
	w.state.Phase = "connecting"
	w.progress(profileSample{downloaded: 678, uploaded: 234, latency: 63, seconds: 4, rx: 41, tx: 22})
	lines, err := w.frames(profileProtocol)
	if err != nil || len(lines) < 2 {
		t.Fatal(err)
	}
	for _, line := range lines[:len(lines)-1] {
		if strings.Contains(line, `"home"`) || strings.Contains(line, `"telemetry"`) {
			t.Fatal("partial transaction")
		}
	}
	var packet profilePacket
	raw := lines[len(lines)-1]
	if json.Unmarshal([]byte(raw), &packet) != nil || packet.Home == nil || packet.Pages == nil || packet.Home.Language != "en" || !packet.Home.VM || packet.Home.Latency != 63 || packet.Home.Downloaded != 678 || packet.Home.Uploaded != 234 || packet.Pages.Port != 2080 || len(packet.Pages.Sections) == 0 || packet.Pages.Auto == "" || packet.Pages.RefreshHours != 12 || packet.State.Rx != 41 {
		t.Fatal("invalid final projection", raw)
	}
	if strings.Contains(raw, "example.test") || strings.Contains(raw, "YWVz") || !strings.Contains(raw, `"runner":false`) {
		t.Fatal("unexpected data or consent")
	}
	w.idle()
	if w.totals.latency != 0 || w.totals.downloaded != 0 {
		t.Fatal("stale session")
	}
	w.closeClient()
	w.runner, w.telemetry = nil, nil
	w.source.DB.Close()
	again := clientFixture(t, dir)
	if again.preferences.current != want || again.list.generation != generation {
		t.Fatal("settings lost on reopen")
	}
	// An unrelated write cannot be overwritten by an old renderer.
	if _, err := again.source.DB.Exec("UPDATE crown_interface SET language='auto'"); err != nil {
		t.Fatal(err)
	}
	again.clientCommand(ctx, profileRequest{command: command{Action: "theme"}, text: "light"})
	again.flushSettings()
	got, err := readInterfaceSettings(ctx, again.source.DB)
	if err != nil || !again.preferences.saveFailed || got.Language != "auto" || got.Theme != "dark" {
		t.Fatal("stale update applied", got, err)
	}
}

// Exercise the real Go event loop over two anonymous pipes. No renderer,
// child process, network request or system proxy is started by this test.
func TestClientGameAndCatalogPipes(t *testing.T) {
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	importText(t, w, libA)
	in, commands, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer commands.Close()
	out, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	exited := make(chan struct{})
	close(exited)
	u := &ui{child: &child{done: exited}, input: in, output: writer, frames: make(chan string, 8), closed: make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- w.serve(ctx, u, nil, nil, 0); close(done) }()
	defer func() { cancel(); <-done }()
	reader := bufio.NewReaderSize(out, jsonLimit)
	write := func(line string) {
		t.Helper()
		if _, err := fmt.Fprintln(commands, line); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		line, err := readJSON(reader)
		if err != nil {
			t.Fatal(err)
		}
		return line
	}
	write(`{"id":1,"action":"hello","version":4}`)
	if !strings.Contains(read(), `"rows":`) || !strings.Contains(read(), `"home":`) {
		t.Fatal("catalog not committed")
	}
	write(`{"id":2,"action":"game","value":{"op":"volume","level":19}}`)
	frame := read()
	if !strings.Contains(frame, `"Volume":19`) || strings.Contains(frame, `"revision":`) {
		t.Fatal("missing standalone game reply", frame)
	}
	write(`{"id":3,"action":"telemetrysend"}`)
	frame = read()
	if !strings.Contains(frame, `"revision":2`) || !strings.Contains(frame, `"mode":"unconfigured"`) || strings.Contains(frame, `"sent":`) {
		t.Fatal("unexpected receipt or revision", frame)
	}
	write(`{"id":4,"action":"theme","value":"light"}`)
	for !strings.Contains(read(), `"theme":"light"`) {
	}
	write(`{"id":5,"action":"quit"}`)
	if <-done {
		t.Fatal("unexpected renderer restart")
	}
}

func TestClientLocalInputsHaveIndependentConsent(t *testing.T) {
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	ctx := t.Context()
	for _, text := range []string{libA, libB} {
		w.handle(ctx, command{Action: "import", URL: text})
	}
	first := w.question
	if first <= 0 || w.inboxView().Count != 2 || len(w.list.rows) != 0 || w.importDone != nil {
		t.Fatal("inputs not queued separately")
	}
	w.answer(ctx, first, false)
	second := w.question
	w.answer(ctx, first, true)
	if second == first || w.importDone != nil || w.question != second {
		t.Fatal("approval followed a dismissed prompt")
	}
	w.answer(ctx, second, true)
	importWait(t, w)
	selectFirstFixed(t, w)
	if w.list.label != "NL" || len(w.list.ids) != 1 {
		t.Fatal("wrong input committed")
	}
}

func TestClientHomeQuotaTracksOnlyShownGroup(t *testing.T) {
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	localSubscriptionFixture(t, w)
	current := w.browser.items[0]
	current.hasQuota = true
	current.used = 300
	current.total = 2000
	current.expiry = 1900000000
	w.browser.items = []sourceSummary{{group: 109, host: "unrelated.invalid", hasQuota: true, used: 1000}, current}
	w.browse(t.Context(), "sources", 0)
	if w.sourceView().Host != "unrelated.invalid" {
		t.Fatal("fixture order")
	}
	plan := w.homePlan()
	if plan == nil || plan.Used == nil || *plan.Used != 300 || plan.Total != 2000 || plan.Expires == "" {
		t.Fatal("wrong subscription quota", plan)
	}
	w.browser.disabled[current.group] = true
	if w.homePlan() != nil {
		t.Fatal("disabled group exposed")
	}
}

func TestClientPageControlsRespectBusyState(t *testing.T) {
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	importText(t, w, libA)
	w.cancel = func() {}
	defer func() { w.cancel = nil }()
	for _, change := range []pageChange{{hours: 1}, {port: 2081}} {
		w.clientCommand(t.Context(), profileRequest{command: command{Action: "pages"}, page: change})
		if w.choiceDone != nil || w.preferences.written != nil {
			t.Fatal("page change accepted while connected")
		}
	}
	w.cancel = nil
	// A stale port edit must fail before attempting to open a socket.
	if _, err := w.source.DB.Exec("UPDATE crown_library SET revision=revision+1"); err != nil {
		t.Fatal(err)
	}
	w.clientCommand(t.Context(), profileRequest{command: command{Action: "pages"}, page: pageChange{port: 2081}})
	if w.choiceDone == nil {
		t.Fatal("idle edit ignored")
	}
	w.finishChoice(<-w.choiceDone)
	var port int
	if w.state.Phase != "failed" || w.list.port != 2080 || w.source.DB.QueryRow("SELECT value FROM settings WHERE key='inbound_socks_port'").Scan(&port) != nil || port != 2080 {
		t.Fatal("stale edit changed listener")
	}
}

func TestClientStorageOnlyConsent(t *testing.T) {
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	const document = `[Interface]
PrivateKey = AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=
Address = 192.0.2.3/32
[Peer]
PublicKey = AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI=
Endpoint = private-peer.example.test:51820
AllowedIPs = 0.0.0.0/0`
	w.enqueue(document, subscription.SourceFile)
	lines, err := w.frames(profileProtocol)
	if err != nil || len(lines) != 1 || w.question == 0 || len(w.list.rows) != 0 || w.importDone != nil {
		t.Fatal("unconfirmed input was not held", err)
	}
	var p profilePacket
	if json.Unmarshal([]byte(lines[0]), &p) != nil || p.Pages == nil || p.Pages.PendingCount != 1 || p.Pages.PendingUnavailable != 1 || !strings.Contains(p.State.Pending, "без подключения") {
		t.Fatal("missing storage-only disclosure")
	}
	for _, secret := range []string{"private-peer", "AQEBA", "AgICA", "vpn://"} {
		if strings.Contains(lines[0], secret) {
			t.Fatal("raw record exposed")
		}
	}
	w.answer(t.Context(), w.question, true)
	importWait(t, w)
	if len(w.list.rows) != 1 || w.list.rows[0].Selectable || w.list.port != 0 {
		t.Fatal("storage-only record missing or enabled", w.state.Phase, w.state.Error)
	}
}

func TestClientLongHostConsent(t *testing.T) {
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	w.source.library.options = freshOptions(false)
	w.enqueue("https://"+strings.Repeat("aaaaa.", 30)+"real.example.test/token", subscription.SourceQR)
	if w.question == 0 || len(w.state.Pending) > maxNameSize || !strings.HasSuffix(w.state.Pending, "real.example.test") {
		t.Fatal("provider suffix missing")
	}
	w.answer(t.Context(), w.question, false)
}
