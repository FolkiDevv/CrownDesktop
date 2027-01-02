package subscription

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"testing"
)

func TestFetchRedirectOriginHeaders(t *testing.T) {
	const home = "panel.example.test"
	const body = "socks5://node.example.test:1080#Node\n"
	identity := http.Header{
		"X-Hwid":         {"synthetic-device"},
		"X-Device-Os":    {"synthetic-platform"},
		"X-Ver-Os":       {"test-version"},
		"X-Device-Model": {"test-model"},
	}
	for _, tc := range []struct {
		name, away, agent string
		restricted        bool
	}{
		{"restricted-port", home + ":8080", "Private/test", true},
		{"restricted-host", "other.example.test", "Private/test", true},
		{"generic-port", home + ":8080", "Generic/test", false},
		{"generic-host", "other.example.test", "Generic/test", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Returning to the original authority must not reattach the initial
			// headers that net/http copies afresh on each redirect.
			hops := []struct {
				target  string
				private bool
			}{
				{home + "/start?token=test-only", true},
				{home + ":80/explicit", true},
				{home + "/implicit", true},
				{tc.away + "/away", false},
				{home + "/return", false},
				{home + ":80/list", false},
			}
			next := make(map[string]string)
			for i := 1; i < len(hops); i++ {
				next[hops[i-1].target] = hops[i].target
			}
			seen := make(chan *http.Request, len(hops))
			f := Fetcher{
				RestrictUserAgent: tc.restricted,
				MaxRedirects:      len(hops) - 1,
				DialContext: func(context.Context, string, string) (net.Conn, error) {
					client, server := net.Pipe()
					go func() {
						defer server.Close()
						r, err := http.ReadRequest(bufio.NewReader(server))
						if err != nil {
							return
						}
						seen <- r
						if to := next[r.Host+r.RequestURI]; to != "" {
							fmt.Fprintf(server, "HTTP/1.1 302 Found\r\nLocation: http://%s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", to)
						} else {
							fmt.Fprintf(server, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
						}
					}()
					return client, nil
				},
			}
			req := Request{URL: "http://" + hops[0].target, UserAgent: tc.agent, Identity: identity.Clone()}
			// Reuse both inputs to catch state leaking between independent fetches.
			for attempt := 1; attempt <= 2; attempt++ {
				a, err := f.Fetch(t.Context(), req)
				if err != nil || a == nil || a.Host != home || a.Status != http.StatusOK ||
					len(a.Entries) != 1 || !a.Entries[0].Check().Available() || !Decide(nil, a, nil).Apply {
					t.Fatalf("fetch %d: complete redirected subscription not accepted", attempt)
				}
				if len(seen) != len(hops) {
					t.Fatalf("fetch %d: unexpected request count", attempt)
				}
				for i, hop := range hops {
					r := <-seen
					if r.Host+r.RequestURI != hop.target || len(r.Header.Values("Referer")) != 0 {
						t.Errorf("fetch %d hop %d: wrong destination or Referer present", attempt, i)
					}
					want := tc.agent
					if tc.restricted && !hop.private {
						want = DefaultUserAgent
					}
					if !slices.Equal(r.Header.Values("User-Agent"), []string{want}) {
						t.Errorf("fetch %d hop %d: wrong user agent", attempt, i)
					}
					for name, values := range identity {
						if !hop.private {
							values = nil
						}
						if !slices.Equal(r.Header.Values(name), values) {
							t.Errorf("fetch %d hop %d: wrong identity policy for %s", attempt, i, name)
						}
					}
				}
			}
		})
	}
}

func TestHeaderOrigin(t *testing.T) {
	parse := func(t *testing.T, raw string) *url.URL {
		t.Helper()
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal("invalid origin fixture")
		}
		return u
	}
	for _, tc := range []struct {
		name, from, to string
		same           bool
	}{
		{"https default", "https://panel.test/a", "https://panel.test:443/b", true},
		{"http default", "http://panel.test", "http://panel.test:80", true},
		{"scheme change", "http://panel.test:443", "https://panel.test:443", false},
		{"padded default", "https://panel.test", "https://panel.test:00443", true},
		{"padded custom", "http://panel.test:08080", "http://panel.test:8080", true},
		{"distinct port", "https://panel.test", "https://panel.test:8443", false},
		{"zero port", "http://panel.test", "http://panel.test:000", false},
		{"ASCII case", "https://Panel.TEST", "https://panel.test", true},
		{"matching zone", "http://[fe80::1%25eth0]", "http://[fe80::1%25eth0]:80", true},
		{"zone case", "http://[fe80::1%25eth0]", "http://[fe80::1%25ETH0]", false},
		{"different zone", "http://[fe80::1%25eth0]", "http://[fe80::1%25eth1]", false},
		{"Unicode exact", "https://пример.test", "https://пример.test:443", true},
		{"Unicode case", "https://пример.test", "https://Пример.test", false},
		{"Unicode and ASCII", "https://K.test", "https://k.test", false},
		{"distinct host", "https://panel.test", "https://other.test", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := parse(t, tc.from), parse(t, tc.to)
			if sameHeaderOrigin(a, b) != tc.same || sameHeaderOrigin(b, a) != tc.same {
				t.Fatal("wrong origin policy for private headers")
			}
		})
	}
	// The stand's redirect allowlist still compares the explicit authority.
	if sameOrigin(parse(t, "http://panel.test"), parse(t, "http://panel.test:80")) {
		t.Fatal("stand allowed a change from implicit to explicit port")
	}
}
