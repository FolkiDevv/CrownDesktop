package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/subscription"
)

const parameterURL = "http://127.0.0.1:18080/parameters?test=private"

func parameterFixture(t *testing.T) (*profileWindow, *batchStub) {
	t.Helper()
	w := clientFixture(t, sqliteFixtureDir(t, "copy"))
	t.Cleanup(w.stopImport)
	stub := &batchStub{reply: func(*http.Request, int) (int, string, string) { return 200, libA, "" }}
	w.source.library.options.Fetcher.DialContext = stub.dial
	if _, err := w.source.DB.Exec("INSERT INTO settings VALUES('user_agent2','Global/1')"); err != nil {
		t.Fatal(err)
	}
	importText(t, w, parameterURL)
	w.browse(t.Context(), "sources", 0)
	if stub.calls.Load() != 1 || w.importDone != nil || w.refresh != nil || w.peer != nil || w.stand != nil {
		t.Fatal("unexpected service")
	}
	return w, stub
}

func parameterToken(t *testing.T, w *profileWindow) string {
	t.Helper()
	p := providerPages(t, w)
	if p.Parameters == nil || p.Disabled || len(p.Parameters.Token) != 32 {
		t.Fatal("no editable source")
	}
	return p.Parameters.Token
}

func parameterFinish(t *testing.T, w *profileWindow, ok bool) {
	t.Helper()
	if w.choiceDone == nil {
		t.Fatal("save not started")
	}
	result := protectionReceive(t, w.choiceDone)
	if (result.err == nil) != ok || result.sourcesChanged != ok || result.parameters == nil {
		t.Fatal("wrong outcome", result.err)
	}
	w.finishChoice(result)
	if result.sourcesChanged {
		w.scheduleAfterCommit(t.Context(), nil)
	}
}

func TestSourceParametersSave(t *testing.T) {
	w, stub := parameterFixture(t)
	token := parameterToken(t, w)
	generation := w.list.generation
	old := providerPages(t, w)
	if token != old.Parameters.Token || old.Parameters.Custom || old.Parameters.Hours != 0 {
		t.Fatal("unstable offer")
	}
	edit := parameterEdit{token, "set", "Private/2", 6}
	providerSend(t, w, "save_source_parameters", edit)
	saving := providerPages(t, w)
	if saving.Parameters != nil || saving.ParameterResult == nil || saving.ParameterResult.Status != "saving" {
		t.Fatal("missing pending state")
	}
	parameterFinish(t, w, true)
	p := providerPages(t, w)
	if p.ParameterResult == nil || p.ParameterResult.Status != "saved" || p.ParameterResult.Token != token ||
		p.SourceID == old.SourceID || p.Parameters == nil || p.Parameters.Token == token || !p.Parameters.Custom || p.Parameters.Hours != 6 ||
		w.list.generation != generation+1 || stub.calls.Load() != 1 || w.importDone != nil || w.refresh != nil || w.lastFetch != nil {
		t.Fatal("bad result")
	}
	for _, frame := range mustParameterFrames(t, w) {
		for _, v := range []string{"Private/2", "Global/1", "?test=private", "http://", "X-Hwid"} {
			if strings.Contains(frame, v) {
				t.Fatal("secret in wire view")
			}
		}
	}
	providerSend(t, w, "save_source_parameters", edit)
	if w.choiceDone != nil {
		t.Fatal("replayed edit")
	}
	// Inspect the actual next manual refresh and a scheduled refresh. Both
	// use the ordinary fetcher over the test's in-memory pipe.
	agents := make(chan string, 3)
	stub.reply = func(r *http.Request, _ int) (int, string, string) {
		agents <- r.UserAgent()
		return 200, libA, ""
	}
	eligibilityManual(t, w)
	importWait(t, w)
	if providerPages(t, w).ParameterResult != nil || len(agents) != 1 || <-agents != "Private/2" {
		t.Fatal("override not used")
	}
	state := ownerState(t, w)
	g := state.Groups[0]
	if g.UserAgent != "Private/2" || g.IntervalHours != 6 || subscription.NextUpdate(g, 24*time.Hour) != g.UpdatedAt.Add(6*time.Hour) {
		t.Fatal("refresh lost override")
	}
	w.preferences.current.RefreshHours = 12
	w.preferences.desired = w.preferences.current
	w.scheduleRefresh(t.Context())
	if w.refresh == nil || w.due != g.ID {
		t.Fatal("missing timer")
	}
	providerSend(t, w, "save_source_parameters", parameterEdit{parameterToken(t, w), "inherit", "", 0})
	parameterFinish(t, w, true)
	state = ownerState(t, w)
	g = state.Groups[0]
	if g.UserAgent != "" || g.IntervalHours != 0 || w.due != g.ID || w.refresh == nil || stub.calls.Load() != 2 {
		t.Fatal("reset failed")
	}
	w.startDue(t.Context())
	importWait(t, w)
	if len(agents) != 1 || <-agents != "Global/1" {
		t.Fatal("missing inherited agent")
	}
}

func mustParameterFrames(t *testing.T, w *profileWindow) []string {
	t.Helper()
	lines, err := w.frames(profileProtocol)
	if err != nil {
		t.Fatal(err)
	}
	return lines
}

func TestSourceParametersWire(t *testing.T) {
	token := strings.Repeat("a", 32)
	valid := fmt.Sprintf(`"save_source_parameters":{"token":%q,"agent_mode":"keep","agent":"","interval_hours":0}`, token)
	for _, s := range []string{valid, strings.Replace(valid, `"keep"`, `"inherit"`, 1), strings.Replace(valid, ":0}", ":8760}", 1)} {
		if _, err := providerWire(s); err != nil {
			t.Fatal("valid wire rejected")
		}
	}
	if _, err := profileCommand(`{"id":2,"action":"pages","value":{`+valid+`}}`, 1, protocolVersion, false); err == nil {
		t.Fatal("legacy stream accepted")
	}
	for _, bad := range []string{"null", "[]", "{}", "-1", "-0", "1e2", "8761", "0.1", `"6"`, "true"} {
		if _, err := providerWire(strings.Replace(valid, ":0}", ":"+bad+"}", 1)); err == nil {
			t.Fatal("invalid hours accepted", bad)
		}
	}
	for _, bad := range []string{valid + "," + valid, valid + `,"disable_source":1`, strings.Replace(valid, token, "short", 1), strings.Replace(valid, token, strings.ToUpper(token), 1),
		strings.Replace(valid, `"keep"`, `"set"`, 1), strings.Replace(valid, `"keep"`, `"other"`, 1), strings.Replace(valid, `"agent":""`, `"agent":null`, 1), strings.Replace(valid, `"agent":"",`, "", 1), strings.Replace(valid, `"agent":""`, `"agent":"Agent"`, 1), strings.Replace(valid, `"agent":""`, `"agent":"","hwid":"a"`, 1), strings.Replace(valid, `"agent":""`, `"agent":"","agent":""`, 1)} {
		if _, err := providerWire(bad); err == nil {
			t.Fatal("malformed edit accepted")
		}
	}
	for _, agent := range []string{"x\ry", "x\ny", "a\x7f", "a\x00", "é", " Agent", "Agent ", "", strings.Repeat("a", 1000), strings.Repeat("a", 999)} {
		raw, _ := json.Marshal(parameterEdit{token, "set", agent, 0})
		_, err := providerWire(`"save_source_parameters":` + string(raw))
		if (err == nil) != (len(agent) == 999) {
			t.Fatal("bad agent validation", len(agent))
		}
	}
}

func TestSourceParametersStale(t *testing.T) {
	w, stub := parameterFixture(t)
	before := providerSnapshot(t, w)
	for _, action := range []string{"close", "hide", "roster", "removal", "cancel"} {
		token := parameterToken(t, w)
		ctx := t.Context()
		switch action {
		case "close":
			w.browser.close()
			w.browse(ctx, "sources", 0)
		case "hide":
			w.handle(ctx, command{Action: "hide"})
			w.handle(ctx, command{Action: "show"})
		case "roster":
			w.scheduleRefresh(ctx)
		case "removal":
			w.browser.removal = &providerPrompt{offer: w.browser.offer}
		case "cancel":
			cancelled, stop := context.WithCancel(ctx)
			stop()
			ctx = cancelled
		}
		w.saveParameters(ctx, parameterEdit{token, "set", "New/1", 1})
		w.browser.removal = nil
		if w.choiceDone != nil || providerSnapshot(t, w) != before || stub.calls.Load() != 1 {
			t.Fatal("stale edit applied", action)
		}
	}
}

func TestSourceParametersDisabledAndReplaced(t *testing.T) {
	for name, sql := range map[string]string{
		"disabled":              "UPDATE groups SET archive=1",
		"same-host-replacement": "UPDATE groups SET url=url||'changed'",
		"changed-records":       "UPDATE crown_records SET records=cast(json_set(records,'$.groups[0].interval_hours',8) AS blob)",
		"revision":              "UPDATE crown_library SET revision=revision+1",
		"default":               "UPDATE settings SET value='Other' WHERE key='user_agent2'",
		"unsupported-options":   `ALTER TABLE groups ADD COLUMN sub_options_json TEXT NOT NULL DEFAULT '{"user_agent":"Higher/1","update_interval":30}'`,
		"unknown-format":        "UPDATE crown_records SET records=cast(json_set(records,'$.groups[0].future',1) AS blob)",
	} {
		t.Run(name, func(t *testing.T) {
			w, stub := parameterFixture(t)
			token := parameterToken(t, w)
			if _, err := w.source.DB.Exec(sql); err != nil {
				t.Fatal(err)
			}
			before := providerSnapshot(t, w)
			providerSend(t, w, "save_source_parameters", parameterEdit{token, "set", "New/1", 1})
			parameterFinish(t, w, false)
			result := providerPages(t, w).ParameterResult
			if providerSnapshot(t, w) != before || stub.calls.Load() != 1 || result == nil || result.Status != "failed" || result.Token != token {
				t.Fatal("stale or unsupported save")
			}
			w.scheduleRefresh(t.Context())
			if name != "default" && name != "changed-records" && providerPages(t, w).Parameters != nil {
				t.Fatal("unsupported editor")
			}
			if name == "unsupported-options" {
				state := ownerState(t, w)
				s, ok := effectiveRequest(t.Context(), w.source.DB, &state.Groups[0], true)
				if !ok || s.agent != "Higher/1" {
					t.Fatal("higher precedence option lost")
				}
			}
		})
	}
}

func TestSourceParametersRollback(t *testing.T) {
	w, stub := parameterFixture(t)
	token := parameterToken(t, w)
	// The deferred constraint rejects COMMIT after the new records and
	// revision have both been written. The same pooled connection must recover.
	if _, err := w.source.DB.Exec(`CREATE UNIQUE INDEX one_rev ON crown_library(revision);
 CREATE TABLE check_revision(value INTEGER REFERENCES crown_library(revision) DEFERRABLE INITIALLY DEFERRED);
 INSERT INTO check_revision SELECT revision FROM crown_library`); err != nil {
		t.Fatal(err)
	}
	before := providerSnapshot(t, w)
	providerSend(t, w, "save_source_parameters", parameterEdit{token, "set", "Rejected/1", 2})
	parameterFinish(t, w, false)
	if before != providerSnapshot(t, w) || stub.calls.Load() != 1 {
		t.Fatal("failed commit not rolled back")
	}
	if _, err := w.source.DB.Exec("DROP TABLE check_revision"); err != nil {
		t.Fatal(err)
	}
	providerSend(t, w, "save_source_parameters", parameterEdit{parameterToken(t, w), "set", "Fresh/1", 3})
	parameterFinish(t, w, true)
}

func TestSourceParametersLateCompletion(t *testing.T) {
	w, stub := parameterFixture(t)
	token := parameterToken(t, w)
	conn, err := w.source.DB.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	providerSend(t, w, "save_source_parameters", parameterEdit{token, "set", "Accepted/1", 1})
	if w.choiceDone == nil {
		t.Fatal("save missing")
	}
	w.browser.close()
	w.browse(t.Context(), "sources", 0)
	if providerPages(t, w).ParameterResult != nil {
		t.Fatal("replacement inherited pending edit")
	}
	conn.Close()
	parameterFinish(t, w, true)
	result := providerPages(t, w)
	if result.ParameterResult != nil || result.Parameters == nil || result.Parameters.Token == token || !result.Parameters.Custom || stub.calls.Load() != 1 {
		t.Fatal("wrong session after save")
	}
}

func TestSourceParametersPeers(t *testing.T) {
	for _, phase := range []string{"active", "pending", "idle"} {
		t.Run(phase, func(t *testing.T) {
			w, stub := parameterFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p := &profileTelemetryPeer{ctx: ctx, cancel: cancel, revision: w.list.generation, active: phase == "active"}
			if phase == "pending" {
				p.ready = make(chan *telemetryPipe)
			}
			w.peer = p
			w.list.requestIdentities = map[int64]acceptedRequestIdentity{1: {group: 1, revision: w.list.generation}}
			providerSend(t, w, "save_source_parameters", parameterEdit{parameterToken(t, w), "set", "Other/2", 1})
			parameterFinish(t, w, true)
			if ctx.Err() == nil || w.list.requestIdentities != nil || w.lastFetch != nil || stub.calls.Load() != 1 || w.peer != p {
				t.Fatal("peer authority survived save")
			}
		})
	}
}

func TestSourceParametersReopenAndSchedule(t *testing.T) {
	w, stub := parameterFixture(t)
	dir := w.source.systemDir
	importText(t, w, "http://127.0.0.1:18080/second")
	state := parameterPair(t, w)
	if len(state.Groups) != 2 {
		t.Fatal("fixture groups")
	}
	state.Groups[0].Info.IntervalHours = 18
	state.Groups[1].Info.IntervalHours = 12
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.source.DB.Exec("UPDATE crown_records SET records=?", raw); err != nil {
		t.Fatal(err)
	}
	w.preferences.current.RefreshHours = 24
	w.preferences.desired = w.preferences.current
	w.scheduleRefresh(t.Context())
	w.browse(t.Context(), "sources", 0)
	first := parameterToken(t, w)
	page := providerPages(t, w)
	if page.Parameters.Provider != 18 || w.due != state.Groups[1].ID {
		t.Fatal("provider precedence")
	}
	w.browse(t.Context(), "nextsource", page.SourceID)
	providerSend(t, w, "save_source_parameters", parameterEdit{first, "set", "Wrong/1", 1})
	if w.choiceDone != nil {
		t.Fatal("wrong target")
	}
	w.browse(t.Context(), "prevsource", providerPages(t, w).SourceID)
	providerSend(t, w, "save_source_parameters", parameterEdit{parameterToken(t, w), "set", "Local/1", 3})
	parameterFinish(t, w, true)
	if w.due != state.Groups[0].ID || w.refresh == nil || stub.calls.Load() != 2 {
		t.Fatal("timer not recomputed")
	}
	providerSend(t, w, "save_source_parameters", parameterEdit{parameterToken(t, w), "keep", "", 0})
	parameterFinish(t, w, true)
	if w.due != state.Groups[1].ID || stub.calls.Load() != 2 {
		t.Fatal("inheritance not restored")
	}
	expected := providerSnapshot(t, w)
	if err = w.source.DB.Close(); err != nil {
		t.Fatal(err)
	}
	other := clientFixture(t, dir)
	if providerSnapshot(t, other) != expected || other.refresh != nil {
		t.Fatal("reopen changed records or enabled global refresh")
	}
	other.browse(t.Context(), "sources", 0)
	p := providerPages(t, other)
	if p.Parameters == nil || !p.Parameters.Custom || p.Parameters.Hours != 0 || p.Parameters.Provider != 18 {
		t.Fatal("reopen lost state")
	}
	after := parameterPair(t, other)
	if after.Groups[0].UserAgent != "Local/1" || after.Groups[1].UserAgent != "" || after.Groups[1].IntervalHours != 0 {
		t.Fatal("unrelated change")
	}
}

func parameterPair(t *testing.T, w *profileWindow) subscription.State {
	t.Helper()
	var raw []byte
	var s subscription.State
	if w.source.DB.QueryRow("SELECT records FROM crown_records").Scan(&raw) != nil || json.Unmarshal(raw, &s) != nil || len(s.Groups) != 2 {
		t.Fatal("missing providers")
	}
	return s
}

func TestSourceParametersRedirects(t *testing.T) {
	for _, origin := range []string{"manual", "timer"} {
		for _, identity := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/identity=%t", origin, identity), func(t *testing.T) {
				w, stub := parameterFixture(t)
				providerSend(t, w, "save_source_parameters", parameterEdit{parameterToken(t, w), "set", "Override/2", 1})
				parameterFinish(t, w, true)
				const local = "http://127.0.0.1:18080/"
				const other = "http://other.invalid/"
				l := w.source.library
				l.options.AllowURL = func(u string) bool { return strings.HasPrefix(u, local) || strings.HasPrefix(u, other) }
				l.options.Fetcher.AllowRedirect = nil
				if identity {
					l.options.allowPlan = nil
					l.identity = func(_, _ int64, _ string) http.Header { return http.Header{"X-Hwid": {ownerFirst}} }
				}
				stub.reply = func(r *http.Request, i int) (int, string, string) {
					same := i == 2 || i == 3
					expected := subscription.DefaultUserAgent
					if same {
						expected = "Override/2"
					}
					var hwid string
					if same && identity {
						hwid = ownerFirst
					}
					if r.UserAgent() != expected || r.Header.Get("X-Hwid") != hwid || r.Referer() != "" {
						t.Error("wrong headers on hop", i)
					}
					switch i {
					case 2:
						return 302, "", local + "next"
					case 3:
						return 302, "", other + "first"
					case 4:
						return 302, "", other + "next"
					case 5:
						return 302, "", local + "back"
					case 6:
						return 200, libA, ""
					}
					t.Error("unexpected hop")
					return 500, "", ""
				}
				if origin == "timer" {
					w.preferences.current.RefreshHours = 12
					w.preferences.desired = w.preferences.current
					w.scheduleRefresh(t.Context())
					if w.refresh == nil || w.due == 0 {
						t.Fatal("missing due item")
					}
					w.startDue(t.Context())
				} else {
					eligibilityManual(t, w)
				}
				r := eligibilityResult(t, w)
				w.finishImport(t.Context(), r)
				// The existing identity guard rejects a return to the original host.
				// Without identity this hop remains permitted, with the default UA.
				if r.err != nil || identity && (stub.calls.Load() != 5 || r.notice == "") ||
					!identity && (stub.calls.Load() != 6 || r.notice != "") || l.options.Fetcher.RestrictUserAgent {
					t.Fatal("redirect policy changed", stub.calls.Load(), r.err, r.notice)
				}
				// The same Fetcher used directly has not inherited the owner opt-in.
				stub.reply = func(req *http.Request, _ int) (int, string, string) {
					if req.UserAgent() != "Direct/1" {
						t.Error("zero value changed")
					}
					if req.Host == "127.0.0.1:18080" {
						return 302, "", other + "direct"
					}
					return 200, libA, ""
				}
				if _, err := l.options.Fetcher.Fetch(t.Context(), subscription.Request{URL: parameterURL, UserAgent: "Direct/1"}); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestSourceParametersCancellation(t *testing.T) {
	w, stub := parameterFixture(t)
	before := providerSnapshot(t, w)
	token := parameterToken(t, w)
	conn, err := w.source.DB.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	providerSend(t, w, "save_source_parameters", parameterEdit{token, "set", "Rejected/1", 1})
	if w.choiceDone == nil || w.refreshTimer(true) != nil {
		t.Fatal("unserialized edit")
	}
	w.cancelChoice()
	parameterFinish(t, w, false)
	conn.Close()
	page := providerPages(t, w)
	if providerSnapshot(t, w) != before || page.ParameterResult == nil || page.ParameterResult.Status != "failed" ||
		page.Parameters == nil || page.Parameters.Token == token || stub.calls.Load() != 1 {
		t.Fatal("cancellation not honored")
	}
}

func TestSourceParametersDefaultAgent(t *testing.T) {
	w, stub := parameterFixture(t)
	if _, err := w.source.DB.Exec("DELETE FROM settings WHERE key='user_agent2'"); err != nil {
		t.Fatal(err)
	}
	w.scheduleRefresh(t.Context())
	providerSend(t, w, "save_source_parameters", parameterEdit{parameterToken(t, w), "set", "Override/3", 8760})
	parameterFinish(t, w, true)
	providerSend(t, w, "save_source_parameters", parameterEdit{parameterToken(t, w), "inherit", "", 8760})
	parameterFinish(t, w, true)
	if w.refresh != nil || stub.calls.Load() != 1 {
		t.Fatal("unexpected automatic fetch")
	}
	stub.reply = func(r *http.Request, i int) (int, string, string) {
		if i != 2 || r.UserAgent() != subscription.DefaultUserAgent || r.Header.Get("X-Hwid") != "" {
			t.Error("wrong default request")
		}
		return 200, libA, ""
	}
	eligibilityManual(t, w)
	importWait(t, w)
	g := ownerState(t, w).Groups[0]
	if stub.calls.Load() != 2 || g.UserAgent != "" || g.IntervalHours != 8760 {
		t.Fatal("wrong stored defaults")
	}
}
