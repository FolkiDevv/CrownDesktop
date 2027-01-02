package subscription

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestFetchPipeTimeoutAndCancel(t *testing.T) {
	for _, mode := range []string{"deadline", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				client, peer := net.Pipe()
				defer client.Close()
				defer peer.Close()
				var dials atomic.Int32
				f := Fetcher{
					Timeout: time.Second,
					DialContext: func(context.Context, string, string) (net.Conn, error) {
						if dials.Add(1) != 1 {
							return nil, net.ErrClosed
						}
						return client, nil
					},
				}
				// Stall after a complete request. The transport must close its
				// own end on timeout or cancellation, before our cleanup runs.
				closed := make(chan bool, 1)
				go func() {
					req, err := http.ReadRequest(bufio.NewReader(peer))
					if err != nil {
						closed <- false
						return
					}
					defer req.Body.Close()
					if mode == "cancel" {
						cancel()
					}
					var buf [1]byte
					_, err = peer.Read(buf[:])
					closed <- err == io.EOF
				}()
				answer, err := f.Fetch(ctx, Request{URL: "http://panel.example.test/list?token=pipe-private"})
				kind, cause := FailTimeout, context.DeadlineExceeded
				if mode == "cancel" {
					kind, cause = FailCanceled, context.Canceled
				}
				var failure *FetchError
				if answer != nil || !errors.As(err, &failure) || failure.Kind != kind || !errors.Is(err, cause) ||
					dials.Load() != 1 || strings.Contains(err.Error(), "pipe-private") {
					t.Fatal("wrong fetch result, retry or exposed URL")
				}
				select {
				case ok := <-closed:
					if !ok {
						t.Fatal("request incomplete or pipe not closed by transport")
					}
				case <-time.After(2 * time.Second):
					t.Fatal("fetch left an open pipe")
				}
			})
		})
	}
}

func TestFetchProxyRequiredNoDial(t *testing.T) {
	for _, mode := range []string{"missing", "direct"} {
		t.Run(mode, func(t *testing.T) {
			var dials atomic.Int32
			f := Fetcher{
				RequireProxy: true,
				DialContext: func(context.Context, string, string) (net.Conn, error) {
					dials.Add(1)
					return nil, net.ErrClosed
				},
			}
			if mode == "direct" {
				f.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
			}
			answer, err := f.Fetch(t.Context(), Request{URL: "http://panel.example.test/list?token=proxy-private"})
			var failure *FetchError
			if answer != nil || !errors.As(err, &failure) || failure.Kind != FailProxyRequired ||
				dials.Load() != 0 || strings.Contains(err.Error(), "proxy-private") {
				t.Fatal("required proxy bypassed or URL exposed")
			}
		})
	}
}
