package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/subscription"
)

func TestClientFetchNoticeRefresh(t *testing.T) {
	const west = "socks://west.example.test:1081#West"
	const east = "socks://east.example.test:1082#East"
	for _, tc := range []struct {
		status  int
		failure subscription.FailureKind
		code    string
		message string
	}{
		{0, subscription.FailTimeout, "timeout", "Время ожидания ответа истекло. Список серверов сохранён."},
		{206, subscription.FailIncomplete, "incomplete", "Получен неполный ответ. Список серверов сохранён."},
		{503, subscription.FailStatus, "failed", "Не удалось обновить подписку. Список серверов сохранён."},
	} {
		for _, mode := range []string{"manual", "scheduled"} {
			t.Run(tc.code+"/"+mode, func(t *testing.T) {
				dir := sqliteFixtureDir(t, "copy")
				w := refusalFixture(t, dir)
				initial := refusalReply(t, w, 200, responseNoticeHeaders, west+"\n"+east)
				importText(t, w, parameterURL)
				initial()
				managedPick(t, w, available, "East")
				scheduled := mode == "scheduled"
				if scheduled {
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

				var attempts atomic.Int32
				var checkRequest func()
				if tc.failure == subscription.FailTimeout {
					w.source.library.options.Fetcher.DialContext = func(context.Context, string, string) (net.Conn, error) {
						attempts.Add(1)
						return nil, context.DeadlineExceeded
					}
				} else {
					// A parseable subset would remove the selected server if accepted.
					checkRequest = refusalReply(t, w, tc.status, responseNoticeHeaders, west)
				}
				generation := w.list.generation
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
				if checkRequest != nil {
					checkRequest()
				} else if attempts.Load() != 1 {
					t.Fatal("missing or repeated timeout attempt")
				}
				if r.err != nil || r.cancelled || r.automatic != scheduled || r.notice != subscription.NoticeFetchFailed ||
					w.list.generation != generation+1 || w.problem == nil {
					t.Fatal("missing committed fetch failure")
				}
				check := func(phase, message string) subscription.State {
					t.Helper()
					state := ownerState(t, w)
					g := state.Groups[0]
					if g.ID != old.ID || g.Name != old.Name || state.NextID != before.NextID || g.Notice != subscription.NoticeFetchFailed ||
						g.Failure != tc.failure || g.TriedAt.IsZero() || !g.UpdatedAt.Equal(old.UpdatedAt) ||
						!reflect.DeepEqual(g.Records, old.Records) || !slices.Equal(w.list.rows, rows) ||
						w.list.view.Selection != choice || w.list.label != "East" || w.list.port == 0 || w.cancel != nil {
						t.Fatal("wrong failure, retained roster or saved choice")
					}
					checkResponseNotice(t, w, g, phase, message, tc.code, tc.code)
					return state
				}
				failed := check("failed", tc.message)
				if tc.failure != subscription.FailStatus {
					issue := w.problem
					stale := *issue
					stale.revision--
					w.problem = &stale
					if p := additionPages(t, w); p.ProblemCard != "" || p.RefreshFailure != "" || p.SourceFailure != tc.code ||
						p.Plan == nil || p.Plan.Failure != tc.code {
						t.Fatal("stale refresh leaked or suppressed persistent provider warnings")
					}
					w.problem = issue
					w.state.Error = "Другая ошибка."
					lines := mustParameterFrames(t, w)
					var packet profilePacket
					if len(lines) == 0 || json.Unmarshal([]byte(lines[len(lines)-1]), &packet) != nil ||
						packet.State == nil || packet.State.Error != w.state.Error || packet.Pages == nil || packet.Pages.RefreshFailure != "" {
						t.Fatal("unrelated error replaced by a previous provider failure")
					}
					w.state.Error = tc.message
				}
				w.closeClient()
				w.runner, w.telemetry = nil, nil
				if err := w.source.DB.Close(); err != nil {
					t.Fatal(err)
				}
				w = clientFixture(t, dir)
				if !reflect.DeepEqual(check("ready", ""), failed) {
					t.Fatal("restart changed the saved response")
				}

				retry := refusalReply(t, w, 200, responseNoticeHeaders, east+"\n"+west)
				eligibilityManual(t, w)
				w.finishImport(t.Context(), eligibilityResult(t, w))
				retry()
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

func TestClientFetchNoticeIndexed(t *testing.T) {
	w := refusalFixture(t, sqliteFixtureDir(t, "copy"))
	var b strings.Builder
	for i := range 1002 {
		fmt.Fprintf(&b, "socks://node-%d.example.test:1200#NL-%04d\n", i, i)
	}
	initial := refusalReply(t, w, 200, responseNoticeHeaders, b.String())
	importText(t, w, parameterURL)
	initial()
	refresh := refusalReply(t, w, 206, responseNoticeHeaders, "socks://one.example.test:1200#NL-One")
	eligibilityManual(t, w)
	w.finishImport(t.Context(), eligibilityResult(t, w))
	refresh()
	additionPages(t, w)
	packet := func(detail string, precise bool) int {
		t.Helper()
		lines, err := w.streamFrames(profileProtocol)
		var frame struct {
			State *snapshot
			Pages *struct {
				Plan    *planView
				Indexed []struct{ Plan *planView } `json:"indexed_sections"`
				Refresh string                     `json:"refresh_failure"`
			}
		}
		if err != nil || len(lines) != 1 || len(lines[0])+1 > jsonLimit || json.Unmarshal([]byte(lines[0]), &frame) != nil ||
			frame.State == nil || frame.State.Pending != w.state.Pending || frame.State.Error != legacyRefreshError || frame.Pages == nil {
			t.Fatal("invalid indexed refresh", err)
		}
		p := frame.Pages
		if len(p.Indexed) != 1 || p.Plan == nil || p.Plan.Notice != "failed" || p.Plan.Failure != detail ||
			p.Refresh != detail || !reflect.DeepEqual(p.Indexed[0].Plan, p.Plan) {
			t.Fatal("indexed section lost its warning or disagreed with Home")
		}
		if p.Plan.Updated == "" || (p.Plan.UpdatedUnix != 0) != precise {
			t.Fatal("wrong timestamp precision in indexed packet")
		}
		return len(lines[0]) + 1
	}
	size := packet("incomplete", true)
	w.state.Pending += strings.Repeat("x", jsonLimit-size+1)
	size = packet("incomplete", false)
	w.state.Pending += strings.Repeat("x", jsonLimit-size+1)
	packet("", false)
	w.state.Pending = ""
	packet("incomplete", true)
}
