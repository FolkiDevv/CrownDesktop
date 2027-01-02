package subscription

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"testing"
)

func TestPartialResponseFields(t *testing.T) {
	const body = "# profile-update-interval: 3\nsocks5://b.example.test:1080#B\n"
	const announce = "Trailer: Content-Range\r\n"
	partial := fmt.Sprintf("Content-Range: bytes 0-%d/%d\r\n", len(body)-1, 2*len(body))
	for _, tc := range []struct {
		name             string
		status           int
		headers, trailer string
		failure          FailureKind
	}{
		{"after EOF", 200, announce, partial, FailIncomplete},
		{"declared but absent", 200, announce, "", ""},
		{"second content type", 200, "Content-Type: text/plain\r\nContent-Type: MuLtIpArT/ByTeRaNgEs ; BoUnDaRy=\"parts\"\r\n", "", FailIncomplete},
		{"empty range", 200, "Content-Range:\r\n", "", FailIncomplete},
		{"forbidden", 403, partial + "X-Hwid-Limit: true\r\n", "", FailStatus},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A declared trailer initially has nil values. Only the actual field
			// after the last chunk should invalidate an otherwise usable answer.
			calls, hours := 0, 12
			f := Fetcher{
				OnIntervalComment: func(h int) { calls++; hours = h },
				DialContext: func(context.Context, string, string) (net.Conn, error) {
					client, server := net.Pipe()
					go func() {
						defer server.Close()
						if _, err := http.ReadRequest(bufio.NewReader(server)); err == nil {
							fmt.Fprintf(server, "HTTP/1.1 %d %s\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n%s\r\n%x\r\n%s\r\n0\r\n%s\r\n", tc.status, http.StatusText(tc.status), tc.headers, len(body), body, tc.trailer)
						}
					}()
					return client, nil
				},
			}
			answer, err := f.Fetch(t.Context(), Request{URL: "http://panel.example.test/list"})
			if answer == nil || answer.Status != tc.status || answer.Info.DeviceLimit != (tc.status == 403) {
				t.Fatal("lost response status or device limit")
			}
			if tc.failure == "" {
				if err != nil || len(answer.Entries) != 1 || !answer.Entries[0].Check().Available() || calls != 1 || hours != 3 {
					t.Fatal("trailer declaration alone blocked a complete update")
				}
				return
			}
			var failure *FetchError
			if !errors.As(err, &failure) || failure.Kind != tc.failure || failure.Status != tc.status || len(answer.Entries) != 0 || calls != 0 || hours != 12 {
				t.Fatal("wrong failure or partial body reached the subscription parser")
			}
		})
	}
}
