package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestSimpleArchiveRequiresSeparateRenderer(t *testing.T) {
	for _, platform := range []string{"linux-x64", "macos-arm64"} {
		layout := installLayouts[platform]
		var base []zipEntry
		for _, required := range layout.required {
			base = append(base, exe(layout.root+"/"+required, "app"))
		}
		ui := layout.root + "/CrownUI"
		if layout.bundle {
			ui = layout.root + "/Contents/MacOS/CrownUI"
		}
		for _, tc := range []struct {
			name  string
			extra []zipEntry
			ok    bool
		}{
			{"qt", nil, false},
			{"empty", []zipEntry{exe(ui, "")}, false},
			{"noexec", []zipEntry{file(ui, "data")}, false},
			{"symlink", []zipEntry{link(ui, "Crown")}, false},
			{"full", []zipEntry{exe(ui, "renderer")}, true},
		} {
			t.Run(platform+"/"+tc.name, func(t *testing.T) {
				filename, _ := writeArchive(t, append(base, tc.extra...)...)
				if err := ValidateSimpleArchive(platform, filename); (err == nil) != tc.ok {
					t.Fatalf("validation: %v", err)
				}
			})
		}
	}
}

func offerForTest(t *testing.T, s *httptest.Server, body string) (Transfer, Offer) {
	t.Helper()
	source, err := TestSource(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(body))
	version := Version{Major: 2, Pre: 1}
	name := Assets["windows-x64"]
	return Transfer{Source: source, Policy: func() (DialFunc, bool) { return nil, true }}, Offer{
		Version: version, Preview: true, File: name, FileURL: source.DownloadURL + version.Tag() + "/" + name,
		SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body)),
	}
}

func TestSimpleTransferCachesOnlyVerifiedFiles(t *testing.T) {
	const body = "stand installer"
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/download/v2.0.0-pre.1/Crown-Setup-windows-x64.exe" {
			t.Error("wrong asset path")
		}
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	x, offer := offerForTest(t, server, body)
	cache := t.TempDir()
	var progress int64
	x.Progress = func(got, total int64) {
		progress = got
		if total != offer.Size || got > total {
			t.Error("invalid progress")
		}
	}
	file, err := x.FetchSimple(t.Context(), cache, "windows-x64", offer)
	if err != nil || progress != offer.Size {
		t.Fatalf("download: %v", err)
	}
	if _, err = x.FetchSimple(t.Context(), cache, "windows-x64", offer); err != nil || hits.Load() != 1 {
		t.Fatal("cache miss")
	}
	if err = os.WriteFile(file, []byte("stand installeX"), 0600); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(VerifyCached(t.Context(), file, offer), ErrIntegrity) {
		t.Fatal("accepted changed file")
	}
	if _, err = x.FetchSimple(t.Context(), cache, "windows-x64", offer); err != nil || hits.Load() != 2 {
		t.Fatal("failed to restore cache")
	}
	if err = VerifyCached(t.Context(), file, offer); err != nil {
		t.Fatal(err)
	}
	offer.FileURL = server.URL + "/different"
	if _, err = x.FetchSimple(t.Context(), cache, "windows-x64", offer); err == nil || hits.Load() != 2 {
		t.Fatal("URL substitution")
	}
}

func TestSimpleTransferFailureIsAtomic(t *testing.T) {
	for _, test := range []string{"short", "wrong", "long", "cancel"} {
		t.Run(test, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, map[string]string{"short": "a", "wrong": "xxxx", "long": "abcde", "cancel": "abcd"}[test])
			}))
			defer server.Close()
			x, offer := offerForTest(t, server, "abcd")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if test == "cancel" {
				x.Progress = func(int64, int64) { cancel() }
			}
			cache := t.TempDir()
			_, err := x.FetchSimple(ctx, cache, "windows-x64", offer)
			if err == nil || test == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("result %v", err)
			}
			entries, err := os.ReadDir(filepath.Join(cache, offer.SHA256))
			if err != nil || len(entries) != 0 {
				t.Fatal("partial file retained")
			}
		})
	}
}

func TestTransferRechecksDirectPermissionAfterTunnelFailure(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, "test")
	}))
	defer server.Close()
	for _, allowed := range []bool{false, true} {
		x, offer := offerForTest(t, server, "test")
		checks := 0
		x.Policy = func() (DialFunc, bool) {
			checks++
			return func(context.Context, string, string) (net.Conn, error) {
				return nil, &net.OpError{Op: "dial", Err: io.EOF}
			}, checks == 1 || allowed
		}
		_, err := x.FetchSimple(t.Context(), t.TempDir(), "windows-x64", offer)
		if (err == nil) != allowed || checks != 2 {
			t.Fatalf("direct=%v checks=%d err=%v", allowed, checks, err)
		}
		if !allowed && requests.Load() != 0 {
			t.Fatal("direct request after policy changed")
		}
	}
}
