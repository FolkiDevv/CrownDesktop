package update

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	winFile = "Crown-Setup-windows-x64.exe"
	sumA    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	sumB    = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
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

// vfFile and versionFileJSON write a version file as script/release_version_file.py does.
type vfFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type versionFileJSON struct {
	Format  int      `json:"format"`
	Version string   `json:"version"`
	Tag     string   `json:"tag"`
	Channel string   `json:"channel"`
	Notes   string   `json:"notes"`
	Files   []vfFile `json:"files"`
}

// fileOf is the version file of version with all three files.
func fileOf(version string) versionFileJSON {
	channel := "stable"
	if strings.Contains(version, "-pre.") {
		channel = "preview"
	}
	return versionFileJSON{
		Format: 1, Version: version, Tag: "v" + version, Channel: channel, Notes: "notes of " + version,
		Files: []vfFile{{winFile, sumB, 1000}, {"Crown-linux-x64.zip", sumA, 2000}, {"Crown-macos-arm64.zip", sumA, 3000}},
	}
}

func (f versionFileJSON) bytes(t *testing.T) []byte {
	t.Helper()
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mustRelease(t *testing.T, f versionFileJSON) Release {
	t.Helper()
	release, err := ParseRelease(f.bytes(t))
	if err != nil {
		t.Fatal(err)
	}
	return release
}

func TestParseRelease(t *testing.T) {
	release, err := ParseRelease(fileOf("1.0.0-pre.2").bytes(t))
	if err != nil {
		t.Fatal(err)
	}
	if release.Version != (Version{1, 0, 0, 2}) || release.Notes != "notes of 1.0.0-pre.2" || len(release.Files) != 3 ||
		release.Files[winFile] != (File{SHA256: sumB, Size: 1000}) {
		t.Errorf("release = %+v", release)
	}
	// Fields a later release.yml adds within the format are ignored; a stable release has no "-pre".
	extra := `{"format":1,"version":"2.0.0","tag":"v2.0.0","channel":"stable","signature":"x","files":[{"name":"a","sha256":"` +
		sumA + `","size":1,"arch":"x"}]}`
	if release, err := ParseRelease([]byte(extra)); err != nil || release.Version != (Version{2, 0, 0, 0}) || release.Notes != "" {
		t.Errorf("unknown fields: %+v, %v", release, err)
	}
	for name, mutate := range map[string]func(*versionFileJSON){
		"no format":           func(f *versionFileJSON) { f.Format = 0 },
		"newer format":        func(f *versionFileJSON) { f.Format = 2 },
		"no version":          func(f *versionFileJSON) { f.Version = "" },
		"not a version":       func(f *versionFileJSON) { f.Version, f.Tag = "preview", "vpreview" },
		"version with v":      func(f *versionFileJSON) { f.Version = "v1.0.0-pre.2" },
		"tag of another":      func(f *versionFileJSON) { f.Tag = "v1.0.0-pre.3" },
		"tag without v":       func(f *versionFileJSON) { f.Tag = "1.0.0-pre.2" },
		"rolling tag":         func(f *versionFileJSON) { f.Tag = "preview" },
		"preview as stable":   func(f *versionFileJSON) { f.Channel = "stable" },
		"unknown channel":     func(f *versionFileJSON) { f.Channel = "beta" },
		"no channel":          func(f *versionFileJSON) { f.Channel = "" },
		"file without a name": func(f *versionFileJSON) { f.Files[1].Name = "" },
		"file twice":          func(f *versionFileJSON) { f.Files[1].Name = winFile },
		"short sum":           func(f *versionFileJSON) { f.Files[0].SHA256 = sumA[:63] },
		"long sum":            func(f *versionFileJSON) { f.Files[0].SHA256 = sumA + "a" },
		"uppercase sum":       func(f *versionFileJSON) { f.Files[0].SHA256 = strings.ToUpper(sumB) },
		"sum not hex":         func(f *versionFileJSON) { f.Files[0].SHA256 = strings.Repeat("g", 64) },
		"sum with a space":    func(f *versionFileJSON) { f.Files[0].SHA256 = " " + sumA[1:] },
		"no sum":              func(f *versionFileJSON) { f.Files[0].SHA256 = "" },
		"empty file":          func(f *versionFileJSON) { f.Files[0].Size = 0 },
		"negative size":       func(f *versionFileJSON) { f.Files[0].Size = -1 },
		"size past the limit": func(f *versionFileJSON) { f.Files[0].Size = MaxFileSize + 1 },
	} {
		f := fileOf("1.0.0-pre.2")
		mutate(&f)
		if release, err := ParseRelease(f.bytes(t)); err == nil {
			t.Errorf("%s: took %+v", name, release)
		}
	}
	stable := fileOf("1.0.0")
	stable.Channel = "preview"
	if _, err := ParseRelease(stable.bytes(t)); err == nil {
		t.Error("stable as preview: taken")
	}
	for _, bad := range []string{"", "null", "[]", "{", "not json", `{"format":"1"}`, string(fileOf("1.0.0").bytes(t)) + "{}"} {
		if release, err := ParseRelease([]byte(bad)); err == nil {
			t.Errorf("%q: took %+v", bad, release)
		}
	}
}

// testdata/crown-update.json is what script/release_version_file.py writes (for assets of 1, 2 and 3 bytes): a client
// takes it as it is.
func TestParseReleaseOfTheScript(t *testing.T) {
	data, err := os.ReadFile("testdata/crown-update.json")
	if err != nil {
		t.Fatal(err)
	}
	release, err := ParseRelease(data)
	if err != nil {
		t.Fatal(err)
	}
	if release.Version.Tag() != "v1.0.0-pre.2" || !strings.Contains(release.Notes, "## Что нового") || len(release.Files) != len(Assets) {
		t.Errorf("release = %+v", release)
	}
	for _, name := range Assets {
		if f, ok := release.Files[name]; !ok || len(f.SHA256) != 64 || f.Size < 1 {
			t.Errorf("%s: %+v", name, f)
		}
	}
}

func pick(t *testing.T, files []versionFileJSON, current string, allowPreview bool) string {
	t.Helper()
	var releases []Release
	for _, f := range files {
		releases = append(releases, mustRelease(t, f))
	}
	choice, ok := Select(releases, mustVersion(t, current), allowPreview, winFile)
	if !ok {
		return ""
	}
	return choice.Version.Tag()
}

func without(f versionFileJSON, name string) versionFileJSON {
	var files []vfFile
	for _, file := range f.Files {
		if file.Name != name {
			files = append(files, file)
		}
	}
	f.Files = files
	return f
}

func TestSelect(t *testing.T) {
	for _, tc := range []struct {
		name         string
		files        []versionFileJSON
		current      string
		allowPreview bool
		want         string
	}{
		{"stable offered to stable", []versionFileJSON{fileOf("1.0.1")}, "1.0.0", false, "v1.0.1"},
		{"stable offered to a preview", []versionFileJSON{fileOf("1.0.0")}, "1.0.0-pre.3", false, "v1.0.0"},
		{"preview found with previews on", []versionFileJSON{fileOf("1.0.0-pre.2")}, "1.0.0-pre.1", true, "v1.0.0-pre.2"},
		{"preview not offered with previews off", []versionFileJSON{fileOf("1.0.0-pre.2")}, "1.0.0-pre.1", false, ""},
		{"newest of both channels", []versionFileJSON{fileOf("1.0.0"), fileOf("1.1.0-pre.1")}, "1.0.0-pre.3", true, "v1.1.0-pre.1"},
		{"stable newer than the preview", []versionFileJSON{fileOf("1.0.0"), fileOf("1.0.0-pre.4")}, "1.0.0-pre.3", true, "v1.0.0"},
		{"order does not matter", []versionFileJSON{fileOf("1.1.0-pre.1"), fileOf("1.0.0")}, "1.0.0-pre.3", true, "v1.1.0-pre.1"},
		{"numbers compared, not the next one", []versionFileJSON{fileOf("1.0.0-pre.7")}, "1.0.0-pre.3", true, "v1.0.0-pre.7"},
		{"same version is no update", []versionFileJSON{fileOf("1.0.0")}, "1.0.0", true, ""},
		{"no downgrade", []versionFileJSON{fileOf("0.9.0"), fileOf("1.0.0-pre.9")}, "1.0.0", true, ""},
		{"without the file", []versionFileJSON{without(fileOf("1.0.1"), winFile)}, "1.0.0", true, ""},
		{"without the file, the other channel", []versionFileJSON{without(fileOf("1.1.0-pre.1"), winFile), fileOf("1.0.1")}, "1.0.0", true, "v1.0.1"},
		{"nothing", nil, "1.0.0", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pick(t, tc.files, tc.current, tc.allowPreview); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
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
	want := Source{
		StableURL:   "http://127.0.0.1:8080/latest/download/crown-update.json",
		PreviewURL:  "http://127.0.0.1:8080/download/preview/crown-update.json",
		DownloadURL: "http://127.0.0.1:8080/download/",
		PageURL:     "http://127.0.0.1:8080/tag/",
	}
	if s != want {
		t.Errorf("source = %+v", s)
	}
}

const (
	stablePath  = "/latest/download/" + VersionFile
	previewPath = "/download/preview/" + VersionFile
)

// fakeGitHub serves the version files at the permanent links, as GitHub does; a path it has no file for answers 404.
type fakeGitHub struct {
	files    map[string][]byte // path -> body
	status   map[string]int    // path -> an answer other than 200
	mu       sync.Mutex
	requests []string
}

func (f *fakeGitHub) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.URL.Path)
		f.mu.Unlock()
		if r.Header.Get("User-Agent") == "" {
			http.Error(w, "no user agent", http.StatusForbidden)
			return
		}
		if code, ok := f.status[r.URL.Path]; ok {
			http.Error(w, "status", code)
			return
		}
		if body, ok := f.files[r.URL.Path]; ok {
			_, _ = w.Write(body)
			return
		}
		http.NotFound(w, r)
	})
}

func (f *fakeGitHub) took() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	requests := f.requests
	f.requests = nil
	return requests
}

func (f *fakeGitHub) serve(t *testing.T) *Checker {
	t.Helper()
	server := httptest.NewServer(f.handler(t))
	t.Cleanup(server.Close)
	source, err := TestSource(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &Checker{Source: source, Timeout: 5 * time.Second}
}

// The acceptance scenario of #9 and #110: a 1.0.0-pre.1 build finds 1.0.0-pre.2 from the preview version file with
// previews on, before any stable release (the stable link answers 404), and nothing with previews off.
func TestCheck(t *testing.T) {
	preview := fileOf("1.0.0-pre.2")
	preview.Notes = "## Что нового\n\n* Апдейтер\n\n## Установка\n..."
	fake := &fakeGitHub{files: map[string][]byte{previewPath: preview.bytes(t)}}
	checker := fake.serve(t)
	ctx := context.Background()
	offer, err := checker.Check(ctx, Request{Current: "1.0.0-pre.1", AllowPreview: true, Platform: "windows-x64"})
	if err != nil {
		t.Fatal(err)
	}
	if offer == nil {
		t.Fatal("no offer")
	}
	base := checker.Source.DownloadURL
	if offer.Version.Tag() != "v1.0.0-pre.2" || !offer.Preview || offer.File != winFile ||
		offer.FileURL != base+"v1.0.0-pre.2/"+winFile || offer.SHA256 != sumB || offer.Size != 1000 ||
		offer.Notes != "* Апдейтер" || offer.PageURL != checker.Source.PageURL+"v1.0.0-pre.2" {
		t.Errorf("offer = %+v", offer)
	}
	if got := fake.took(); !slices.Equal(got, []string{stablePath, previewPath}) {
		t.Errorf("requests = %v, want the two version files only", got)
	}

	offer, err = checker.Check(ctx, Request{Current: "1.0.0-pre.1", AllowPreview: false, Platform: "windows-x64"})
	if err != nil || offer != nil {
		t.Errorf("previews off: %+v, %v", offer, err)
	}
	if got := fake.took(); !slices.Equal(got, []string{stablePath}) {
		t.Errorf("previews off: requests = %v, want the stable version file only", got)
	}
	offer, err = checker.Check(ctx, Request{Current: "1.0.0-pre.2", AllowPreview: true, Platform: "windows-x64"})
	if err != nil || offer != nil {
		t.Errorf("up to date: %+v, %v", offer, err)
	}

	// The first stable release: offered on both channels, and the preview channel takes the newer preview after it.
	fake.files[stablePath] = fileOf("1.0.0").bytes(t)
	for _, allowPreview := range []bool{false, true} {
		offer, err = checker.Check(ctx, Request{Current: "1.0.0-pre.2", AllowPreview: allowPreview, Platform: "linux-x64"})
		if err != nil || offer == nil || offer.Version.Tag() != "v1.0.0" || offer.Preview || offer.SHA256 != sumA ||
			offer.Size != 2000 || offer.FileURL != base+"v1.0.0/Crown-linux-x64.zip" {
			t.Errorf("stable, previews %v: %+v, %v", allowPreview, offer, err)
		}
	}
	fake.files[previewPath] = fileOf("1.1.0-pre.1").bytes(t)
	offer, err = checker.Check(ctx, Request{Current: "1.0.0", AllowPreview: true, Platform: "macos-arm64"})
	if err != nil || offer == nil || offer.Version.Tag() != "v1.1.0-pre.1" || offer.Size != 3000 {
		t.Errorf("preview after stable: %+v, %v", offer, err)
	}
	offer, err = checker.Check(ctx, Request{Current: "1.0.0", AllowPreview: false, Platform: "macos-arm64"})
	if err != nil || offer != nil {
		t.Errorf("stable channel on the newest stable: %+v, %v", offer, err)
	}
}

func TestCheckFailures(t *testing.T) {
	ctx := context.Background()
	request := Request{Current: "1.0.0-pre.1", AllowPreview: true, Platform: "windows-x64"}
	for name, files := range map[string]map[string][]byte{
		"a preview at the stable link":         {stablePath: fileOf("1.0.0-pre.2").bytes(t)},
		"a stable release at the preview link": {previewPath: fileOf("1.0.0").bytes(t)},
		"not JSON":                             {previewPath: []byte("<html>rate limited</html>")},
		"a newer format":                       {previewPath: []byte(`{"format":2,"version":"9.0.0-pre.1"}`)},
		"a broken stable file":                 {stablePath: []byte("{"), previewPath: fileOf("1.0.0-pre.2").bytes(t)},
	} {
		fake := &fakeGitHub{files: files}
		if offer, err := fake.serve(t).Check(ctx, request); err == nil {
			t.Errorf("%s: no error, offer %+v", name, offer)
		}
	}
	for _, code := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusInternalServerError} {
		fake := &fakeGitHub{files: map[string][]byte{stablePath: fileOf("1.0.0").bytes(t)}, status: map[string]int{previewPath: code}}
		if _, err := fake.serve(t).Check(ctx, request); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", code)) {
			t.Errorf("HTTP %d: err = %v", code, err)
		}
	}
	// No version file on either link: no release yet, not an error.
	empty := &fakeGitHub{}
	checker := empty.serve(t)
	if offer, err := checker.Check(ctx, request); err != nil || offer != nil {
		t.Errorf("no version files: %+v, %v", offer, err)
	}
	if _, err := checker.Check(ctx, Request{Current: "", Platform: "windows-x64"}); err == nil {
		t.Error("a build without a version: no error")
	}
	if _, err := checker.Check(ctx, Request{Current: "1.0.0", Platform: "windows-arm64"}); err == nil {
		t.Error("an unknown platform: no error")
	}
	if got := empty.took(); len(got) != 2 {
		t.Errorf("requests = %v: a bad request reached the network", got)
	}
}

func TestRetryClassification(t *testing.T) {
	for _, err := range []error{context.DeadlineExceeded, io.ErrUnexpectedEOF, &net.DNSError{Err: "failed"}, &statusError{code: 503}} {
		if !CanRetry(fmt.Errorf("wrapped: %w", err)) {
			t.Errorf("not retryable: %v", err)
		}
	}
	for _, err := range []error{context.Canceled, &tls.CertificateVerificationError{Err: io.EOF}, &statusError{code: 403}, fmt.Errorf("invalid release")} {
		if CanRetry(err) {
			t.Errorf("unexpected retry: %v", err)
		}
	}
}

// #110: every request goes through the dialer, the way the apps' traffic goes, also when it is refused there. The
// direct fetch that went around the VPN when the GitHub API limit was spent is gone.
func TestCheckNeverGoesDirect(t *testing.T) {
	direct := &fakeGitHub{files: map[string][]byte{previewPath: fileOf("1.0.0-pre.2").bytes(t)}}
	checker := direct.serve(t)
	proxy := &fakeGitHub{status: map[string]int{stablePath: http.StatusTooManyRequests, previewPath: http.StatusTooManyRequests}}
	exit := httptest.NewServer(proxy.handler(t))
	t.Cleanup(exit.Close)
	exitAddress := strings.TrimPrefix(exit.URL, "http://")
	checker.Dialer = func() DialFunc {
		return func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, exitAddress)
		}
	}
	_, err := checker.Check(context.Background(), Request{Current: "1.0.0-pre.1", AllowPreview: true, Platform: "windows-x64"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 429") {
		t.Errorf("err = %v, want the proxy's 429", err)
	}
	if got := direct.took(); len(got) != 0 {
		t.Errorf("directly: %v", got)
	}

	if !CanRetry(err) {
		t.Fatal("the caller was not offered a direct retry")
	}
	through := checker.Dialer
	checker.Dialer = nil
	request := Request{Current: "1.0.0-pre.1", AllowPreview: true, Platform: "windows-x64"}
	retried, err := checker.Check(context.Background(), request)
	if err != nil || retried == nil || retried.Version.Tag() != "v1.0.0-pre.2" {
		t.Fatalf("direct retry: %+v, %v", retried, err)
	}
	if got := direct.took(); len(got) != 2 {
		t.Fatalf("direct requests: %v", got)
	}
	checker.Dialer = through
	proxy.status = nil
	proxy.files = map[string][]byte{previewPath: fileOf("1.0.0-pre.3").bytes(t)}
	offer, err := checker.Check(context.Background(), Request{Current: "1.0.0-pre.1", AllowPreview: true, Platform: "windows-x64"})
	if err != nil || offer == nil || offer.Version.Tag() != "v1.0.0-pre.3" {
		t.Errorf("through the proxy: %+v, %v", offer, err)
	}
	if got := direct.took(); len(got) != 0 {
		t.Errorf("directly: %v", got)
	}
}

func TestCheckRefusesOversizedVersionFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"notes":"`))
		chunk := []byte(strings.Repeat("x", 1<<16))
		for range MaxVersionFileSize>>16 + 1 {
			_, _ = w.Write(chunk)
		}
		_, _ = w.Write([]byte(`"}`))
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
		_, _ = w.Write([]byte("{}"))
	})
	plain := httptest.NewServer(handler)
	t.Cleanup(plain.Close)
	secure := httptest.NewTLSServer(handler)
	t.Cleanup(secure.Close)
	for _, elsewhere := range []string{plain.URL, secure.URL} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere+r.URL.Path, http.StatusFound)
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
	const repo = "https://github.com/FolkiDevv/CrownDesktop/releases/"
	want := Source{
		StableURL:   repo + "latest/download/crown-update.json",
		PreviewURL:  repo + "download/preview/crown-update.json",
		DownloadURL: repo + "download/",
		PageURL:     repo + "tag/",
	}
	if GitHub != want {
		t.Errorf("GitHub = %+v", GitHub)
	}
	if len(Assets) != 3 {
		t.Errorf("Assets = %v", Assets)
	}
}
