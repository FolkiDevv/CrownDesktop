package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/game"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
)

// Exercise the actual approval, SQLite transaction and catalog serializer.
// The provider uses net.Pipe and the database has no filesystem path.
func additionWindow(t *testing.T) *profileWindow {
	t.Helper()
	ctx := t.Context()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if err = ensureFreshSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	options := LibraryOptions{
		AllowURL:        func(raw string) bool { return raw == ownerURL || raw == ownerURL+"/next" },
		Probe:           func(context.Context, connection.Listener) error { return nil },
		RefreshInterval: time.Hour,
	}
	intervalReply(&options.Fetcher, 200, "", libA)
	src, err := NewLibrarySource(ctx, db, []byte(freshPreferences), options)
	if err != nil {
		t.Fatal(err)
	}
	src.systemDir = t.TempDir()
	list, err := src.load(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &profileWindow{source: src, list: list}
	prefs := interfaceSettings{Language: "en", Theme: "system", RefreshHours: 6}
	w.preferences = profilePreferences{current: prefs, desired: prefs}
	w.runner = new(game.Runner)
	w.telemetry = telemetryclient.New(ctx, telemetryclient.Options{})
	t.Cleanup(w.telemetry.Close)
	t.Cleanup(w.stopImport)
	w.state.Visible = true
	w.scheduleRefresh(ctx)
	w.idle()
	return w
}

func additionPages(t *testing.T, w *profileWindow) *pagesView {
	t.Helper()
	lines, err := w.frames(profileProtocol)
	if err != nil || len(lines) == 0 {
		t.Fatal("missing packet", err)
	}
	for i, line := range lines {
		if len(line) >= jsonLimit || i < len(lines)-1 && strings.Contains(line, "_added") {
			t.Fatal("invalid catalog part")
		}
	}
	var packet profilePacket
	if json.Unmarshal([]byte(lines[len(lines)-1]), &packet) != nil || packet.Pages == nil || packet.State == nil {
		t.Fatal("missing catalog state")
	}
	p := packet.Pages
	if p.PersonalAdded != nil && p.SubscriptionAdded != nil {
		t.Fatal("ambiguous success")
	}
	if (p.PersonalAdded != nil || p.SubscriptionAdded != nil) && p.Experience == nil {
		t.Fatal("missing generation")
	}
	if p.PersonalAdded != nil && p.PersonalAdded.Generation != p.Experience.Revision ||
		p.SubscriptionAdded != nil && p.SubscriptionAdded.Generation != p.Experience.Revision {
		t.Fatal("unbound generation")
	}
	return p
}

func noAddition(t *testing.T, w *profileWindow) {
	t.Helper()
	p := additionPages(t, w)
	if p.PersonalAdded != nil || p.SubscriptionAdded != nil {
		t.Fatal("unexpected success")
	}
}

func TestAdditionSummary(t *testing.T) {
	for _, personal := range []bool{false, true} {
		t.Run("personal="+strconv.FormatBool(personal), func(t *testing.T) {
			w := additionWindow(t)
			if personal {
				importText(t, w, libB)
				p := additionPages(t, w)
				if p.PersonalAdded == nil || p.PersonalAdded.Servers != 1 {
					t.Fatal("missing personal success")
				}
				noAddition(t, w)
				importText(t, w, libB)
				noAddition(t, w)
			}
			calls := intervalReply(&w.source.library.options.Fetcher, 200, "Profile-Title: token-do-not-display\r\nAnnounce: private-message\r\nSubscription-Userinfo: upload=1024; download=2048; total=4096; expire=1893456000\r\nProfile-Update-Interval: 3\r\n", libA+"\n"+libB)
			w.handle(t.Context(), command{Action: "import", URL: ownerURL})
			if w.pending == nil || calls.Load() != 0 {
				t.Fatal("missing approval gate")
			}
			noAddition(t, w)
			w.answer(t.Context(), w.question, true)
			noAddition(t, w)
			importWait(t, w)
			w.state.Visible = false // eligibility is independent of presentation
			v := additionPages(t, w).SubscriptionAdded
			if v == nil || !v.Sole || v.Servers != 2 || v.Countries != 2 || v.Host != "one.example.test" || calls.Load() != 1 {
				t.Fatal("wrong group summary")
			}
			if v.Used == nil || *v.Used != 3072 || v.Total == nil || *v.Total != 4096 || v.Expires != "2030-01-01 00:00" || v.RefreshHours != 3 || v.Auto != personal {
				t.Fatal("wrong committed facts")
			}
			raw, err := json.Marshal(v)
			if err != nil || strings.Contains(string(raw), "private-message") || strings.Contains(string(raw), "token") || strings.Contains(string(raw), "/") || strings.Contains(string(raw), "@") {
				t.Fatal("provider data escaped")
			}
			if (len(w.list.view.Servers.Own) > 0) != personal {
				t.Fatal("personal selection changed")
			}
			w.state.Visible = true
			noAddition(t, w)
			importText(t, w, ownerURL) // an existing URL is a refresh
			noAddition(t, w)
			intervalReply(&w.source.library.options.Fetcher, 200, "", libA)
			importText(t, w, ownerURL+"/next")
			later := additionPages(t, w).SubscriptionAdded
			if later == nil || later.Sole || later.Servers != 1 || later.Countries != 1 || later.Used != nil || later.Total != nil || later.Expires != "" {
				t.Fatal("later provider mixed with the first")
			}
			noAddition(t, w)
			eligibilityManual(t, w)
			importWait(t, w)
			noAddition(t, w)
			w.startDue(t.Context())
			importWait(t, w)
			noAddition(t, w)
		})
	}
}

func TestAdditionRefused(t *testing.T) {
	for _, mode := range []string{"decline", "failed", "stopping", "cancelled", "replacement", "stale", "archived", "service", "changed", "changedRecords", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			w := additionWindow(t)
			status := 200
			if mode == "failed" {
				status = 403
			}
			calls := intervalReply(&w.source.library.options.Fetcher, status, "", libA)
			w.handle(t.Context(), command{Action: "import", URL: ownerURL})
			w.answer(t.Context(), w.question, mode != "decline")
			if mode == "decline" {
				if calls.Load() != 0 || w.importDone != nil {
					t.Fatal("decline reached provider")
				}
			} else {
				r := eligibilityResult(t, w)
				switch mode {
				case "stopping":
					w.importCommand(t.Context(), command{Action: "cancel"})
				case "cancelled":
					r.cancelled = true
				case "replacement":
					w.reportImport = false
				case "changedRecords":
					if _, err := w.source.DB.Exec("UPDATE crown_records SET records=CAST(records || ' ' AS BLOB)"); err != nil {
						t.Fatal(err)
					}
				case "changed":
					if _, err := w.source.DB.Exec("UPDATE crown_library SET revision=revision+1"); err != nil {
						t.Fatal(err)
					}
				}
				w.finishImport(t.Context(), r)
				switch mode {
				case "stale":
					w.list.generation++
				case "archived":
					w.browser.disabled[r.fetch.group] = true
				case "service":
					w.list.view.State.Registry.Group = r.fetch.group
				case "legacy":
					lines, err := w.frames(protocolVersion)
					if err != nil || strings.Contains(strings.Join(lines, ""), "_added") {
						t.Fatal("legacy extension")
					}
				}
			}
			noAddition(t, w)
		})
	}
}

func TestAdditionFacts(t *testing.T) {
	w := additionWindow(t)
	w.preferences.current.RefreshHours = 0
	w.preferences.desired = w.preferences.current
	intervalReply(&w.source.library.options.Fetcher, 200, "Profile-Update-Interval: 8\r\n", libA)
	importText(t, w, ownerURL)
	if w.addition == nil {
		t.Fatal("missing commit")
	}
	id := w.addition.group
	s := &w.browser.items[0]
	s.expiry = math.MaxInt64
	s.hasQuota = true
	s.used = math.MaxUint64 - 1
	s.total = 0
	w.browser.items = append(w.browser.items, sourceSummary{group: 100}, sourceSummary{group: 101})
	w.browser.disabled[100] = true
	w.list.view.State.Registry.Group = 101
	w.list.view.Servers.Subscriptions = []routing.Server{
		{Group: id, Country: "DE"}, {Group: id, Country: "DE"}, {Group: id, Country: "ZZ"},
		{Group: id, Country: "NL", Whitelist: true}, {Group: id}, {Group: 100, Country: "GB"},
	}
	p := pagesView{Experience: w.experienceView()}
	w.importPages(&p)
	v := p.SubscriptionAdded
	if v == nil || !v.Sole || v.Servers != 5 || v.Countries != 1 || v.Expires != "" || v.RefreshHours != 0 ||
		v.Used == nil || *v.Used != math.MaxUint64-1 || v.Total == nil || *v.Total != 0 {
		t.Fatal("invalid whitelist, country, quota or disabled schedule")
	}
	w.list.view.Servers.Subscriptions = []routing.Server{{Group: id, Whitelist: true, Country: "FR"}}
	w.browser.items[0].used = 0
	p.SubscriptionAdded = nil
	w.importPages(&p)
	raw, err := json.Marshal(p.SubscriptionAdded)
	if err != nil || p.SubscriptionAdded == nil || p.SubscriptionAdded.Servers != 1 || strings.Contains(string(raw), "countries") || !strings.Contains(string(raw), `"used":0,"total":0`) {
		t.Fatal("whitelist-only or zero values")
	}
}

func TestAdditionDelivery(t *testing.T) {
	t.Run("queued", func(t *testing.T) {
		w := additionWindow(t)
		ctx := t.Context()
		w.handle(ctx, command{Action: "import", URL: ownerURL})
		first := w.question
		w.enqueue(libB, subscription.SourceText)
		w.answer(ctx, first, true)
		importWait(t, w)
		w.presentNext()
		if w.pending == nil || w.question == first || additionPages(t, w).SubscriptionAdded == nil {
			t.Fatal("lost queue head or addition")
		}
		w.answer(ctx, first, true)
		if w.importDone != nil {
			t.Fatal("approved a stale question")
		}
		noAddition(t, w)
		w.answer(ctx, w.question, true)
		importWait(t, w)
		if additionPages(t, w).PersonalAdded == nil {
			t.Fatal("missing second result")
		}
		noAddition(t, w)
		b := w.batchView(true)
		w.batchCommand(ctx, cardChange{Action: "refresh_all", ID: b.Start}, b)
		importWait(t, w)
		noAddition(t, w)
	})
	t.Run("bounded", func(t *testing.T) {
		w := additionWindow(t)
		importText(t, w, ownerURL)
		// Size the same committed header without its optional result, then
		// leave a single byte for the LF. The complete header must survive.
		saved := w.addition
		w.addition = nil
		lines, err := w.frames(profileProtocol)
		if err != nil || saved == nil {
			t.Fatal("no reference header")
		}
		// The optional subscription action must yield before the timestamp.
		last := lines[len(lines)-1]
		if !strings.Contains(last, `"subscription_connect":true`) {
			t.Fatal("missing connection action before applying the limit")
		}
		w.state.Pending = strings.Repeat("x", jsonLimit-1-len(last))
		lines, err = w.streamFrames(profileProtocol)
		if err != nil || len(lines) != 1 || len(lines[0])+1 != jsonLimit || !strings.Contains(lines[0], `"subscription_connect":true`) {
			t.Fatal("lost the connection action at the exact limit")
		}
		w.state.Pending += "x"
		lines, err = w.streamFrames(profileProtocol)
		if err != nil || len(lines) != 1 || strings.Contains(lines[0], `"subscription_connect"`) || !strings.Contains(lines[0], `"updated_unix"`) {
			t.Fatal("connection action displaced the timestamp")
		}
		// Now exhaust the optional seconds, leaving only the UTC text.
		w.state.Pending += strings.Repeat("x", jsonLimit-len(lines[0]))
		lines, err = w.streamFrames(profileProtocol)
		if err != nil || len(lines) != 1 || strings.Contains(lines[0], `"updated_unix"`) {
			t.Fatal("timestamp displaced the reference header")
		}
		w.state.Pending += strings.Repeat("x", jsonLimit-1-len(lines[0]))
		w.addition = saved
		lines, err = w.frames(profileProtocol)
		if err != nil || len(lines) != 1 || len(lines[0])+1 != jsonLimit || strings.Contains(lines[0], "_added") || !strings.Contains(lines[0], `"sections"`) {
			t.Fatal("failed bounded fallback")
		}
		w.state.Pending = ""
		noAddition(t, w)
	})
}

func TestAdditionAfterArchive(t *testing.T) {
	w := additionWindow(t)
	ctx := t.Context()
	importText(t, w, libB)
	additionPages(t, w)
	importText(t, w, ownerURL)
	additionPages(t, w)
	w.browse(ctx, "sources", 0)
	v := w.sourceView()
	if v == nil || !w.canToggleSource(v.ID) {
		t.Fatal("missing source")
	}
	w.toggleSource(ctx, pageChange{sourceID: v.ID, disable: true})
	if w.choiceDone == nil {
		t.Fatal("archive not started")
	}
	result := <-w.choiceDone
	if result.err != nil || !result.sourcesChanged {
		t.Fatal("archive failed")
	}
	w.finishChoice(result)
	w.scheduleRefresh(ctx)
	w.browser.close()
	noAddition(t, w)
	importText(t, w, ownerURL+"/next")
	if v := additionPages(t, w).SubscriptionAdded; v == nil || !v.Sole || v.Servers != 1 {
		t.Fatal("archived source counted as active")
	}
}

func TestAdditionFlatBudget(t *testing.T) {
	for _, kind := range []string{"subscription", "personal", "failure"} {
		t.Run(kind, func(t *testing.T) {
			w := flatPersonalWindow(t, 1002)
			_, size := flatPersonalPacket(t, w)
			w.state.Pending = strings.Repeat("x", jsonLimit-size+512)
			a := &importAddition{revision: w.list.generation, group: 41, records: w.batch.roster.records}
			switch kind {
			case "subscription":
				w.lastFetch = &committedFetch{origin: confirmedImport, group: a.group, revision: a.revision, records: a.records}
			case "personal":
				a.group, a.personal = 42, 2
			case "failure":
				a.group, a.failed, a.reason = 0, true, "forbidden"
				w.failedAttempts = 1
			}
			send := func(event, detail bool) int {
				t.Helper()
				w.addition = a
				lines, err := w.frames(profileProtocol)
				var packet profilePacket
				if err != nil || len(lines) != 1 || json.Unmarshal([]byte(lines[0]), &packet) != nil ||
					packet.State == nil || packet.State.Pending != w.state.Pending || packet.Pages == nil || w.addition != nil {
					t.Fatal("lost the pending prompt or did not consume the event")
				}
				p := packet.Pages
				if len(p.Sections)+len(p.IndexedSections) != 0 || p.FlatPersonal == "" || !p.ProviderConnect ||
					p.Cards == nil || !p.Cards.Edit || len(lines[0])+1 > jsonLimit {
					t.Fatal("addition displaced an action or exceeded the line limit")
				}
				if (p.SubscriptionAdded != nil) != (event && kind == "subscription") ||
					(p.PersonalAdded != nil) != (event && kind == "personal") ||
					(p.SubscriptionAddFailed != nil) != (event && kind == "failure") ||
					(p.AddFailureDetail != nil) != detail {
					t.Fatal("wrong import result in flat fallback")
				}
				if p.SubscriptionAdded != nil && (p.SubscriptionAdded.Servers != 1000 || p.SubscriptionAdded.Countries != 2) ||
					p.PersonalAdded != nil && p.PersonalAdded.Servers != 2 ||
					p.AddFailureDetail != nil && p.AddFailureDetail.Reason != "forbidden" {
					t.Fatal("wrong facts after retry")
				}
				return len(lines[0]) + 1
			}
			detail := kind == "failure"
			w.state.Pending += strings.Repeat("x", jsonLimit-send(true, detail))
			if send(true, detail) != jsonLimit {
				t.Fatal("missing event at the exact limit")
			}
			w.state.Pending += "x"
			if detail {
				w.state.Pending += strings.Repeat("x", jsonLimit-send(true, false))
				w.state.Pending += "x"
			}
			send(false, false)
			w.state.Pending = ""
			p := additionPages(t, w)
			if p.SubscriptionAdded != nil || p.PersonalAdded != nil || p.SubscriptionAddFailed != nil || p.AddFailureDetail != nil {
				t.Fatal("result replayed on the next delivery")
			}
		})
	}
}
