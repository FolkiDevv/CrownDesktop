package update

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	winFile = "Crown-Setup-windows-x64.exe"
	sumA    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	sumB    = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
)

func mustVersion(t *testing.T, text string) Version {
	t.Helper()
	v, err := ParseVersion(text)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestParseVersion(t *testing.T) {
	for _, tc := range []struct {
		text string
		want Version
	}{
		{"1.0.0", Version{1, 0, 0, 0}},
		{"1.0.0-pre.1", Version{1, 0, 0, 1}},
		{"12.34.56-pre.789", Version{12, 34, 56, 789}},
		{"0.0.0", Version{}},
	} {
		got, err := ParseVersion(tc.text)
		if err != nil || got != tc.want {
			t.Errorf("ParseVersion(%q) = %v, %v; want %v", tc.text, got, err, tc.want)
		}
		if got.String() != tc.text {
			t.Errorf("String() = %q, want %q", got.String(), tc.text)
		}
	}
	for _, bad := range []string{
		"", "1", "1.0", "v1.0.0", "1.0.0-pre", "1.0.0-pre.0", "1.0.0-pre.01", "01.0.0", "1.0.0-beta.1", "1.0.0-rc.1",
		"1.0.0+build", " 1.0.0", "1.0.0\n", "1.0.0-pre.1-pre.2", "preview", "1234567890.0.0",
	} {
		if v, err := ParseVersion(bad); err == nil {
			t.Errorf("ParseVersion(%q) = %v, want an error", bad, v)
		}
	}
}

func TestParseTag(t *testing.T) {
	if v, err := ParseTag("v1.2.3-pre.4"); err != nil || v != (Version{1, 2, 3, 4}) {
		t.Errorf("ParseTag = %v, %v", v, err)
	}
	for _, bad := range []string{"preview", "1.0.0", "v", "V1.0.0", "vv1.0.0", "v1.0.0-pre.1 "} {
		if _, err := ParseTag(bad); err == nil {
			t.Errorf("ParseTag(%q) took it", bad)
		}
	}
}

func TestCompare(t *testing.T) {
	// Ascending.
	order := []string{"0.9.9", "1.0.0-pre.1", "1.0.0-pre.2", "1.0.0-pre.10", "1.0.0", "1.0.1-pre.1", "1.0.1", "1.1.0-pre.3",
		"1.1.0", "2.0.0"}
	for i := range order {
		for j := range order {
			a, b := mustVersion(t, order[i]), mustVersion(t, order[j])
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := a.Compare(b); got != want {
				t.Errorf("%s.Compare(%s) = %d, want %d", a, b, got, want)
			}
		}
	}
}

func release(tag string, prerelease bool, files ...string) Release {
	r := Release{TagName: tag, Prerelease: prerelease, Body: "notes of " + tag}
	for _, f := range files {
		r.Assets = append(r.Assets, Asset{Name: f, Size: 1000})
	}
	return r
}

func full(tag string, prerelease bool) Release {
	return release(tag, prerelease, winFile, "Crown-linux-x64.zip", "Crown-macos-arm64.zip", SumsFile)
}

func pick(t *testing.T, releases []Release, current string, allowPreview bool) string {
	t.Helper()
	choice, ok := Select(releases, mustVersion(t, current), allowPreview, winFile)
	if !ok {
		return ""
	}
	return choice.Version.Tag()
}

// The acceptance scenario of #9: a 1.0.0-pre.1 build finds 1.0.0-pre.2 with previews on, and not with them off.
func TestSelectPreviewChannel(t *testing.T) {
	releases := []Release{full("preview", true), full("v1.0.0-pre.2", true), full("v1.0.0-pre.1", true)}
	if got := pick(t, releases, "1.0.0-pre.1", true); got != "v1.0.0-pre.2" {
		t.Errorf("previews on: got %q, want v1.0.0-pre.2", got)
	}
	if got := pick(t, releases, "1.0.0-pre.1", false); got != "" {
		t.Errorf("previews off: got %q, want nothing", got)
	}
}

func TestSelect(t *testing.T) {
	for _, tc := range []struct {
		name         string
		releases     []Release
		current      string
		allowPreview bool
		want         string
	}{
		{"stable offered to stable", []Release{full("v1.0.1", false), full("v1.0.0", false)}, "1.0.0", false, "v1.0.1"},
		{"stable offered to a preview", []Release{full("v1.0.0", false), full("v1.0.0-pre.3", true)}, "1.0.0-pre.3", false, "v1.0.0"},
		{"newest of both channels", []Release{full("v1.0.0", false), full("v1.1.0-pre.1", true)}, "1.0.0-pre.3", true, "v1.1.0-pre.1"},
		{"stable newer than previews", []Release{full("v1.0.0-pre.4", true), full("v1.0.0", false)}, "1.0.0-pre.3", true, "v1.0.0"},
		{"order of the list does not matter", []Release{full("v1.0.0-pre.2", true), full("v1.0.0-pre.10", true), full("v1.0.0-pre.3", true)}, "1.0.0-pre.1", true, "v1.0.0-pre.10"},
		{"numbers compared, not the next one", []Release{full("v1.0.0-pre.7", true)}, "1.0.0-pre.3", true, "v1.0.0-pre.7"},
		{"same version is no update", []Release{full("v1.0.0", false)}, "1.0.0", true, ""},
		{"no downgrade", []Release{full("v0.9.0", false), full("v1.0.0-pre.9", true)}, "1.0.0", true, ""},
		{"rolling preview skipped", []Release{full("preview", true)}, "1.0.0-pre.1", true, ""},
		{"drafts skipped", []Release{func() Release { r := full("v2.0.0", false); r.Draft = true; return r }()}, "1.0.0", true, ""},
		{"preview tag marked stable skipped", []Release{full("v1.0.0-pre.5", false)}, "1.0.0-pre.1", true, ""},
		{"preview tag marked stable not on the stable channel", []Release{full("v1.0.0-pre.5", false)}, "1.0.0-pre.1", false, ""},
		{"stable tag marked pre-release skipped", []Release{full("v1.0.0", true)}, "1.0.0-pre.1", true, ""},
		{"foreign tags skipped", []Release{full("v1.0.0-beta.1", true), full("1.0.1", false), full("Throne-1.5.0", false)}, "1.0.0-pre.1", true, ""},
		{"without the file", []Release{release("v1.0.1", false, "Crown-linux-x64.zip", SumsFile), full("v1.0.0", false)}, "0.9.0", false, "v1.0.0"},
		{"without SHA256SUMS", []Release{release("v1.0.1", false, winFile), full("v1.0.0", false)}, "0.9.0", false, "v1.0.0"},
		{"versioned old-style name", []Release{release("v1.0.1", false, "Crown-Setup-1.0.1-windows-x64.exe", SumsFile)}, "1.0.0", false, ""},
		{"empty list", nil, "1.0.0", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pick(t, tc.releases, tc.current, tc.allowPreview); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseSums(t *testing.T) {
	data := []byte(sumA + "  Crown-linux-x64.zip\r\n" + sumB + " *" + winFile + "\n\n" + sumA + " Crown-macos-arm64.zip\n")
	for file, want := range map[string]string{"Crown-linux-x64.zip": sumA, winFile: strings.ToLower(sumB), "Crown-macos-arm64.zip": sumA} {
		got, err := ParseSums(data, file)
		if err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", file, got, err, want)
		}
	}
	for name, bad := range map[string]string{
		"missing":          sumA + "  Crown-linux-x64.zip\n",
		"suffix only":      sumA + "  x" + winFile + "\n",
		"prefix only":      sumA + "  " + winFile + ".old\n",
		"twice, differing": sumA + "  " + winFile + "\n" + strings.ToLower(sumB) + "  " + winFile + "\n",
		"short sum":        sumA[:63] + "  " + winFile + "\n",
		"not hex":          strings.Repeat("g", 64) + "  " + winFile + "\n",
		"no name":          sumA + "\n",
		"empty":            "",
	} {
		if got, err := ParseSums([]byte(bad), winFile); err == nil {
			t.Errorf("%s: took %q", name, got)
		}
	}
	if got, err := ParseSums([]byte(sumA+"  "+winFile+"\n"+sumA+"  "+winFile+"\n"), winFile); err != nil || got != sumA {
		t.Errorf("listed twice with the same sum: %q, %v", got, err)
	}
}

func TestNotes(t *testing.T) {
	body := "Предварительная версия Crown **1.0.0-pre.2**: может содержать ошибки.\r\n\r\n## Что нового\r\n\r\n" +
		"* Апдейтер\r\n* Ещё\r\n\r\nВсе изменения: https://github.com/x/y/compare/a...b\r\n\r\n## Установка\r\n\r\n| Система | Файл |\r\n"
	want := "Предварительная версия Crown **1.0.0-pre.2**: может содержать ошибки.\n\n* Апдейтер\n* Ещё"
	if got := Notes(body); got != want {
		t.Errorf("Notes = %q, want %q", got, want)
	}
	if got := Notes("just text"); got != "just text" {
		t.Errorf("Notes of a plain body = %q", got)
	}
	// Qt would load these: an image from a share, an HTML image, an autolink.
	hostile := "![x](file://host/share/a.png) !![y][r] <img src=\"file://host/b\"> <file://host/c>"
	if got, want := Notes(hostile), "[x](file://host/share/a.png) [y][r] &lt;img src=\"file://host/b\"> &lt;file://host/c>"; got != want {
		t.Errorf("Notes of a hostile body = %q, want %q", got, want)
	}
	long := strings.Repeat("строка с кириллицей\n", 2000)
	got := Notes(long)
	if len(got) > MaxNotesBytes+len("\n…") || !strings.HasSuffix(got, "\n…") || !strings.HasPrefix(got, "строка") {
		t.Errorf("long notes: %d bytes, ends %q", len(got), got[len(got)-10:])
	}
}

func TestTestSource(t *testing.T) {
	for _, good := range []string{"http://127.0.0.1:8080", "http://127.0.0.1:1/", "http://[::1]:9000", "http://127.0.0.2:80"} {
		if _, err := TestSource(good); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{
		"https://127.0.0.1:8080", "http://127.0.0.1", "http://example.com:80", "http://10.0.0.1:80", "http://127.0.0.1:80/x",
		"http://user@127.0.0.1:80", "http://127.0.0.1:80?x=1", "http://localhost.example.com:80", "ftp://127.0.0.1:21", "",
		"http://localhost:80",
		"http://0.0.0.0:80",
	} {
		if _, err := TestSource(bad); err == nil {
			t.Errorf("%s: taken", bad)
		}
	}
	s, _ := TestSource("http://127.0.0.1:8080/")
	if s.ReleasesURL != "http://127.0.0.1:8080/releases" || s.DownloadURL != "http://127.0.0.1:8080/download/" {
		t.Errorf("source = %+v", s)
	}
}

// fakeGitHub serves a release list and every release's SHA256SUMS, as GitHub does.
type fakeGitHub struct {
	releases []Release
	sums     map[string]string // tag -> SHA256SUMS
	requests atomic.Int32
}

func (f *fakeGitHub) serve(t *testing.T) *Checker {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		if r.Header.Get("User-Agent") == "" {
			http.Error(w, "no user agent", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/releases" {
			_ = json.NewEncoder(w).Encode(f.releases)
			return
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/download/"); ok {
			tag, file, _ := strings.Cut(rest, "/")
			if sums, ok := f.sums[tag]; ok && file == SumsFile {
				_, _ = w.Write([]byte(sums))
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	source, err := TestSource(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &Checker{Source: source, Timeout: 5 * time.Second}
}

func TestCheck(t *testing.T) {
	fake := &fakeGitHub{
		releases: []Release{full("preview", true), full("v1.0.0-pre.2", true), full("v1.0.0-pre.1", true)},
		sums: map[string]string{
			"v1.0.0-pre.2": sumA + "  Crown-linux-x64.zip\n" + sumB + "  " + winFile + "\n",
			"preview":      sumA + "  " + winFile + "\n",
		},
	}
	fake.releases[1].Body = "## Что нового\n\n* Апдейтер\n\n## Установка\n..."
	checker := fake.serve(t)
	offer, err := checker.Check(context.Background(), Request{Current: "1.0.0-pre.1", AllowPreview: true, Platform: "windows-x64"})
	if err != nil {
		t.Fatal(err)
	}
	if offer == nil {
		t.Fatal("no offer")
	}
	base := checker.Source.DownloadURL
	if offer.Version.Tag() != "v1.0.0-pre.2" || !offer.Preview || offer.File != winFile ||
		offer.FileURL != base+"v1.0.0-pre.2/"+winFile || offer.SHA256 != strings.ToLower(sumB) || offer.Size != 1000 ||
		offer.Notes != "* Апдейтер" || offer.PageURL != checker.Source.PageURL+"v1.0.0-pre.2" {
		t.Errorf("offer = %+v", offer)
	}

	offer, err = checker.Check(context.Background(), Request{Current: "1.0.0-pre.1", AllowPreview: false, Platform: "windows-x64"})
	if err != nil || offer != nil {
		t.Errorf("previews off: %+v, %v", offer, err)
	}
	before := fake.requests.Load()
	offer, err = checker.Check(context.Background(), Request{Current: "1.0.0-pre.2", AllowPreview: true, Platform: "windows-x64"})
	if err != nil || offer != nil {
		t.Errorf("up to date: %+v, %v", offer, err)
	}
	if fake.requests.Load()-before != 1 {
		t.Errorf("up to date: %d requests, want only the list", fake.requests.Load()-before)
	}
}

func TestCheckListDirectWhenRateLimited(t *testing.T) {
	fake := &fakeGitHub{
		releases: []Release{full("v1.0.0-pre.2", true)},
		sums:     map[string]string{"v1.0.0-pre.2": sumB + "  " + winFile + "\n"},
	}
	checker := fake.serve(t)
	// The proxy's exit has used up its API requests.
	var limited atomic.Int32
	exit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limited.Add(1)
		http.Error(w, "API rate limit exceeded", http.StatusForbidden)
	}))
	t.Cleanup(exit.Close)
	exitAddress := strings.TrimPrefix(exit.URL, "http://")
	checker.Dialer = func() DialFunc {
		return func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, exitAddress)
		}
	}
	_, err := checker.Check(context.Background(), Request{Current: "1.0.0-pre.1", AllowPreview: true, Platform: "windows-x64"})
	// The list came directly; SHA256SUMS still goes through the proxy, which here refuses it too.
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") || !strings.Contains(err.Error(), SumsFile) {
		t.Errorf("err = %v, want only SHA256SUMS refused", err)
	}
	if limited.Load() != 2 || fake.requests.Load() != 1 {
		t.Errorf("through the proxy %d, directly %d; want 2 (list, SHA256SUMS) and 1 (list)", limited.Load(), fake.requests.Load())
	}
}

func TestCheckFailures(t *testing.T) {
	fake := &fakeGitHub{
		releases: []Release{full("v1.0.1", false), full("v1.0.2", false)},
		sums: map[string]string{
			"v1.0.1": sumA + "  " + winFile + "\n",
			// v1.0.2 lists another platform only.
			"v1.0.2": sumA + "  Crown-linux-x64.zip\n",
		},
	}
	checker := fake.serve(t)
	ctx := context.Background()
	if _, err := checker.Check(ctx, Request{Current: "1.0.0", Platform: "windows-x64"}); err == nil {
		t.Error("SHA256SUMS without the file: no error")
	}
	if _, err := checker.Check(ctx, Request{Current: "", Platform: "windows-x64"}); err == nil {
		t.Error("a build without a version: no error")
	}
	if _, err := checker.Check(ctx, Request{Current: "1.0.0", Platform: "windows-arm64"}); err == nil {
		t.Error("an unknown platform: no error")
	}
	fake.sums = nil
	if _, err := checker.Check(ctx, Request{Current: "1.0.0", Platform: "windows-x64"}); err == nil {
		t.Error("SHA256SUMS missing: no error")
	}
	fake.releases = nil
	broken := &fakeGitHub{}
	checker = broken.serve(t)
	checker.Source.ReleasesURL += "-missing"
	if _, err := checker.Check(ctx, Request{Current: "1.0.0", Platform: "windows-x64"}); err == nil {
		t.Error("the list answers 404: no error")
	}
}

func TestCheckRefusesOversizedList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("["))
		chunk := []byte(strings.Repeat(" ", 1<<20))
		for range MaxReleasesSize>>20 + 1 {
			_, _ = w.Write(chunk)
		}
		_, _ = w.Write([]byte("]"))
	}))
	t.Cleanup(server.Close)
	source, _ := TestSource(server.URL)
	checker := &Checker{Source: source, Timeout: 10 * time.Second}
	if _, err := checker.Check(context.Background(), Request{Current: "1.0.0", Platform: "linux-x64"}); err == nil ||
		!strings.Contains(err.Error(), "larger than") {
		t.Errorf("err = %v, want the size limit", err)
	}
}

func TestCheckRefusesRedirectOffSource(t *testing.T) {
	var reached atomic.Bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Store(true)
		_, _ = w.Write([]byte("[]"))
	})
	plain := httptest.NewServer(handler)
	t.Cleanup(plain.Close)
	secure := httptest.NewTLSServer(handler)
	t.Cleanup(secure.Close)
	for _, elsewhere := range []string{plain.URL, secure.URL} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere+"/releases", http.StatusFound)
		}))
		t.Cleanup(server.Close)
		source, _ := TestSource(server.URL)
		checker := &Checker{Source: source, Timeout: 10 * time.Second}
		if _, err := checker.Check(context.Background(), Request{Current: "1.0.0", Platform: "linux-x64"}); err == nil ||
			!strings.Contains(err.Error(), "redirect to") {
			t.Errorf("%s: err = %v, want the redirect refused", elsewhere, err)
		}
	}
	if reached.Load() {
		t.Error("a redirect was followed")
	}
}

func TestGitHubSource(t *testing.T) {
	for _, u := range []string{GitHub.ReleasesURL, GitHub.DownloadURL, GitHub.PageURL} {
		if !strings.HasPrefix(u, "https://") || !strings.Contains(u, "/FolkiDevv/CrownDesktop/") {
			t.Errorf("%s is not FolkiDevv/CrownDesktop over https", u)
		}
	}
	if len(Assets) != 3 {
		t.Errorf("Assets = %v", Assets)
	}
}
