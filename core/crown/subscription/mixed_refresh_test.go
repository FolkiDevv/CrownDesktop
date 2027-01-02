package subscription

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A literal '#' in a document is data. The two rows have different addresses
// after it in canonical JSON, even when the display name is the same.
const mixedA = `{"type":"socks","tag":"A","server":"a.example.test","server_port":1080,"username":"u","password":"demo#a"}`
const mixedB = `{"type":"socks","tag":"B","server":"b.example.test","server_port":1080,"username":"u","password":"demo#b"}`
const mixedX = `{"type":"future","tag":"X","extension":"value#x"}`
const mixedY = `{"type":"future","tag":"Y","extension":"value#y"}`

func TestMixedRefreshPersonalDocuments(t *testing.T) {
	for name, body := range map[string]string{
		"sing-box": "[" + mixedA + "," + mixedB + "," + mixedA + "]",
		"clash": `proxies:
  - {name: Same, type: socks5, server: a.example.test, port: 1080, username: u, password: "demo#a"}
  - {name: Same, type: socks5, server: b.example.test, port: 1080, username: u, password: "demo#b"}
  - {name: Same, type: socks5, server: a.example.test, port: 1080, username: u, password: "demo#a"}`,
	} {
		t.Run(name, func(t *testing.T) {
			u := Updater{Store: new(MemoryStore)}
			gid, ids, err := u.AddServers(t.Context(), Classify(body, SourceFile))
			if err != nil || len(ids) != 3 || ids[0] == ids[1] || ids[2] != ids[0] {
				t.Fatalf("distinct servers or exact duplicate misidentified, IDs %v", ids)
			}
			if u.Select(t.Context(), gid, ids[1]) != nil {
				t.Fatal("second server unavailable")
			}
		})
	}
}

// Exercise the real fetch path without opening a socket. A short HTTP body
// and a correctly framed 206 are two different kinds of incomplete answer.
func mixedReply(status int, headers, body string, missing int) *Fetcher {
	return &Fetcher{DialContext: func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			if _, err := http.ReadRequest(bufio.NewReader(server)); err == nil {
				fmt.Fprintf(server, "HTTP/1.1 %d %s\r\nContent-Length: %d\r\nConnection: close\r\n%s\r\n%s", status, http.StatusText(status), len(body)+missing, headers, body)
			}
		}()
		return client, nil
	}}
}

func TestMixedRefreshRestart(t *testing.T) {
	ctx := t.Context()
	first := time.Unix(1800000000, 0).UTC()
	u := Updater{Store: new(MemoryStore), Now: func() time.Time { return first }}
	own, personal, err := u.AddServers(ctx, Classify("socks5://own.example.test:1080#Personal", SourceText))
	if err != nil || len(personal) != 1 || u.Select(ctx, own, personal[0]) != nil {
		t.Fatal("personal server")
	}
	gid, err := u.Add(ctx, Classify("http://panel.example.test/list", SourceText))
	if err != nil {
		t.Fatal("subscription")
	}
	const full = "[" + mixedA + "," + mixedX + "," + mixedB + "," + mixedY + "]"
	u.Fetcher = mixedReply(200, "", full, 0)
	if r, err := u.Update(ctx, gid); err != nil || !r.Applied {
		t.Fatal("initial provider response")
	}
	initial, err := u.Store.Load(ctx)
	if err != nil || initial.Group(gid) == nil || len(initial.Group(gid).Records) != 4 {
		t.Fatal("initial records")
	}
	old := initial.Group(gid).Records
	if old[1].Reason == "" || old[3].Reason == "" || old[1].Check().Available() || old[3].Check().Available() || u.Select(ctx, gid, old[0].ID) != nil {
		t.Fatal("initial selection")
	}
	initial, err = u.Store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := json.Marshal(initial)
	if err != nil {
		t.Fatal(err)
	}

	const subset = "[" + mixedB + "," + mixedY + "]"
	const expiry = "Subscription-Userinfo: expire=1700000000\r\n"
	const line = "socks5://b.example.test:1080#B\n"
	const list = line + "socks5://a.example.test:1080#A\n"
	partial := fmt.Sprintf("Content-Range: bytes 0-%d/%d\r\n", len(line)-1, len(list))
	// Two disjoint ranges omit A. A line parser alone would accept B and C.
	const last = "socks5://c.example.test:1080#C\n"
	const part = "--parts\r\nContent-Type: text/plain\r\nContent-Range: bytes %d-%d/%d\r\n\r\n%s\r\n"
	const total = len(list) + len(last)
	multipart := fmt.Sprintf(part, 0, len(line)-1, total, line) +
		fmt.Sprintf(part, len(list), total-1, total, last) + "--parts--\r\n"
	if entries := ParseBody([]byte(multipart)); len(entries) != 2 || !entries[0].Check().Available() || !entries[1].Check().Available() {
		t.Fatal("multipart fixture must contain usable server lines")
	}
	for _, tc := range []struct {
		name    string
		fetcher *Fetcher
		notice  string
		failure FailureKind
		// Previous indices in new order for a complete, usable response.
		order []int
		lost  bool
	}{
		{"range", mixedReply(206, expiry+partial, line, 0), NoticeFetchFailed, FailIncomplete, nil, false},
		{"range-no-header", mixedReply(206, expiry, line, 0), NoticeFetchFailed, FailIncomplete, nil, false},
		{"range-200", mixedReply(200, expiry+partial, line, 0), NoticeFetchFailed, FailIncomplete, nil, false},
		{"multipart-200", mixedReply(200, expiry+"Content-Type: multipart/byteranges; boundary=\"parts\"\r\n", multipart, 0), NoticeFetchFailed, FailIncomplete, nil, false},
		{"delta", mixedReply(226, expiry+"IM: vcdiff\r\n", line, 0), NoticeFetchFailed, FailIncomplete, nil, false},
		{"short", mixedReply(200, expiry, line, len(list)-len(line)), NoticeFetchFailed, FailIncomplete, nil, false},
		{"empty", mixedReply(200, expiry, "", 0), NoticeEmpty, "", nil, false},
		{"unsupported", mixedReply(200, expiry, "["+mixedX+"]", 0), NoticeUnsupported, "", nil, false},
		{"limit", mixedReply(200, expiry+"X-Hwid-Limit: true\r\n", subset, 0), NoticeDeviceLimit, "", nil, false},
		{"forbidden", mixedReply(403, expiry+"X-Hwid-Max-Devices-Reached: true\r\n", "", 0), NoticeDeviceLimit, FailStatus, nil, false},
		{"limit-numeric", mixedReply(200, expiry+"X-Hwid-Limit: 1\r\n", subset, 0), NoticeDeviceLimit, "", nil, false},
		{"max-devices-numeric", mixedReply(200, expiry+"X-Hwid-Max-Devices-Reached: 1\r\n", subset, 0), NoticeDeviceLimit, "", nil, false},
		{"limit-repeated", mixedReply(200, expiry+"X-Hwid-Limit: false\r\nX-Hwid-Limit: TrUe\r\n", subset, 0), NoticeDeviceLimit, "", nil, false},
		{"limit-negative", mixedReply(200, expiry+"X-Hwid-Limit: 0\r\nX-Hwid-Max-Devices-Reached: 10\r\n", subset, 0), "", "", []int{2, 3}, true},
		{"forbidden-numeric", mixedReply(403, expiry+"X-Hwid-Limit: 1\r\n", subset, 0), NoticeDeviceLimit, FailStatus, nil, false},
		{"forbidden-max-devices", mixedReply(403, expiry+"X-Hwid-Max-Devices-Reached: 1\r\n", subset, 0), NoticeDeviceLimit, FailStatus, nil, false},
		{"forbidden-body", mixedReply(403, expiry, "Device limit reached", 0), NoticeDeviceLimit, FailStatus, nil, false},
		{"forbidden-generic", mixedReply(403, expiry, "Forbidden", 0), NoticeFetchFailed, FailStatus, nil, false},
		{"reordered", mixedReply(200, expiry, "["+mixedY+","+mixedB+","+mixedX+","+mixedA+"]", 0), "", "", []int{3, 2, 1, 0}, false},
		{"removed", mixedReply(200, expiry, subset, 0), "", "", []int{2, 3}, true},
	} {
		for _, mode := range []string{"manual", "scheduled"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				var state State
				store := new(MemoryStore)
				if json.Unmarshal(saved, &state) != nil || store.Save(ctx, state) != nil {
					t.Fatal("restore")
				}
				now := first.Add(DefaultInterval)
				updater := Updater{Store: store, Fetcher: tc.fetcher, Now: func() time.Time { return now }}
				var report Report
				if mode == "manual" {
					r, err := updater.Update(ctx, gid)
					if err != nil {
						t.Fatal(err)
					}
					report = r
				} else {
					calls := 0
					s := Scheduler{Updater: &updater, Now: updater.Now, OnReport: func(r Report) {
						calls++
						report = r
					}}
					wait, err := s.RunOnce(ctx)
					if err != nil || calls != 1 || tc.order == nil && wait != RetryAfter {
						t.Fatalf("scheduler calls %d, wait %v, error %v", calls, wait, err)
					}
				}
				if report.GroupID != gid || report.Applied != (tc.order != nil) || report.SelectionLost != tc.lost || report.Notice != tc.notice || report.Failure != tc.failure {
					t.Fatalf("applied=%t lost=%t notice=%q failure=%q", report.Applied, report.SelectionLost, report.Notice, report.Failure)
				}
				if tc.failure == FailStatus && (report.Status != 403 || report.Received != 0) {
					t.Fatal("forbidden response changed status or exposed server entries")
				}
				if tc.notice == NoticeDeviceLimit && tc.failure == "" && (report.Status != 200 || report.Received != 2) {
					t.Fatal("device limit lost the received count in the fetch report")
				}
				current, err := store.Load(ctx)
				if err != nil || len(current.Groups) != len(initial.Groups) || !reflect.DeepEqual(current.OwnGroup(), initial.OwnGroup()) || current.NextID != initial.NextID {
					t.Fatal("personal records, selection or ID allocator changed")
				}
				g := current.Group(gid)
				if g == nil || g.Info.Expire != 1700000000 || g.Info.DeviceLimit != (tc.notice == NoticeDeviceLimit) || g.Notice != tc.notice || g.Failure != tc.failure {
					t.Fatal("missing provider metadata")
				}
				if tc.order == nil {
					if !reflect.DeepEqual(g.Records, old) || g.Selected != old[0].ID || g.UpdatedAt != first || g.TriedAt != now || NextUpdate(*g, 0) != now.Add(RetryAfter) {
						t.Fatal("failed refresh changed working group or retry")
					}
					return
				}
				if len(g.Records) != len(tc.order) || g.UpdatedAt != now || !g.TriedAt.IsZero() {
					t.Fatal("unexpected applied state")
				}
				for i, j := range tc.order {
					if !reflect.DeepEqual(g.Records[i], old[j]) {
						t.Errorf("record %d has ID %d, want %d", i, g.Records[i].ID, old[j].ID)
					}
				}
				wantSelected := old[0].ID
				if tc.lost {
					wantSelected = 0
				}
				if g.Selected != wantSelected {
					t.Fatal("selection moved")
				}
			})
		}
	}
}

// A 403 may identify the limit in a short text response. No part of an
// error body should become subscription data, metadata or an error message.
func TestDeviceLimitErrorBody(t *testing.T) {
	const marker = "Device limit reached"
	const tail = "\n# profile-update-interval: 3\nsocks5://node.example.test:1080#private-name\n"
	endingAt := func(n int) string { return strings.Repeat("x", n-len(marker)) + marker }
	for _, tc := range []struct {
		name     string
		status   int
		maxBytes int64
		body     string
		limit    bool
	}{
		{"at-prefix-end", 403, 0, endingAt(4096), true},
		{"past-prefix-end", 403, 0, endingAt(4097), false},
		{"at-smaller-limit", 403, 64, endingAt(64), true},
		{"past-smaller-limit", 403, 64, endingAt(65), false},
		{"different-case", 403, 0, "device limit reached", false},
		{"missing-header", 403, 0, "HWID header required", false},
		{"other-status", 401, 0, marker, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := mixedReply(tc.status, "", tc.body+tail, 0)
			f.MaxBytes = tc.maxBytes
			f.OnIntervalComment = func(int) { t.Error("interval callback on HTTP error") }
			a, err := f.Fetch(t.Context(), Request{URL: "http://panel.example.test/list?token=test-only"})
			want := &FetchError{Kind: FailStatus, Status: tc.status}
			if tc.name == "missing-header" {
				want.cause = errDeviceRequired
			}
			if !reflect.DeepEqual(err, want) || err.Error() != want.Error() {
				t.Fatal("expected a status-only fetch error")
			}
			if a == nil || a.Status != tc.status || a.Host != "panel.example.test" || len(a.Entries) != 0 || a.Info != (Info{DeviceLimit: tc.limit}) {
				t.Fatal("unexpected response data or device limit")
			}
		})
	}
}

func TestDeviceLimitStalledBody(t *testing.T) {
	for _, tc := range []struct {
		name, headers string
		limit         bool
	}{
		{"no-marker", "", false},
		{"known-from-header", "X-Hwid-Limit: 1\r\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			readBody := make(chan bool, 1)
			f := Fetcher{
				Timeout: 6 * time.Second,
				DialContext: func(context.Context, string, string) (net.Conn, error) {
					client, server := net.Pipe()
					go func() {
						defer server.Close()
						if _, err := http.ReadRequest(bufio.NewReader(server)); err != nil {
							return
						}
						if _, err := fmt.Fprintf(server, "HTTP/1.1 403 Forbidden\r\nContent-Length: 100\r\nConnection: close\r\n%s\r\n", tc.headers); err != nil {
							return
						}
						// net.Pipe is synchronous. Only a separate read after the
						// headers can consume this byte. Stall until the peer closes.
						n, _ := server.Write([]byte("x"))
						if n != 0 {
							var buf [1]byte
							_, _ = server.Read(buf[:])
						}
						readBody <- n != 0
					}()
					return client, nil
				},
			}
			start := time.Now()
			a, err := f.Fetch(t.Context(), Request{URL: "http://panel.example.test/list"})
			if time.Since(start) >= 3*time.Second {
				t.Fatal("stalled error body consumed the fetch timeout")
			}
			if !reflect.DeepEqual(err, &FetchError{Kind: FailStatus, Status: 403}) || a == nil || a.Status != 403 || a.Info.DeviceLimit != tc.limit || len(a.Entries) != 0 {
				t.Fatal("stalled body changed the HTTP error or limit")
			}
			select {
			case read := <-readBody:
				if wantRead := tc.headers == ""; read != wantRead {
					t.Fatal("fallback should only read when the header has not signalled a limit")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("stalled pipe did not close")
			}
		})
	}
}
