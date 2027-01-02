package desktop

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/subscription"
)

type responseNoticeCase struct {
	name, body, notice, code, message string
}

const responseNoticeHeaders = "Profile-Title: Alpine\r\nAnnounce: private-response-301\r\n" +
	"Subscription-Userinfo: upload=4; download=7; total=10737418240\r\nProfile-Update-Interval: 3\r\n"

func responseNoticeCases() []responseNoticeCase {
	const placeholder = "socks://0.0.0.0:1#Info"
	const unsupported = "anytls://unsupported.example.test:443#Unavailable"
	const message = "Провайдер прислал сообщение вместо рабочих серверов."
	return []responseNoticeCase{
		{"placeholders", placeholder, subscription.NoticePlaceholders, "placeholders", message},
		{"unsupported", unsupported, subscription.NoticeUnsupported, "unsupported", "В ответе нет серверов с поддерживаемыми настройками."},
		{"mixed", unsupported + "\n" + placeholder, subscription.NoticePlaceholders, "placeholders", message},
		{"empty", "", subscription.NoticeEmpty, "empty", "В ответе подписки нет доступных серверов."},
	}
}

const legacyRefreshError = "Не удалось обновить подписку. Список серверов сохранён."

// Use the last v4 packet, including the actual wire projection of the section.
func checkResponseNotice(t *testing.T, w *profileWindow, g subscription.Group, phase, message, plan, source string) {
	t.Helper()
	w.browse(t.Context(), "sources", 0)
	offer := w.sourceView()
	if offer == nil || offer.group != g.ID || offer.Notice != source || w.state.Error != message {
		t.Fatal("wrong owner notice before projection")
	}
	lines := mustParameterFrames(t, w)
	if w.browser.offer != offer || offer.Notice != source || w.state.Error != message {
		t.Fatal("wire projection changed the owner state or cached offer")
	}
	var detail, refresh string
	if plan == "timeout" || plan == "incomplete" {
		detail, plan, source = plan, "failed", "failed"
		if phase == "failed" {
			refresh, message = detail, legacyRefreshError
		}
	}
	for _, line := range lines {
		for _, private := range []string{"private-response-301", "?test=private", "example.test", "socks://", "anytls://"} {
			if strings.Contains(line, private) {
				t.Fatal("provider details in response notice")
			}
		}
	}
	var packet struct {
		Version int
		State   *snapshot
		Source  *sourceView
		Pages   *struct {
			SourceID       int64  `json:"source_id"`
			SourceFailure  string `json:"source_failure"`
			RefreshFailure string `json:"refresh_failure"`
			ProblemCard    string `json:"problem_card"`
			Plan           *planView
			Sections       []struct{ Plan *planView }
		}
	}
	if len(lines) == 0 || json.Unmarshal([]byte(lines[len(lines)-1]), &packet) != nil || packet.Version != profileProtocol ||
		packet.State == nil || packet.State.Phase != phase || packet.State.Error != message || packet.Pages == nil ||
		packet.Source == nil || packet.Source.Notice != source || packet.Source.Records != len(g.Records) || packet.Source.Action != "refresh" {
		t.Fatal("wrong response state or source notice")
	}
	if packet.Source.ID != offer.ID || packet.Pages.SourceID != offer.ID || offer.ID <= 0 ||
		packet.Pages.SourceFailure != detail || packet.Pages.RefreshFailure != refresh ||
		refresh != "" && packet.Pages.ProblemCard != sourceCard(g.ID) {
		t.Fatal("failure details not bound to the displayed source or committed refresh")
	}
	p := packet.Pages.Plan
	if p == nil || p.Card != sourceCard(g.ID) || p.Notice != plan || p.Failure != detail || p.Used == nil || *p.Used != 11 || p.Total != 10737418240 ||
		packet.Source.Used == nil || *packet.Source.Used != *p.Used || packet.Source.Total != p.Total {
		t.Fatal("wrong Home notice or quota")
	}
	if g.UpdatedAt.IsZero() || p.UpdatedUnix != g.UpdatedAt.Unix() || p.Updated != sourceTime(g.UpdatedAt) || packet.Source.Updated != p.Updated {
		t.Fatal("missing or stale committed update time")
	}
	if len(w.list.ids) == 0 {
		if len(packet.Pages.Sections) != 0 {
			t.Fatal("unusable import gained a selectable section")
		}
		return
	}
	if len(packet.Pages.Sections) != 1 || !reflect.DeepEqual(packet.Pages.Sections[0].Plan, p) {
		t.Fatal("server section did not match the selected subscription")
	}
}

func TestClientResponseNoticeInitial(t *testing.T) {
	for _, tc := range responseNoticeCases() {
		t.Run(tc.name, func(t *testing.T) {
			w := refusalFixture(t, sqliteFixtureDir(t, "copy"))
			generation := w.list.generation
			checkRequest := refusalReply(t, w, 200, responseNoticeHeaders, tc.body)
			importText(t, w, parameterURL)
			checkRequest()
			if len(w.list.ids) != 0 || w.cancel != nil || w.state.Phase != "failed" {
				t.Fatal("unusable first response produced a working selection")
			}
			if tc.notice == subscription.NoticeEmpty {
				if w.list.generation != generation || len(w.browser.items) != 0 || len(w.list.rows) != 0 {
					t.Fatal("empty first response created a subscription")
				}
				return
			}
			g := ownerState(t, w).Groups[0]
			if g.Notice != tc.notice || g.Failure != "" || !g.TriedAt.IsZero() || len(g.Records) != strings.Count(tc.body, "\n")+1 ||
				len(w.list.rows) != len(g.Records) || w.state.Error != tc.message {
				t.Fatal("notice-only import lost its records or response classification")
			}
			checkResponseNotice(t, w, g, "failed", tc.message, tc.code, tc.code)
		})
	}
}

func TestClientResponseNoticeRefresh(t *testing.T) {
	const west = "socks://west.example.test:1081#West"
	const east = "socks://east.example.test:1082#East"
	for _, tc := range responseNoticeCases() {
		for _, mode := range []string{"manual", "scheduled"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				dir := sqliteFixtureDir(t, "copy")
				w := refusalFixture(t, dir)
				initial := refusalReply(t, w, 200, "Profile-Title: Alpine\r\n", west+"\n"+east)
				importText(t, w, parameterURL)
				initial()
				managedPick(t, w, available, "East")
				if mode == "scheduled" {
					w.preferences.current.RefreshHours = 12
					w.preferences.desired = w.preferences.current
				}
				w.scheduleRefresh(t.Context())
				before := ownerState(t, w)
				old := before.Groups[0]
				rows := slices.Clone(w.list.rows)
				choice := w.list.view.Selection
				if len(old.Records) != 2 || old.Records[1].Raw != east || choice.Stored != routing.ServerChoice(old.Records[1].ID) ||
					choice.Effective != choice.Stored || choice.Lost != "" {
					t.Fatal("missing selected East")
				}
				refresh := func(body, notice string, scheduled bool) {
					t.Helper()
					generation := w.list.generation
					checkRequest := refusalReply(t, w, 200, responseNoticeHeaders, body)
					if scheduled {
						if w.refresh == nil || w.due != old.ID {
							t.Fatal("missing scheduled provider")
						}
						w.refresh = nil
						w.startDue(t.Context())
					} else {
						eligibilityManual(t, w)
					}
					r := eligibilityResult(t, w)
					w.finishImport(t.Context(), r)
					checkRequest()
					if r.err != nil || r.automatic != scheduled || r.notice != notice || w.list.generation != generation+1 {
						t.Fatal("wrong refresh result or origin")
					}
				}
				check := func(phase, message string) subscription.State {
					t.Helper()
					state := ownerState(t, w)
					g := state.Groups[0]
					if g.ID != old.ID || g.Name != old.Name || state.NextID != before.NextID || g.Notice != tc.notice || g.Failure != "" ||
						g.Info.Announce != "private-response-301" || g.Info.IntervalHours != 3 || g.TriedAt.IsZero() ||
						!g.UpdatedAt.Equal(old.UpdatedAt) || !reflect.DeepEqual(g.Records, old.Records) || !slices.Equal(w.list.rows, rows) ||
						w.list.view.Selection != choice || w.list.label != "East" || w.list.port == 0 || w.cancel != nil {
						t.Fatal("failure lost metadata, working rows or selected East")
					}
					checkResponseNotice(t, w, g, phase, message, tc.code, tc.code)
					return state
				}
				refresh(tc.body, tc.notice, mode == "scheduled")
				failed := check("failed", tc.message)
				w.closeClient()
				w.runner, w.telemetry = nil, nil
				if err := w.source.DB.Close(); err != nil {
					t.Fatal(err)
				}
				w = clientFixture(t, dir)
				if !reflect.DeepEqual(check("ready", ""), failed) {
					t.Fatal("restart changed the saved response")
				}
				refresh(east+"\n"+west, "", false)
				g := ownerState(t, w).Groups[0]
				if g.Notice != "" || g.Failure != "" || !g.TriedAt.IsZero() || w.problem != nil || len(g.Records) != 2 ||
					g.Records[0].ID != old.Records[1].ID || g.Records[1].ID != old.Records[0].ID ||
					w.list.view.Selection != choice || w.list.label != "East" || w.cancel != nil {
					t.Fatal("recovery left a warning or changed the saved selection")
				}
				checkResponseNotice(t, w, g, "ready", "", "", "updated")
			})
		}
	}
}

func TestPlanUpdateTime(t *testing.T) {
	w := new(profileWindow)
	stamp := time.Date(2026, 12, 31, 16, 11, 59, 123, time.FixedZone("east", 3*3600))
	w.browser.items = []sourceSummary{
		{group: 1, host: "same.example.test", updated: stamp.Add(-time.Hour)},
		{group: 2, host: "same.example.test", updated: stamp},
	}
	w.list.view.Selection.Effective = routing.CountryChoice(2, "DE")
	p := w.homePlan()
	if p == nil || p.Updated != "2026-12-31 13:11" || p.UpdatedUnix != stamp.Unix() {
		t.Fatal("Home must use the selected group and preserve seconds")
	}
	if first := w.sourcePlan(1); first == nil || first.UpdatedUnix != stamp.Unix()-3600 {
		t.Fatal("different subscriptions sharing a host reused one timestamp")
	}
	for _, at := range []time.Time{{}, time.Unix(-1, 0), time.Unix(0, 0), time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)} {
		w.browser.items[1].updated = at
		plan := w.homePlan()
		raw, err := json.Marshal(plan)
		if err != nil || plan == nil || plan.Updated != sourceTime(at) || strings.Contains(string(raw), `"updated_unix"`) {
			t.Fatal("invalid update time gained a relative label or lost its legacy display")
		}
	}
}
