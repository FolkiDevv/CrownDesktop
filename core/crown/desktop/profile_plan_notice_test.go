package desktop

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/subscription"
)

func TestPlanNoticeBoundaries(t *testing.T) {
	const gib = 1 << 30
	const sec = 1800000000
	const edge = sec + 72*60*60
	now := time.Unix(sec, 0)
	for _, tc := range []struct {
		name string
		s    sourceSummary
		want string
	}{
		{"none", sourceSummary{}, ""},
		{"negative expiry", sourceSummary{expiry: -1}, ""},
		{"just expired", sourceSummary{expiry: sec - 1}, "expired"},
		{"expiry equality", sourceSummary{expiry: sec}, "expired"},
		{"one second left", sourceSummary{expiry: sec + 1}, "expiring"},
		{"72 hours", sourceSummary{expiry: edge}, "expiring"},
		{"beyond 72 hours", sourceSummary{expiry: edge + 1}, ""},
		{"remote expiry", sourceSummary{expiry: math.MaxInt64}, ""},
		{"no quota", sourceSummary{used: gib, total: gib}, ""},
		{"unlimited", sourceSummary{hasQuota: true, used: math.MaxUint64}, ""},
		{"exact quota", sourceSummary{hasQuota: true, used: gib, total: gib}, "exhausted"},
		{"over quota", sourceSummary{hasQuota: true, used: gib + 1, total: gib}, "exhausted"},
		{"one GiB", sourceSummary{hasQuota: true, used: 4 * gib, total: 5 * gib}, ""},
		{"below one GiB", sourceSummary{hasQuota: true, used: 4*gib + 1, total: 5 * gib}, "low"},
		{"ten percent", sourceSummary{hasQuota: true, used: 90 * gib, total: 100 * gib}, ""},
		{"below ten percent", sourceSummary{hasQuota: true, used: 90*gib + 1, total: 100 * gib}, "low"},
		{"fractional threshold", sourceSummary{hasQuota: true, used: 90*gib + 1, total: 100*gib + 1}, "low"},
		{"large remaining", sourceSummary{hasQuota: true, used: math.MaxInt64 - (1 << 61), total: math.MaxInt64}, ""},
		{"large usage", sourceSummary{hasQuota: true, used: math.MaxInt64 - 2*gib, total: math.MaxInt64}, "low"},
		{"expired before exhausted", sourceSummary{expiry: sec, hasQuota: true, used: 1, total: 1, notice: "limit"}, "expired"},
		{"exhausted before failure", sourceSummary{expiry: edge, hasQuota: true, used: 1, total: 1, notice: "failed"}, "exhausted"},
		{"expiring before low", sourceSummary{expiry: edge, hasQuota: true, total: 1}, "expiring"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.s.planNotice(now); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	for _, notice := range []string{"limit", "empty", "failed"} {
		s := sourceSummary{expiry: edge, hasQuota: true, total: 1, notice: notice}
		if s.planNotice(now) != notice {
			t.Errorf("lost persisted %s warning", notice)
		}
	}
	s := summarizeSource(&subscription.Group{Info: subscription.Info{HasQuota: true, Upload: math.MaxInt64, Download: math.MaxInt64, Total: math.MaxInt64}})
	if s.used != math.MaxUint64-1 || s.planNotice(now) != "exhausted" {
		t.Fatal("overflow in total usage")
	}
}

func TestPlanNoticeTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		soon := now.Add(2 * time.Second)
		end := soon.Add(72 * time.Hour)
		w := new(profileWindow)
		w.state.Visible = true
		b := &w.browser
		b.open = true
		b.items = []sourceSummary{{group: 1, host: "one.example.test", expiry: end.Unix()}}
		defer b.stopPlanTimer()
		timer := b.planTimer(true, now)
		if timer == nil || timer != b.planTimer(true, now) || b.planTimer(false, now) != nil {
			t.Fatal("missing, repeatedly armed, or hidden plan timer")
		}
		offer := w.sourceViewAt(now)
		if offer == nil || offer.ID <= 0 || offer.Notice != "" {
			t.Fatal("unexpected initial source status")
		}
		id := offer.ID
		for _, transition := range []struct {
			at   time.Time
			want string
		}{{soon, "expiring"}, {end, "expired"}} {
			now = time.Now()
			if !b.nextPlanNotice(now).Equal(transition.at) {
				t.Fatal("wrong transition deadline")
			}
			select {
			case <-b.planTimer(true, now):
				b.stopPlanTimer()
			case <-time.After(transition.at.Sub(now) + time.Second):
				t.Fatal("missed plan transition")
			}
			current := w.sourceViewAt(time.Now())
			if !time.Now().Equal(transition.at) || current != offer || current.ID != id || current.Notice != transition.want {
				t.Fatal("wrong transition or invalidated source action", transition.want)
			}
		}
		if !b.nextPlanNotice(time.Now()).IsZero() || b.planTimer(true, time.Now()) != nil {
			t.Fatal("expired plan left a polling timer")
		}
		b.outcome = "cancelled"
		if w.sourceViewAt(time.Now()).Notice != "cancelled" {
			t.Fatal("masked explicit cancellation")
		}
		b.outcome = "updated"
		if w.sourceViewAt(time.Now()).Notice != "expired" {
			t.Fatal("update masked expiry")
		}
	})
}

func TestPlanNoticeNext(t *testing.T) {
	now := time.Unix(1800000000, 0)
	end := now.Add(96 * time.Hour)
	b := sourceBrowser{items: []sourceSummary{
		{group: 1, expiry: now.Unix() + 1},
		{group: 2, expiry: end.Unix(), notice: "failed"},
		{group: 3, expiry: end.Unix() + 1, hasQuota: true, used: 10, total: 10},
	}, disabled: map[int64]bool{1: true}}
	if !b.nextPlanNotice(now).Equal(end) {
		t.Fatal("scheduled a disabled or masked warning")
	}
	b.unavailable = true
	if !b.nextPlanNotice(now).IsZero() {
		t.Fatal("scheduled an unavailable roster")
	}
}

func TestPlanNoticeRenewal(t *testing.T) {
	const body = "socks://west.example.test:1081#West\nsocks://east.example.test:1082#East"
	const prefix = "Profile-Title: Alpine\r\nAnnounce: private-plan-301\r\nSubscription-Userinfo: "
	const renewed = "upload=0; download=0; total=10737418240"
	for _, tc := range []struct{ notice, info string }{
		{"expired", "expire=1"},
		{"expiring", fmt.Sprintf("expire=%d", time.Now().Add(24*time.Hour).Unix())},
		{"exhausted", "upload=1073741824; download=1073741824; total=2147483648"},
		{"low", "upload=1073741824; download=1; total=2147483648"},
	} {
		t.Run(tc.notice, func(t *testing.T) {
			dir := sqliteFixtureDir(t, "copy")
			w := clientFixture(t, dir)
			initial := intervalReply(&w.source.library.options.Fetcher, 200, prefix+tc.info+"\r\n", body)
			importText(t, w, parameterURL)
			managedPick(t, w, available, "East")
			w.scheduleRefresh(t.Context())
			before := ownerState(t, w).Groups[0]
			if initial.Load() != 1 || len(before.Records) != 2 {
				t.Fatal("missing plan fixture")
			}
			choice := routing.ServerChoice(before.Records[1].ID)
			rows := slices.Clone(w.list.rows)
			check := func(plan, source string) {
				t.Helper()
				g := ownerState(t, w).Groups[0]
				if g.ID != before.ID || g.Notice != "" || g.Failure != "" || g.Info.Announce != "private-plan-301" ||
					w.list.view.Selection.Stored != choice || w.list.view.Selection.Effective != choice || w.list.label != "East" ||
					w.list.port == 0 || !slices.Equal(rows, w.list.rows) || w.state.Phase != "ready" || w.cancel != nil {
					t.Fatal("display-only warning changed the subscription, selection, or connection")
				}
				w.browse(t.Context(), "sources", 0)
				lines := mustParameterFrames(t, w)
				for _, line := range lines {
					for _, private := range []string{"private-plan-301", "?test=private", "socks://", "example.test"} {
						if strings.Contains(line, private) {
							t.Fatal("private provider data reached the renderer")
						}
					}
				}
				var packet struct {
					Source *sourceView
					Pages  *struct {
						Plan     *planView
						Sections []struct{ Plan *planView }
					}
				}
				if len(lines) == 0 || json.Unmarshal([]byte(lines[len(lines)-1]), &packet) != nil || packet.Source == nil ||
					packet.Source.Notice != source || packet.Source.Action != "refresh" || packet.Pages == nil || packet.Pages.Plan == nil ||
					packet.Pages.Plan.Notice != plan || packet.Pages.Plan.Card != sourceCard(g.ID) || len(packet.Pages.Sections) != 1 {
					t.Fatal("wrong Home or source notice")
				}
				section := packet.Pages.Sections[0].Plan
				if section == nil || section.Notice != plan || section.Card != packet.Pages.Plan.Card {
					t.Fatal("wrong server section notice")
				}
			}
			check(tc.notice, tc.notice)
			w.closeClient()
			w.runner, w.telemetry = nil, nil
			if err := w.source.DB.Close(); err != nil {
				t.Fatal(err)
			}
			w = clientFixture(t, dir)
			check(tc.notice, tc.notice)
			calls := intervalReply(&w.source.library.options.Fetcher, 200, prefix+renewed+"\r\n", body)
			eligibilityManual(t, w)
			importWait(t, w)
			if calls.Load() != 1 {
				t.Fatal("unexpected renewal requests")
			}
			check("", "updated")
		})
	}
}
