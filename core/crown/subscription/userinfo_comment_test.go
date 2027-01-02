package subscription

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
)

const commentServer = "socks5://node.example.test:1080#Node\n"
const commentURL = "http://panel.example.test/list"
const commentField = "# Subscription-Userinfo: "

// Each synthetic reply uses a fresh in-memory pipe. The fallback stays out
// of Answer.Info so the caller can decide whether to accept the update.
func checkUserInfoComment(t *testing.T, headers, body string, header Info, want *Info) {
	t.Helper()
	var seen []Info
	f := mixedReply(200, headers, body, 0)
	f.OnUserInfoComment = func(v Info) { seen = append(seen, v) }
	a, err := f.Fetch(t.Context(), Request{URL: commentURL})
	if err != nil || a == nil || a.Info != header || len(a.Entries) != 1 || !a.Entries[0].Check().Available() || a.Entries[0].Raw != strings.TrimSpace(commentServer) {
		t.Fatal("metadata changed the HTTP answer or usable entry")
	}
	if want == nil {
		if len(seen) != 0 {
			t.Fatal("unexpected fallback")
		}
	} else if len(seen) != 1 || seen[0] != *want {
		t.Fatal("expected exactly one numeric fallback")
	}
}

func TestUserInfoCommentLeading(t *testing.T) {
	const line = commentField + "upload=1; download=2; total=40; expire=1700000000123\n"
	const plain = line + commentServer
	all := &Info{Upload: 1, Download: 2, Total: 40, Expire: 1700000000, HasQuota: true}
	encode := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	wrapped := encode(plain)
	for _, tc := range []struct {
		name, body string
		want       *Info
	}{
		{"plain", plain, all},
		{"bom-slash", "\ufeff // note\r\n\t// SuBsCrIpTiOn-UsErInFo : UPLOAD = 1; DOWNLOAD=2; Total=40; expire=1700000000\r\n" + commentServer, all},
		{"encoded", wrapped, all},
		{"encoded-bom", encode("\ufeff" + plain), all},
		{"wrapped", wrapped[:8] + " \t\r\n" + wrapped[8:], all},
		{"raw-url", base64.RawURLEncoding.EncodeToString([]byte("# ~~~\n" + plain)), all},
		{"first-valid", commentField + "invalid\n" + line + commentField + "upload=99\n" + commentServer, all},
		{"zero-expiry", commentField + "expire=0\n" + plain, &Info{}},
		{"unlimited", commentField + "upload=0; download=12\n" + commentServer, &Info{Download: 12, HasQuota: true}},
		{"expiry-only", commentField + "expire=1700000000\n" + commentServer, &Info{Expire: 1700000000}},
		// ParseUserInfo, like Qt, takes the numeric prefix without scaling suffixes.
		{"units", commentField + "total=42KB; expire=1700000000000ms\n" + commentServer, &Info{Total: 42, Expire: 1700000000, HasQuota: true}},
		{"mixed-overflow", commentField + "upload=9223372036854775808; download=7; total=-3\n" + commentServer, &Info{Download: 7, HasQuota: true}},
		{"overflow", commentField + "expire=9223372036854775808\n" + commentServer, nil},
		{"negative", commentField + "total=-1\n" + commentServer, nil},
		{"garbage", commentField + "unknown=45; total=n/a\n" + commentServer, nil},
		{"suffix", "# subscription-userinfo-extra: total=1\n" + commentServer, nil},
		{"prefix", "// x-subscription-userinfo: total=1\n" + commentServer, nil},
		{"title", "# profile-title: Subscription-Userinfo: total=1\n" + commentServer, nil},
		{"bare", "Subscription-Userinfo: total=1\n" + commentServer, nil},
		{"after-text", "other\n" + plain, nil},
		{"after-link", commentServer + line, nil},
		{"after-encoded-link", encode(commentServer + line), nil},
	} {
		t.Run(tc.name, func(t *testing.T) { checkUserInfoComment(t, "", tc.body, Info{}, tc.want) })
	}
}

func TestUserInfoCommentPrefix(t *testing.T) {
	const line = commentField + "total=23\n"
	const limit = 16 << 10
	want := &Info{Total: 23, HasQuota: true}
	// Without the final newline the partial value would still parse as 23.
	at := func(n int) string { return strings.Repeat(" ", n-len(line)) + line + commentServer }
	encode := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	const decoded = limit / 4 * 3
	for _, tc := range []struct {
		name, body string
		want       *Info
	}{
		{"complete", at(limit), want},
		{"cut", at(limit + 1), nil},
		{"beyond", strings.Repeat(" ", limit) + line + commentServer, nil},
		{"encoded-complete", encode(at(decoded)), want},
		{"encoded-cut", encode(at(decoded + 1)), nil},
		{"encoded-beyond", encode(at(decoded + len(line))), nil},
		// One byte of whitespace prevents the last quartet fitting in the prefix.
		{"incomplete-quartet", " " + encode(at(decoded)), nil},
		{"wrapped-complete", " \r\n\t" + encode(at(decoded-3)), want},
		{"invalid-whole-body", encode(line+strings.Repeat("a", limit)) + "!\n" + commentServer, nil},
	} {
		t.Run(tc.name, func(t *testing.T) { checkUserInfoComment(t, "", tc.body, Info{}, tc.want) })
	}
}

func TestUserInfoCommentHeaderPrecedence(t *testing.T) {
	const key = "Subscription-Userinfo: "
	const body = commentField + "upload=3; total=99; expire=1700000000\n" + commentServer
	fallback := &Info{Upload: 3, Total: 99, HasQuota: true, Expire: 1700000000}
	for _, tc := range []struct {
		name, headers string
		header        Info
		want          *Info
	}{
		{"zero-expiry", key + "expire=0\r\n", Info{}, nil},
		{"zero-quota", key + "total=0\r\n", Info{HasQuota: true}, nil},
		{"partial-valid", key + "upload=7; expire=bad\r\n", Info{Upload: 7, HasQuota: true}, nil},
		{"invalid", key + "broken\r\n", Info{}, fallback},
		{"first-valid", key + "invalid\r\n" + key + "total=22\r\n" + key + "download=9\r\n", Info{Total: 22, HasQuota: true}, nil},
		{"first-valid-zero", key + "expire=0\r\n" + key + "total=9\r\n", Info{}, nil},
		{"none-valid", key + "upload=-1\r\n" + key + "expire=9223372036854775808\r\n", Info{}, fallback},
	} {
		t.Run(tc.name, func(t *testing.T) { checkUserInfoComment(t, tc.headers, body, tc.header, tc.want) })
	}
}

func TestUserInfoCommentCallbacks(t *testing.T) {
	const user = commentField + "download=7\n"
	const interval = "// profile-update-interval: 2d\n"
	const extra = "# profile-title: Hidden\n# announce: hidden\n# support-url: https://help.example.test/\n# profile-web-page-url: https://web.example.test/\n# x-hwid-limit: 1\n"
	const both = user + interval
	const repeated = "Subscription-Userinfo: invalid\r\nSubscription-Userinfo: total=22\r\n"
	for _, tc := range []struct {
		name, headers, comments string
		userOpt, intervalOpt    bool
		header                  Info
		wantUser, wantInterval  bool
	}{
		{"both", "", both, true, true, Info{}, true, true},
		{"reverse", "", interval + user, true, true, Info{}, true, true},
		{"neither", "", both, false, false, Info{}, false, false},
		{"interval-only", "", both, false, true, Info{}, false, true},
		{"user-only", "", both, true, false, Info{}, true, false},
		{"user-header", "Subscription-Userinfo: total=88\r\n", both, true, true, Info{HasQuota: true, Total: 88}, false, true},
		{"interval-header", "Profile-Update-Interval: 24\r\nProfile-Title: Visible\r\n", both, true, true, Info{IntervalHours: 24, Title: "Visible"}, true, false},
		{"legacy-first-field", repeated, both, false, true, Info{}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := mixedReply(200, tc.headers, extra+tc.comments+commentServer, 0)
			var users []Info
			var hours []int
			if tc.userOpt {
				f.OnUserInfoComment = func(i Info) { users = append(users, i) }
			}
			if tc.intervalOpt {
				f.OnIntervalComment = func(h int) { hours = append(hours, h) }
			}
			a, err := f.Fetch(t.Context(), Request{URL: commentURL})
			if err != nil || a == nil || a.Info != tc.header || len(a.Entries) != 1 || !a.Entries[0].Check().Available() {
				t.Fatal("comments leaked into the HTTP answer or changed entries")
			}
			var wantUsers []Info
			var wantHours []int
			if tc.wantUser {
				wantUsers = []Info{{Download: 7, HasQuota: true}}
			}
			if tc.wantInterval {
				wantHours = []int{48}
			}
			if !slices.Equal(users, wantUsers) || !slices.Equal(hours, wantHours) {
				t.Fatal("independent comment callback count or value changed")
			}
		})
	}
}

func TestUserInfoCommentRejected(t *testing.T) {
	const comments = commentField + "total=42\n# profile-update-interval: 3\n"
	const body = comments + commentServer
	for _, tc := range []struct {
		name, headers, body string
		status, missing     int
		maxBytes            int64
		failure             FailureKind
	}{
		{"forbidden", "", body, 403, 0, 0, FailStatus},
		{"empty", "", comments, 200, 0, 0, ""},
		{"device-limit", "X-Hwid-Limit: 1\r\n", body, 200, 0, 0, ""},
		{"partial", "", body, 206, 0, 0, FailIncomplete},
		{"range", "Content-Range: bytes 0-5/99\r\n", body, 200, 0, 0, FailIncomplete},
		{"short", "", body, 200, 1, 0, FailIncomplete},
		{"too-large", "", body, 200, 0, int64(len(comments)), FailTooLarge},
		{"html", "", "<html>\n" + body, 200, 0, 0, FailWebPage},
		{"damaged-base64", "", base64.StdEncoding.EncodeToString([]byte(body)) + "!", 200, 0, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := mixedReply(tc.status, tc.headers, tc.body, tc.missing)
			f.MaxBytes = tc.maxBytes
			f.OnUserInfoComment = func(Info) { t.Error("unexpected quota on rejected response") }
			f.OnIntervalComment = func(int) { t.Error("unexpected schedule on rejected response") }
			a, err := f.Fetch(t.Context(), Request{URL: commentURL})
			var failure *FetchError
			if tc.failure == "" && err != nil || tc.failure != "" && (!errors.As(err, &failure) || failure.Kind != tc.failure) {
				t.Fatal("unexpected fetch result")
			}
			if a == nil || a.Status != tc.status || a.Info != (Info{DeviceLimit: tc.name == "device-limit"}) {
				t.Fatal("unexpected error metadata")
			}
			if tc.name == "device-limit" {
				if len(a.Entries) != 1 || !a.Entries[0].Check().Available() {
					t.Fatal("missing usable device limit fixture")
				}
			} else if len(a.Entries) != 0 {
				t.Fatal("unexpected entries")
			}
		})
	}
}
