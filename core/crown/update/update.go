// Package update finds the Crown release a client updates to (FolkiDevv/CrownDesktop#9): it reads the releases of
// FolkiDevv/CrownDesktop, picks the newest one the update channel allows that is newer than the running version, and
// reads the SHA-256 of the platform's file from the SHA256SUMS of that same release. The client downloads the file,
// compares its SHA-256 with that one before it runs anything, and installs it.
//
// The releases are laid out by .github/workflows/release.yml (docs/agents/release.md): tags v<version> for stable
// releases and v<version>-pre.N pre-releases for previews; the files have no version in their names. The rolling
// pre-release "preview" is not a version and is never offered.
//
// What a release can and cannot do to a client:
//   - Only a version newer than the running one is offered: a release that went back (a deleted newer release, a
//     re-tagged older build) is not a downgrade path.
//   - A tag must be a Crown version, and its pre-release mark must agree with it: a preview marked as a stable
//     release, or the other way round, is skipped, so it cannot reach the stable channel.
//   - The file and SHA256SUMS are downloaded from the release of that version's tag, at URLs built here, not taken
//     from the API's answer.
//   - SHA256SUMS comes from the same place as the file. It catches a broken or swapped download, not a release
//     published by someone with write access to the repository: that needs signed releases.
package update

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// SumsFile is the checksum file of every release: "<sha256>  <file>" lines, as sha256sum writes them.
	SumsFile = "SHA256SUMS"

	// MaxReleasesSize bounds the release list: 50 releases with notes are well under it.
	MaxReleasesSize = 8 << 20
	// MaxSumsSize bounds SHA256SUMS: three lines in a release.
	MaxSumsSize = 64 << 10
	// MaxNotesBytes bounds the notes the client shows.
	MaxNotesBytes = 16 << 10
	// CheckTimeout bounds one check, both downloads included.
	CheckTimeout = 30 * time.Second
)

// Assets are the release files by platform, as release.yml publishes them. The names are a contract
// (docs/agents/release.md): they carry no version, so they are fixed download links.
var Assets = map[string]string{
	"windows-x64": "Crown-Setup-windows-x64.exe",
	"linux-x64":   "Crown-linux-x64.zip",
	"macos-arm64": "Crown-macos-arm64.zip",
}

// Source is where the releases are read from.
type Source struct {
	// ReleasesURL answers the release list in the form of GitHub's "list releases".
	ReleasesURL string
	// DownloadURL + tag + "/" + file is a release's file.
	DownloadURL string
	// PageURL + tag is a release's page.
	PageURL string
}

// GitHub is FolkiDevv/CrownDesktop on GitHub. The list is newest first; 50 releases reach back past every preview
// release.yml keeps.
var GitHub = Source{
	ReleasesURL: "https://api.github.com/repos/FolkiDevv/CrownDesktop/releases?per_page=50",
	DownloadURL: "https://github.com/FolkiDevv/CrownDesktop/releases/download/",
	PageURL:     "https://github.com/FolkiDevv/CrownDesktop/releases/tag/",
}

// TestSource is a local server that stands in for GitHub in a test build: base/releases answers the list,
// base/download/<tag>/<file> the files, base/tag/<tag> a page. Only a loopback address over http is taken, so a
// source given over the socket cannot send the core anywhere else.
func TestSource(base string) (Source, error) {
	u, err := url.Parse(base)
	if err != nil {
		return Source{}, fmt.Errorf("update source %q: %w", base, err)
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") ||
		u.Port() == "" || ip == nil || !ip.IsLoopback() {
		return Source{}, fmt.Errorf("update source %q: only http://<loopback>:<port> is taken", base)
	}
	root := "http://" + u.Host
	return Source{ReleasesURL: root + "/releases", DownloadURL: root + "/download/", PageURL: root + "/tag/"}, nil
}

// Release is what a release list says of one release; the fields of GitHub's answer that the choice needs.
type Release struct {
	TagName    string  `json:"tag_name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Body       string  `json:"body"`
	Assets     []Asset `json:"assets"`
}

// Asset is one file of a Release.
type Asset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// Choice is the release Select picked.
type Choice struct {
	Version Version
	Release Release
	// Size of the platform's file in bytes, as the list says; 0 when it does not.
	Size int64
}

// Select picks the newest release newer than current that the channel allows: stable releases only, or previews as
// well with allowPreview. A release counts only with both file and SHA256SUMS in it. ok is false when none does.
func Select(releases []Release, current Version, allowPreview bool, file string) (choice Choice, ok bool) {
	for _, release := range releases {
		if release.Draft {
			continue
		}
		version, err := ParseTag(release.TagName)
		if err != nil || release.Prerelease == version.Stable() {
			continue
		}
		if !version.Stable() && !allowPreview {
			continue
		}
		if version.Compare(current) <= 0 || (ok && version.Compare(choice.Version) <= 0) {
			continue
		}
		size, hasFile := assetSize(release, file)
		if _, hasSums := assetSize(release, SumsFile); !hasFile || !hasSums {
			continue
		}
		choice, ok = Choice{Version: version, Release: release, Size: size}, true
	}
	return choice, ok
}

func assetSize(release Release, name string) (int64, bool) {
	for _, asset := range release.Assets {
		if asset.Name == name {
			return max(asset.Size, 0), true
		}
	}
	return 0, false
}

// ParseSums finds the SHA-256 of file in a SHA256SUMS: lowercase hex. A file listed twice with different sums, or a
// line that is not "<64 hex> <file>" with one or two spaces or " *" between them, is an error.
func ParseSums(data []byte, file string) (string, error) {
	var found string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		sum, name, ok := strings.Cut(line, " ")
		if !ok || len(sum) != 64 {
			return "", fmt.Errorf("%s: malformed line %q", SumsFile, line)
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return "", fmt.Errorf("%s: malformed line %q", SumsFile, line)
		}
		// sha256sum writes "  " in text mode and " *" in binary mode; one space is a common hand-written form.
		name = strings.TrimPrefix(strings.TrimPrefix(name, " "), "*")
		if name != file {
			continue
		}
		sum = strings.ToLower(sum)
		if found != "" && found != sum {
			return "", fmt.Errorf("%s lists %s twice with different sums", SumsFile, file)
		}
		found = sum
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("%s: %w", SumsFile, err)
	}
	if found == "" {
		return "", fmt.Errorf("%s does not list %s", SumsFile, file)
	}
	return found, nil
}

// Notes are the changes of a release body as script/release_notes.sh writes it: the text above "## Установка"
// (downloads and how to install, which an update does not need), without the "## Что нового" heading and the
// "Все изменения:" link, with runs of blank lines made one. At most MaxNotesBytes, cut at a line.
func Notes(body string) string {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	var lines []string
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## Установка") {
			break
		}
		if trimmed == "## Что нового" || strings.HasPrefix(trimmed, "Все изменения:") {
			continue
		}
		// One blank line where the dropped lines leave several.
		if trimmed == "" && len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
			continue
		}
		lines = append(lines, line)
	}
	notes := strings.TrimSpace(strings.Join(lines, "\n"))
	// Crown shows the notes as Markdown, and Qt loads what an image or an HTML tag names, a file:// one from any host
	// on Windows: an image stays a link, a tag text.
	for strings.Contains(notes, "![") {
		notes = strings.ReplaceAll(notes, "![", "[")
	}
	notes = strings.ReplaceAll(notes, "<", "&lt;")
	if len(notes) <= MaxNotesBytes {
		return notes
	}
	cut := notes[:MaxNotesBytes]
	if i := strings.LastIndexByte(cut, '\n'); i > 0 {
		cut = cut[:i]
	}
	for !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return strings.TrimSpace(cut) + "\n…"
}

// DialFunc opens a TCP connection for a download.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// Checker looks for an update at Source.
type Checker struct {
	Source Source
	// Dialer returns how the next download reaches the network; nil, or a nil DialFunc, dials directly.
	Dialer func() DialFunc
	// Timeout bounds one Check; CheckTimeout by default.
	Timeout time.Duration
}

// Request is what the client asks a Check.
type Request struct {
	// Current is the running version (NKR_VERSION).
	Current string
	// AllowPreview takes previews too; otherwise stable releases only.
	AllowPreview bool
	// Platform is a key of Assets.
	Platform string
}

// Offer is the update a Check found.
type Offer struct {
	Version Version
	Preview bool
	// Notes are the changes (Notes of the release body).
	Notes   string
	PageURL string
	// File is the platform's file, FileURL where to download it, SHA256 its sum from the release's SHA256SUMS
	// (lowercase hex) and Size its size from the list (0 when unknown).
	File    string
	FileURL string
	SHA256  string
	Size    int64
}

// Check reads the release list and returns the update, nil when there is none newer.
func (c *Checker) Check(ctx context.Context, request Request) (*Offer, error) {
	current, err := ParseVersion(request.Current)
	if err != nil {
		return nil, fmt.Errorf("the running version: %w", err)
	}
	file, ok := Assets[request.Platform]
	if !ok {
		return nil, fmt.Errorf("no release file for platform %q", request.Platform)
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = CheckTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var dial DialFunc
	if c.Dialer != nil {
		dial = c.Dialer()
	}
	client, closeClient := newClient(dial)
	defer closeClient()

	data, err := get(ctx, client, c.Source.ReleasesURL, MaxReleasesSize, true)
	// Without a token GitHub answers 60 API requests an hour per address, and the users of one VPN server share its
	// address: when they have used them up, the list comes directly. The files have no such limit.
	var status *statusError
	if dial != nil && errors.As(err, &status) && (status.code == http.StatusForbidden || status.code == http.StatusTooManyRequests) {
		direct, closeDirect := newClient(nil)
		defer closeDirect()
		data, err = get(ctx, direct, c.Source.ReleasesURL, MaxReleasesSize, true)
	}
	if err != nil {
		return nil, err
	}
	var releases []Release
	if err := json.Unmarshal(data, &releases); err != nil {
		return nil, fmt.Errorf("the release list: %w", err)
	}
	choice, ok := Select(releases, current, request.AllowPreview, file)
	if !ok {
		return nil, nil
	}
	tag := choice.Version.Tag()
	sums, err := get(ctx, client, c.Source.DownloadURL+tag+"/"+SumsFile, MaxSumsSize, false)
	if err != nil {
		return nil, err
	}
	sum, err := ParseSums(sums, file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", tag, err)
	}
	return &Offer{
		Version: choice.Version,
		Preview: !choice.Version.Stable(),
		Notes:   Notes(choice.Release.Body),
		PageURL: c.Source.PageURL + tag,
		File:    file,
		FileURL: c.Source.DownloadURL + tag + "/" + file,
		SHA256:  sum,
		Size:    choice.Size,
	}, nil
}

// newClient connects through dial, or directly when it is nil.
func newClient(dial DialFunc) (*http.Client, func()) {
	transport := &http.Transport{
		Proxy:             nil,
		ForceAttemptHTTP2: true,
		DisableKeepAlives: true,
		DialContext:       dial,
	}
	if dial == nil {
		transport.DialContext = (&net.Dialer{}).DialContext
	}
	client := &http.Client{
		Transport: transport,
		// GitHub redirects a release file to its storage host. A redirect goes only from https to https: never down
		// from https, and never from a test source on loopback to another host.
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if via[0].URL.Scheme != "https" || request.URL.Scheme != "https" {
				return fmt.Errorf("redirect to %s", request.URL.Redacted())
			}
			return nil
		},
	}
	return client, transport.CloseIdleConnections
}

// statusError is an answer other than 200.
type statusError struct {
	address string
	code    int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("%s: HTTP %d", e.address, e.code)
}

func get(ctx context.Context, client *http.Client, address string, limit int64, api bool) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "Crown-updater")
	if api {
		request.Header.Set("Accept", "application/vnd.github+json")
		request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, &statusError{address: address, code: response.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", address, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s: larger than %d bytes", address, limit)
	}
	return data, nil
}
