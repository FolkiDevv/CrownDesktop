package subscription

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestFetchTestReturnsFirstWorkingServer(t *testing.T) {
	s := newStand(t)
	server, err := FetchTest(context.Background(), s.sub(""))
	if err != nil {
		t.Fatal(err)
	}
	want := Server{Host: standHost, Port: standBase, Method: standMethod, Password: standPassword, Name: "🇩🇪 Germany 1", Group: "Crown normal"}
	if server != want {
		t.Fatalf("got %+v", server)
	}
	s.setVariant(3)
	if server, err = FetchTest(context.Background(), s.sub("")); err != nil || server.Name != "🇩🇪 Germany 1" {
		t.Fatalf("dead first: %+v %v", server, err)
	}
}

func TestFetchTestRefusals(t *testing.T) {
	s := newStand(t)
	for _, mode := range []string{"devicelimit", "devicelimit-empty", "placeholders", "refused"} {
		_, err := FetchTest(context.Background(), s.sub(mode))
		if !errors.Is(err, ErrNoServer) {
			t.Errorf("%s: %v", mode, err)
		}
	}
	cases := []struct {
		name     string
		override func(w http.ResponseWriter, r *http.Request) bool
		kind     FailureKind
	}{
		{"403", func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("x-hwid-max-devices-reached", "true")
			http.Error(w, "device limit for "+r.URL.Path, http.StatusForbidden)
			return true
		}, FailStatus},
		{"incomplete", func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("Content-Length", "1000")
			_, _ = w.Write([]byte("c3M6Ly9"))
			return true
		}, FailIncomplete},
		{"web page", func(w http.ResponseWriter, r *http.Request) bool {
			_, _ = w.Write([]byte("<!DOCTYPE html><title>login</title>"))
			return true
		}, FailWebPage},
		{"redirect elsewhere", func(w http.ResponseWriter, r *http.Request) bool {
			http.Redirect(w, r, "http://127.0.0.1:1/"+standToken, http.StatusFound)
			return true
		}, FailRedirect},
		{"redirect to file", func(w http.ResponseWriter, r *http.Request) bool {
			http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
			return true
		}, FailRedirect},
	}
	for _, c := range cases {
		s.setOverride(c.override)
		_, err := FetchTest(context.Background(), s.sub(""))
		var fe *FetchError
		if !errors.As(err, &fe) || fe.Kind != c.kind {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		noSecret(t, err.Error())
	}
	s.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		_, _ = w.Write([]byte("ss://broken\nvless://x@10.0.0.1:1#v"))
		return true
	})
	if _, err := FetchTest(context.Background(), s.sub("")); !errors.Is(err, ErrNoServer) {
		t.Errorf("broken body: %v", err)
	}
	// A redirect within the stand is followed.
	s.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/old" {
			http.Redirect(w, r, "/"+standToken+"/sub", http.StatusMovedPermanently)
			return true
		}
		return false
	})
	if server, err := FetchTest(context.Background(), s.URL+"/old"); err != nil || server.Port != standBase {
		t.Errorf("same-origin redirect: %+v %v", server, err)
	}
}

func TestFetchTestOnlyLoopback(t *testing.T) {
	for _, u := range []string{"https://panel.test/sub", "http://192.168.1.5:18080/sub", "http://10.0.0.1/sub"} {
		_, err := FetchTest(context.Background(), u)
		var fe *FetchError
		if !errors.As(err, &fe) || fe.Kind != FailNotLocal {
			t.Errorf("%s: %v", u, err)
		}
	}
	if _, err := FetchTest(context.Background(), "ftp://127.0.0.1/sub"); !errors.Is(err, ErrNotHTTP) {
		t.Errorf("ftp: %v", err)
	}
}

func TestFetchTimeoutAndCancel(t *testing.T) {
	s := newStand(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	s.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		return true
	})
	f := &Fetcher{Timeout: 200 * time.Millisecond}
	_, err := f.Fetch(context.Background(), Request{URL: s.sub("")})
	var fe *FetchError
	if !errors.As(err, &fe) || fe.Kind != FailTimeout || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	_, err = (&Fetcher{}).Fetch(ctx, Request{URL: s.sub("")})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	noSecret(t, err.Error())
}

func TestFetchIdentityHeadersOnlyToOwnHost(t *testing.T) {
	own := newStand(t)
	other := newStand(t)
	// Another host: "localhost" is a different host name from "127.0.0.1" for the rule.
	otherURL := strings.Replace(other.sub(""), "127.0.0.1", "localhost", 1)
	own.setOverride(func(w http.ResponseWriter, r *http.Request) bool {
		http.Redirect(w, r, otherURL, http.StatusFound)
		return true
	})
	identity := http.Header{}
	identity.Set("x-hwid", "synthetic-hwid")
	identity.Set("x-device-os", "Windows")
	answer, err := (&Fetcher{}).Fetch(context.Background(), Request{URL: own.sub(""), UserAgent: "Crown/test", Identity: identity})
	if err != nil || len(answer.Entries) != 13 {
		t.Fatalf("%v", err)
	}
	if got := own.seen()[0].Get("x-hwid"); got != "synthetic-hwid" {
		t.Fatalf("own host got x-hwid %q", got)
	}
	foreign := other.seen()[0]
	if foreign.Get("Referer") != "" {
		t.Fatal("redirect exposed the subscription URL in Referer")
	}
	if foreign.Get("x-hwid") != "" || foreign.Get("x-device-os") != "" {
		t.Fatalf("a foreign host got the identity headers: %v", foreign)
	}
	if foreign.Get("User-Agent") != "Crown/test" {
		t.Fatalf("user agent %q", foreign.Get("User-Agent"))
	}
}

func TestFetchNeverDirectWhenProxyRequired(t *testing.T) {
	s := newStand(t)
	f := &Fetcher{RequireProxy: true}
	_, err := f.Fetch(context.Background(), Request{URL: s.sub("")})
	var fe *FetchError
	if !errors.As(err, &fe) || fe.Kind != FailProxyRequired {
		t.Fatalf("no proxy: %v", err)
	}
	f.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	_, err = f.Fetch(context.Background(), Request{URL: s.sub("")})
	if !errors.As(err, &fe) || fe.Kind != FailProxyRequired {
		t.Fatalf("proxy says direct: %v", err)
	}
	if n := len(s.seen()); n != 0 {
		t.Fatalf("%d requests went out directly", n)
	}
}

func TestFetchReadsHeaders(t *testing.T) {
	s := newStand(t)
	answer, err := (&Fetcher{}).Fetch(context.Background(), Request{URL: s.sub("")})
	if err != nil {
		t.Fatal(err)
	}
	info := answer.Info
	if info.Title != "Crown normal" || info.IntervalHours != 12 || info.Total != 120*gib || info.Expire == 0 ||
		!strings.HasPrefix(info.Announce, "Плановые работы") || info.WebPageURL != s.URL+"/cabinet" || info.DeviceLimit {
		t.Fatalf("%+v", info)
	}
	if answer.Host != "127.0.0.1" {
		t.Fatal(answer.Host)
	}
	if got := s.seen()[0].Get("User-Agent"); got != DefaultUserAgent {
		t.Fatalf("user agent %q", got)
	}
}

func TestFetchTooLarge(t *testing.T) {
	s := newStand(t)
	f := &Fetcher{MaxBytes: 64}
	_, err := f.Fetch(context.Background(), Request{URL: s.sub("")})
	var fe *FetchError
	if !errors.As(err, &fe) || fe.Kind != FailTooLarge {
		t.Fatalf("%v", err)
	}
}
