package subscription

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

const refusalURL = "http://panel.example.test/list?token=private-value"
const refusalList = "# profile-update-interval: 3\n// subscription-userinfo: total=222\nsocks5://new.example.test:1080#New"
const refusalHeaders = "Profile-Title: private-title\r\nAnnounce: private-message\r\nSubscription-Userinfo: upload=1; total=6\r\n"

func TestDeviceRefusalFetch(t *testing.T) {
	const blocked = "X-Hwid-Blocked: 0\r\nx-hwid-blocked: \tTrUE \r\n"
	const required = "X-Hwid-Not-Supported: false\r\nX-Hwid-Not-Supported: 1\r\n"
	const active = "X-Hwid-Active: false\r\nX-Hwid-Active: true\r\n"
	const limit = "X-Hwid-Limit: 1\r\n"
	for _, tc := range []struct {
		name          string
		status        int
		headers, body string
		kind          FailureKind
		notice        string
	}{
		{"blocked", 200, blocked, refusalList, FailDeviceBlocked, NoticeDeviceBlocked},
		{"required", 200, required, refusalList, FailDeviceRequired, NoticeDeviceRequired},
		{"placeholder", 200, "X-Hwid-Blocked: 1\r\n", "socks5://127.0.0.1:1#private", FailDeviceBlocked, NoticeDeviceBlocked},
		{"blocked-wins", 200, limit + required + blocked, refusalList, FailDeviceBlocked, NoticeDeviceBlocked},
		{"required-wins", 200, limit + required, refusalList, FailDeviceRequired, NoticeDeviceRequired},
		{"active-400", 400, active, refusalList, FailStatus, NoticeDeviceRequired},
		{"active-499", 499, "X-Hwid-Active: 1\r\n", refusalList, FailStatus, NoticeDeviceRequired},
		{"blocked-403", 403, active + limit + blocked, "HWID header required", FailStatus, NoticeDeviceBlocked},
		{"required-403", 403, required + limit, "Device limit reached", FailStatus, NoticeDeviceRequired},
		{"required-body", 403, "", "private-text HWID header required\n" + refusalList, FailStatus, NoticeDeviceRequired},
		{"blocked-503", 503, blocked, refusalList, FailStatus, NoticeDeviceBlocked},
		{"required-500", 500, "X-Hwid-Not-Supported: TrUe\r\n", refusalList, FailStatus, NoticeDeviceRequired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := tc.headers
			if tc.name != "blocked" && tc.name != "required" {
				headers += refusalHeaders
			}
			f := mixedReply(tc.status, headers, tc.body, 0)
			f.OnIntervalComment = func(int) { t.Error("interval callback on refusal") }
			f.OnUserInfoComment = func(Info) { t.Error("quota callback on refusal") }
			a, err := f.Fetch(t.Context(), Request{URL: refusalURL})
			var fe *FetchError
			if !errors.As(err, &fe) || fe.Status != tc.status || fe.Kind != tc.kind ||
				err.Error() != (&FetchError{Kind: tc.kind, Status: tc.status}).Error() {
				t.Fatal("wrong public error")
			}
			if a == nil || a.Status != tc.status || a.Host != "panel.example.test" || a.Info != (Info{}) || len(a.Entries) != 0 {
				t.Fatal("refusal exposed panel data")
			}
			if d := Decide(nil, a, err); d.Apply || d.Notice != tc.notice {
				t.Fatal("refusal applied or misclassified")
			}
		})
	}
}

func TestDeviceRefusalBounds(t *testing.T) {
	const marker = "HWID header required"
	endingAt := func(n int) string { return strings.Repeat("x", n-len(marker)) + marker + "\n" + refusalList }
	for _, tc := range []struct {
		name          string
		status        int
		headers, body string
		maxBytes      int64
		notice        string
	}{
		{"prefix", 403, "", endingAt(4096), 0, NoticeDeviceRequired},
		{"past-prefix", 403, "", endingAt(4097), 0, NoticeFetchFailed},
		{"custom-bound", 403, "", endingAt(48), 48, NoticeDeviceRequired},
		{"past-custom", 403, "", endingAt(49), 48, NoticeFetchFailed},
		{"small-bound", 403, "", marker, 1, NoticeFetchFailed},
		{"case", 403, "", "hwid header required", 0, NoticeFetchFailed},
		{"other-status", 401, "", marker, 0, NoticeFetchFailed},
		{"active-500", 500, "X-Hwid-Active: 1\r\n", marker, 0, NoticeFetchFailed},
		{"limit-only", 403, "X-Hwid-Limit: true\r\n", refusalList, 0, NoticeDeviceLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := mixedReply(tc.status, tc.headers, tc.body, 0)
			f.MaxBytes = tc.maxBytes
			a, err := f.Fetch(t.Context(), Request{URL: refusalURL})
			var fe *FetchError
			if !errors.As(err, &fe) || fe.Status != tc.status || fe.Kind != FailStatus || a == nil || len(a.Entries) != 0 {
				t.Fatal("HTTP status or error body handling changed")
			}
			if d := Decide(nil, a, err); d.Apply || d.Notice != tc.notice {
				t.Fatal("wrong marker boundary")
			}
		})
	}
	f := mixedReply(200, "X-Hwid-Active: 1\r\nX-Hwid-Blocked: trueish\r\nX-Hwid-Not-Supported: 01\r\n", marker+"\n"+refusalList, 0)
	if a, err := f.Fetch(t.Context(), Request{URL: refusalURL}); err != nil || len(a.Entries) != 1 || !Decide(nil, a, err).Apply {
		t.Fatal("active 200 or non-flag rejected")
	}
}

func TestDeviceRefusalPreservesGroup(t *testing.T) {
	for _, tc := range []struct {
		name          string
		status        int
		headers, body string
		failure       FailureKind
		notice        string
	}{
		{"blocked", 200, "X-Hwid-Blocked: 1\r\n", refusalList, FailDeviceBlocked, NoticeDeviceBlocked},
		{"required", 200, "X-Hwid-Not-Supported: true\r\n", "socks5://127.0.0.1:1#placeholder", FailDeviceRequired, NoticeDeviceRequired},
		{"active", 401, "X-Hwid-Active: true\r\n", refusalList, FailStatus, NoticeDeviceRequired},
		{"body", 403, "", "HWID header required", FailStatus, NoticeDeviceRequired},
	} {
		for _, stage := range []string{"initial", "refresh"} {
			t.Run(tc.name+"/"+stage, func(t *testing.T) {
				ctx := t.Context()
				now := time.Unix(1800000000, 0).UTC()
				store := new(MemoryStore)
				u := Updater{Store: store, Now: func() time.Time { return now }}
				id, err := u.Add(ctx, Classify(refusalURL, SourceText))
				if err != nil {
					t.Fatal("fixture group")
				}
				if stage == "refresh" {
					u.Fetcher = mixedReply(200, "Subscription-Userinfo: total=900; expire=1900000000\r\nAnnounce: old\r\n",
						"socks5://old.example.test:1080#Old", 0)
					report, err := u.Update(ctx, id)
					s, loadErr := store.Load(ctx)
					if err != nil || !report.Applied || loadErr != nil || len(s.Groups) != 1 || len(s.Groups[0].Records) != 1 ||
						u.Select(ctx, id, s.Groups[0].Records[0].ID) != nil {
						t.Fatal("fixture selection")
					}
				}
				before, err := store.Load(ctx)
				if err != nil {
					t.Fatal("fixture snapshot")
				}
				now = now.Add(time.Hour)
				u.Fetcher = mixedReply(tc.status, refusalHeaders+tc.headers, tc.body, 0)
				report, err := u.Update(ctx, id)
				want := Report{GroupID: id, Notice: tc.notice, Failure: tc.failure, Status: tc.status}
				if err != nil || !reflect.DeepEqual(report, want) {
					t.Fatal("refusal changed update report")
				}
				g := before.Group(id)
				g.Notice, g.Failure, g.TriedAt = tc.notice, tc.failure, now
				if after, err := store.Load(ctx); err != nil || !reflect.DeepEqual(before, after) {
					t.Fatal("refusal changed metadata, selection, records or identifiers")
				}
			})
		}
	}
}

// A partial marker must not require keeping the connection open. No listener,
// OS interface or external endpoint participates in either request.
func TestDeviceRefusalSplitAndCancel(t *testing.T) {
	for _, mode := range []string{"split", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan bool, 1)
			f := Fetcher{DialContext: func(context.Context, string, string) (net.Conn, error) {
				client, server := net.Pipe()
				go func() {
					defer server.Close()
					ok := false
					defer func() { done <- ok }()
					server.SetDeadline(time.Now().Add(3 * time.Second))
					if _, err := http.ReadRequest(bufio.NewReader(server)); err != nil {
						return
					}
					if _, err := io.WriteString(server, "HTTP/1.1 403 Forbidden\r\nContent-Length: 100\r\nConnection: close\r\n\r\n"); err != nil {
						return
					}
					if _, err := io.WriteString(server, "HWID header "); err != nil {
						return
					}
					if mode == "cancel" {
						cancel()
					} else if _, err := io.WriteString(server, "required"); err != nil {
						return
					}
					var buf [1]byte
					_, err := server.Read(buf[:])
					ok = err == io.EOF
				}()
				return client, nil
			}}
			a, err := f.Fetch(ctx, Request{URL: refusalURL})
			want := NoticeDeviceRequired
			if mode == "cancel" {
				want = NoticeFetchFailed
			}
			if a == nil || a.Status != 403 || err == nil || Decide(nil, a, err).Notice != want {
				t.Fatal("wrong split or interrupted response")
			}
			select {
			case ok := <-done:
				if !ok {
					t.Fatal("fixture did not observe a closed pipe")
				}
			case <-time.After(4 * time.Second):
				t.Fatal("fixture did not finish")
			}
		})
	}
}
