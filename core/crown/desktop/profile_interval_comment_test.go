package desktop

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/subscription"
)

// Exercise the actual fetcher and the SQLite owner without a listener.
func intervalReply(f *subscription.Fetcher, status int, headers, body string) *atomic.Int32 {
	calls := new(atomic.Int32)
	f.DialContext = func(context.Context, string, string) (net.Conn, error) {
		c, p := net.Pipe()
		go func() {
			defer p.Close()
			p.SetDeadline(time.Now().Add(3 * time.Second))
			req, err := http.ReadRequest(bufio.NewReader(p))
			if err != nil {
				return
			}
			req.Body.Close()
			calls.Add(1)
			fmt.Fprintf(p, "HTTP/1.1 %d Reply\r\n%sContent-Length: %d\r\nConnection: close\r\n\r\n%s", status, headers, len(body), body)
		}()
		return c, nil
	}
	return calls
}

func TestIntervalComment(t *testing.T) {
	const line = "# profile-update-interval: 3\n"
	const plain = line + libA
	const header = "Profile-Update-Interval: 8\r\n"
	const alternate = "X-Profile-Update-Interval: 7\r\n"
	blob := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	wrapped := blob(plain)
	atEnd := strings.Repeat(" ", 16384-len(line)) + line
	for _, tc := range []struct {
		name, headers, body string
		hours               int
	}{
		{"plain", "", plain, 3},
		{"slash", "", " // note\r\n\r\n // PROFILE-UPDATE-INTERVAL : '2D'\r\n" + libA, 48},
		{"bom", "", "\ufeff# profile-update-interval: 7230s\n" + libA, 2},
		{"base64", "", wrapped, 3},
		{"wrapped", "", wrapped[:8] + " \t\r\n" + wrapped[8:], 3},
		{"urlSafeRaw", "", base64.RawURLEncoding.EncodeToString([]byte("# ~~~\n" + plain)), 3},
		{"firstValid", "", "# profile-update-interval: bad\n" + line + "// profile-update-interval: 8\n" + libA, 3},
		{"primary", header + alternate, plain, 8},
		{"secondary", alternate, wrapped, 7},
		{"invalidHeader", "Profile-Update-Interval: -1\r\n", plain, 3},
		{"badPrimary", "Profile-Update-Interval: broken\r\n" + alternate, plain, 3},
		{"zero", "", "# profile-update-interval: 0\n" + libA, 0},
		{"negative", "", "# profile-update-interval: -2\n" + libA, 0},
		{"fraction", "", "# profile-update-interval: 1.5\n" + libA, 0},
		{"overflow", "", "# profile-update-interval: 9223372036854775808\n" + libA, 0},
		{"clamp", "", "# profile-update-interval: 9223372036854775807d\n" + libA, 8784},
		{"minimum", "", "# profile-update-interval: 1s\n" + libA, 1},
		{"bare", "", "profile-update-interval: 3\n" + libA, 0},
		{"suffix", "", "# profile-update-interval-extra: 3\n" + libA, 0},
		{"unrelated", "", "# profile-title: hidden\n# profile-update-interval: 3;other\n" + libA, 0},
		{"afterCR", "", "# note\r" + libA + "\r" + line, 0},
		{"badKey", "", "# x-profile-update-interval: 3\n" + libA, 0},
		{"afterLink", "", libA + "\n" + line, 0},
		{"afterText", "", "text\n" + plain, 0},
		{"afterEncodedLink", "", blob(libA + "\n" + line), 0},
		{"completeBoundary", "", atEnd + libA, 3},
		{"cutNumber", "", strings.TrimSuffix(atEnd, "\n") + "45\n" + libA, 0},
		{"beyond", "", "#" + strings.Repeat("x", 16383) + "\n" + plain, 0},
		{"encodedCut", "", blob(strings.Repeat(" ", 12288-len(line)+1) + strings.TrimSuffix(line, "\n") + "45\n" + libA), 0},
		{"encodedBeyond", "", blob("#" + strings.Repeat("x", 12300) + "\n" + plain), 0},
		{"encodedPrefixOnly", "", blob(line+strings.Repeat("a", 13000)) + "\n" + libA, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _ := eligibilityOwner(t)
			count := intervalReply(&w.source.library.options.Fetcher, 200, tc.headers, tc.body)
			importText(t, w, ownerURL)
			g := ownerState(t, w).Groups[0]
			if count.Load() != 1 || g.Info.IntervalHours != tc.hours {
				t.Fatalf("expected %d hours, received %d", tc.hours, g.Info.IntervalHours)
			}
			if g.IntervalHours != 0 || len(g.Records) != 1 || g.Records[0].Raw != libA || g.Info.Title != "" || g.UserAgent != "" || w.peer != nil || len(w.list.requestIdentities) != 0 {
				t.Fatal("unrelated change")
			}
		})
	}
}

func TestIntervalCommentRejected(t *testing.T) {
	const line = "# profile-update-interval: 4\n"
	for _, tc := range []struct {
		name, headers, body  string
		status, limit, hours int
	}{
		{"status", "", line + libA, 403, 0, 0},
		{"statusWithHeader", "Profile-Update-Interval: 6\r\n", line + libA, 403, 0, 6},
		{"empty", "", line, 200, 0, 0},
		{"device", "X-Hwid-Limit: true\r\n", line + libA, 200, 0, 0},
		{"unsupported", "", line + "anytls://example.test:443", 200, 0, 0},
		{"tooLarge", "", line + libA, 200, len(line), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _ := eligibilityOwner(t)
			importText(t, w, ownerURL)
			before := ownerState(t, w).Groups[0]
			fetcher := &w.source.library.options.Fetcher
			fetcher.MaxBytes = int64(tc.limit)
			count := intervalReply(fetcher, tc.status, tc.headers, tc.body)
			eligibilityManual(t, w)
			importWait(t, w)
			g := ownerState(t, w).Groups[0]
			if count.Load() != 1 || g.Info.IntervalHours != tc.hours || g.TriedAt.IsZero() || !g.UpdatedAt.Equal(before.UpdatedAt) || !reflect.DeepEqual(g.Records, before.Records) {
				t.Fatal("rejected response changed scheduling or entries")
			}
		})
	}
}

func TestIntervalCommentOwner(t *testing.T) {
	w, stub := parameterFixture(t)
	ctx := t.Context()
	token := parameterToken(t, w)
	providerSend(t, w, "save_source_parameters", parameterEdit{token, "keep", "", 6})
	parameterFinish(t, w, true)
	if stub.calls.Load() != 1 || w.refresh != nil {
		t.Fatal("implicit refresh")
	}
	f := &w.source.library.options.Fetcher
	count := intervalReply(f, 200, "", "# profile-update-interval: 2\n"+libA)
	eligibilityManual(t, w)
	importWait(t, w)
	g := ownerState(t, w).Groups[0]
	if count.Load() != 1 || w.refresh != nil || g.IntervalHours != 6 || g.Info.IntervalHours != 2 || subscription.NextUpdate(g, 24*time.Hour) != g.UpdatedAt.Add(6*time.Hour) {
		t.Fatal("manual refresh changed override or global Off")
	}
	p := providerPages(t, w).Parameters
	if p == nil || p.Hours != 6 || p.Provider != 2 {
		t.Fatal("parameter projection")
	}
	providerSend(t, w, "save_source_parameters", parameterEdit{p.Token, "keep", "", 0})
	parameterFinish(t, w, true)
	if w.refresh != nil || count.Load() != 1 {
		t.Fatal("inheritance started work")
	}
	w.preferences.current.RefreshHours = 12
	w.preferences.desired = w.preferences.current
	w.scheduleRefresh(ctx)
	if w.refresh == nil || w.due != g.ID {
		t.Fatal("missing scheduled target")
	}
	count = intervalReply(f, 200, "", base64.StdEncoding.EncodeToString([]byte("// profile-update-interval: 5h\n"+libA)))
	w.startDue(ctx)
	r := eligibilityResult(t, w)
	w.finishImport(ctx, r)
	g = ownerState(t, w).Groups[0]
	if r.err != nil || !r.automatic || count.Load() != 1 || g.IntervalHours != 0 || g.Info.IntervalHours != 5 || subscription.NextUpdate(g, 12*time.Hour) != g.UpdatedAt.Add(5*time.Hour) {
		t.Fatal("timer did not inherit")
	}
	dir := w.source.systemDir
	if w.source.DB.Close() != nil {
		t.Fatal("close")
	}
	next := clientFixture(t, dir)
	state := ownerState(t, next)
	if state.Version != 1 || !reflect.DeepEqual(g, state.Groups[0]) || next.refresh != nil {
		t.Fatal("v1 reopen")
	}
}

func TestIntervalCommentDefaultFetcher(t *testing.T) {
	f := subscription.Fetcher{}
	for _, body := range []string{"# profile-update-interval: 3\n" + libA, base64.StdEncoding.EncodeToString([]byte("# profile-update-interval: 3\n" + libA))} {
		count := intervalReply(&f, 200, "", body)
		a, err := f.Fetch(t.Context(), subscription.Request{URL: ownerURL})
		if err != nil || count.Load() != 1 || a.Info.IntervalHours != 0 || len(a.Entries) != 1 || !reflect.DeepEqual(a.Entries, subscription.ParseBody([]byte(body))) {
			t.Fatal("shared caller changed")
		}
	}
}

// A first import can keep unavailable entries with a notice. That is not
// authorization to schedule based on a comment in the rejected list.
func TestIntervalCommentNotice(t *testing.T) {
	for _, tc := range []struct{ name, header, body, notice string }{
		{"disabled", "X-Hwid-Limit: true\r\n", libA, subscription.NoticeDeviceLimit},
		{"unsupported", "", "anytls://example.test:443", subscription.NoticeUnsupported},
		{"placeholder", "", strings.Replace(libA, "one.example.test:4888", "0.0.0.0:1", 1), subscription.NoticePlaceholders},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _ := eligibilityOwner(t)
			count := intervalReply(&w.source.library.options.Fetcher, 200, tc.header, "# profile-update-interval: 9\n"+tc.body)
			importText(t, w, ownerURL)
			g := ownerState(t, w).Groups[0]
			if count.Load() != 1 || g.Info.IntervalHours != 0 || len(g.Records) != 1 || g.Notice != tc.notice {
				t.Fatal("notice-only import changed")
			}
		})
	}
}
