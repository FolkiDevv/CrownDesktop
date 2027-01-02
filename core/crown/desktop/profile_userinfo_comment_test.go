package desktop

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/subscription"
)

const (
	commentWest    = "socks://west.example.test:1081#West"
	commentEast    = "socks://east.example.test:1082#East"
	commentList    = commentWest + "\n" + commentEast
	commentPrivate = "# Profile-Title: private-301\n# Announce: private-301\n" +
		"# Profile-Web-Page-Url: https://one.example.test/private-301\n# Support-Url: https://two.example.test/private-301\n"
	commentQuota    = "# Subscription-Userinfo: upload=1073741824; download=2147483648; total=10737418240; expire=1700000000000\n"
	commentInterval = "// Profile-Update-Interval: 3h\n"
)

func commentPacket(t *testing.T, w *profileWindow) profilePacket {
	t.Helper()
	w.browse(t.Context(), "sources", 0)
	lines := mustParameterFrames(t, w)
	for _, line := range lines {
		for _, hidden := range []string{"private-301", "?test=private", "example.test", "socks://", "Subscription-Userinfo", "Profile-Update-Interval"} {
			if strings.Contains(line, hidden) {
				t.Fatal("provider metadata escaped into a client frame")
			}
		}
	}
	var p profilePacket
	if len(lines) == 0 || json.Unmarshal([]byte(lines[len(lines)-1]), &p) != nil || p.Pages == nil || p.State == nil {
		t.Fatal("missing client commit")
	}
	return p
}

func TestClientUserInfoCommentLifecycle(t *testing.T) {
	const gib = 1 << 30
	ctx := t.Context()
	dir := sqliteFixtureDir(t, "copy")
	w := clientFixture(t, dir)
	initial := subscription.Info{Upload: gib, Download: 2 * gib, Total: 10 * gib, HasQuota: true, Expire: 1700000000, IntervalHours: 3}
	low := subscription.Info{Upload: 2 * gib, Download: gib / 2, Total: 3 * gib, HasQuota: true, IntervalHours: 5}
	body := base64.StdEncoding.EncodeToString([]byte(commentPrivate + commentQuota + commentInterval + commentList))
	calls := intervalReply(&w.source.library.options.Fetcher, 200, "", body)
	importText(t, w, parameterURL)
	managedPick(t, w, available, "East")
	w.scheduleRefresh(ctx)
	start := ownerState(t, w).Groups[0]
	if calls.Load() != 1 || len(start.Records) != 2 || start.Records[0].Raw != commentWest || start.Records[1].Raw != commentEast {
		t.Fatal("bad initial roster")
	}
	east := routing.ServerChoice(start.Records[1].ID)
	check := func(want subscription.Info, notice, detail string) {
		t.Helper()
		g := ownerState(t, w).Groups[0]
		c := w.list.view.Selection
		if g.ID != start.ID || g.URL != parameterURL || g.Name != g.Host || g.IntervalHours != 0 || g.Info != want ||
			g.Notice != "" || g.Failure != "" || !g.TriedAt.IsZero() || len(g.Records) != 2 ||
			g.Records[0].ID != start.Records[0].ID || g.Records[1].ID != start.Records[1].ID ||
			c.Stored != east || c.Effective != east || c.Lost != "" || w.list.label != "East" || w.state.Phase != "ready" || w.cancel != nil {
			t.Fatal("committed metadata, identity or selection mismatch")
		}
		p := commentPacket(t, w)
		s, plan := p.Source, p.Pages.Plan
		expires := ""
		if want.Expire > 0 {
			expires = sourceTime(time.Unix(want.Expire, 0))
		}
		if s == nil || plan == nil || plan.Card != sourceCard(g.ID) || plan.Notice != notice || s.Notice != detail ||
			s.Records != 2 || s.Action != "refresh" || plan.Total != uint64(want.Total) || s.Total != plan.Total ||
			s.Expires != expires || plan.Expires != expires || (plan.Used != nil) != want.HasQuota || (s.Used != nil) != want.HasQuota ||
			want.HasQuota && (*plan.Used != uint64(want.Upload+want.Download) || *s.Used != *plan.Used) {
			t.Fatal("Home and subscription details did not reflect the committed plan")
		}
	}
	check(initial, "expired", "expired")
	reopen := func() {
		t.Helper()
		w.closeClient()
		w.runner, w.telemetry = nil, nil
		if w.source.DB.Close() != nil {
			t.Fatal("close")
		}
		w = clientFixture(t, dir)
	}
	reopen()
	check(initial, "expired", "expired")

	w.preferences.current.RefreshHours = 12
	w.preferences.desired = w.preferences.current
	w.scheduleRefresh(ctx)
	if w.refresh == nil || w.due != start.ID {
		t.Fatal("missing scheduled target")
	}
	calls = intervalReply(&w.source.library.options.Fetcher, 200, "", "// SUBSCRIPTION-USERINFO: upload=2147483648; download=536870912; total=3221225472\r\n# profile-update-interval: 5\n"+commentList)
	w.startDue(ctx)
	r := eligibilityResult(t, w)
	w.finishImport(ctx, r)
	if calls.Load() != 1 || !r.automatic || r.err != nil || r.notice != "" {
		t.Fatal("scheduled replacement failed")
	}
	check(low, "low", "low")
	reopen()
	check(low, "low", "low")

	// The replacement has an expiry but no quota. A later plain renewal clears both.
	for _, step := range []struct {
		body         string
		want         subscription.Info
		plan, detail string
	}{
		{base64.StdEncoding.EncodeToString([]byte("# Subscription-Userinfo: expire=1700000000\n" + commentList)), subscription.Info{Expire: 1700000000}, "expired", "expired"},
		{commentList, subscription.Info{}, "", "updated"},
	} {
		calls = intervalReply(&w.source.library.options.Fetcher, 200, "", step.body)
		eligibilityManual(t, w)
		r = eligibilityResult(t, w)
		w.finishImport(ctx, r)
		if calls.Load() != 1 || r.automatic || r.err != nil || r.notice != "" {
			t.Fatal("manual replacement failed")
		}
		check(step.want, step.plan, step.detail)
	}
	reopen()
	check(subscription.Info{}, "", "")
}

func TestClientUserInfoCommentHeaders(t *testing.T) {
	for _, tc := range []struct {
		name, header string
		want         subscription.Info
	}{
		{"zero_expiry", "expire=0", subscription.Info{}},
		{"zero_upload", "upload=0", subscription.Info{HasQuota: true}},
		{"expiry_only", "expire=1800000000", subscription.Info{Expire: 1800000000}},
		{"partial_quota", "download=17", subscription.Info{Download: 17, HasQuota: true}},
		{"invalid", "upload=bad", subscription.Info{Upload: 1073741824, Download: 2147483648, Total: 10737418240, HasQuota: true, Expire: 1700000000}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := clientFixture(t, sqliteFixtureDir(t, "copy"))
			calls := intervalReply(&w.source.library.options.Fetcher, 200, "Subscription-Userinfo: "+tc.header+"\r\n", commentInterval+commentQuota+commentPrivate+commentList)
			importText(t, w, parameterURL)
			g := ownerState(t, w).Groups[0]
			want := tc.want
			want.IntervalHours = 3
			if calls.Load() != 1 || g.Name != g.Host || g.Info != want || g.Notice != "" || len(g.Records) != 2 {
				t.Fatal("header and comment were merged or unrelated fields were promoted")
			}
			commentPacket(t, w)
		})
	}
}

func TestClientUserInfoCommentRejected(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		status                int
		headers, body, notice string
	}{
		{"unsupported", 200, "", "anytls://example.test:443", subscription.NoticeUnsupported},
		{"placeholder", 200, "", strings.Replace(libA, "one.example.test:4888", "0.0.0.0:1", 1), subscription.NoticePlaceholders},
		{"device_limit", 200, "X-Hwid-Limit: 1\r\n", commentWest, subscription.NoticeDeviceLimit},
		{"empty", 200, "", "", subscription.NoticeEmpty},
		{"status", 403, "", commentWest, subscription.NoticeFetchFailed},
		{"partial", 206, "", commentWest, subscription.NoticeFetchFailed},
		{"range", 200, "Content-Range: bytes 0-19/200\r\n", commentWest, subscription.NoticeFetchFailed},
	} {
		for _, mode := range []string{"import", "refresh"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				w := clientFixture(t, sqliteFixtureDir(t, "copy"))
				f := &w.source.library.options.Fetcher
				var old subscription.Group
				if mode == "refresh" {
					intervalReply(f, 200, "", commentList)
					importText(t, w, parameterURL)
					managedPick(t, w, available, "East")
					w.scheduleRefresh(t.Context())
					old = ownerState(t, w).Groups[0]
				}
				generation := w.list.generation
				calls := intervalReply(f, tc.status, tc.headers, commentQuota+commentPrivate+commentInterval+tc.body)
				if mode == "import" {
					importText(t, w, parameterURL)
				} else {
					eligibilityManual(t, w)
					importWait(t, w)
				}
				if calls.Load() != 1 {
					t.Fatal("unexpected request count")
				}
				commentPacket(t, w)
				if mode == "import" && (tc.notice == subscription.NoticeFetchFailed || tc.notice == subscription.NoticeEmpty) {
					var rev int64
					var raw, prefs []byte
					var s subscription.State
					if w.source.DB.QueryRow(readLibrary).Scan(&rev, &prefs, &raw) != nil || rev != generation || w.list.generation != generation ||
						json.Unmarshal(raw, &s) != nil || len(s.Groups) != 0 {
						t.Fatal("rejected import committed provider data")
					}
					return
				}
				g := ownerState(t, w).Groups[0]
				if g.Notice != tc.notice || g.Info != (subscription.Info{DeviceLimit: tc.notice == subscription.NoticeDeviceLimit}) || g.Name != g.Host {
					t.Fatal("unsuccessful body changed subscription metadata")
				}
				if mode == "import" {
					if len(g.Records) != 1 {
						t.Fatal("missing notice-only entry")
					}
				} else if g.ID != old.ID || g.TriedAt.IsZero() || !g.UpdatedAt.Equal(old.UpdatedAt) || !reflect.DeepEqual(g.Records, old.Records) || w.list.label != "East" {
					t.Fatal("rejected update displaced a working record")
				}
			})
		}
	}
}
