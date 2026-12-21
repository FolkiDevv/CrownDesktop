// Package update finds the Crown release a client updates to (FolkiDevv/CrownDesktop#9): it reads the version file of
// the newest stable release and, with previews on, of the newest preview, picks the newest version the channel allows
// that is newer than the running one, and takes the SHA-256 and size of the platform's file from that version file.
// The client downloads the file, compares its SHA-256 with that one before it runs anything, and installs it.
//
// The releases are laid out by .github/workflows/release.yml (docs/agents/release.md): tags v<version> for stable
// releases and v<version>-pre.N pre-releases for previews; the files have no version in their names. Every release
// carries the version file VersionFile (FolkiDevv/CrownDesktop#110), so it sits at the permanent links of both channels:
// releases/latest/download/ for the newest stable release and releases/download/preview/ for the newest preview. These
// are plain downloads, not the GitHub API, so they have no per-address limit and go the way the apps' traffic goes.
//
// What a version file can and cannot do to a client:
//   - Only a version newer than the running one is offered: a release that went back (a deleted newer release, a
//     re-tagged older build) is not a downgrade path.
//   - Its version, tag and channel must agree with each other and with the link it came from: a preview at the
//     stable link, or the other way round, is refused, so it cannot reach the stable channel.
//   - The file is downloaded from the release of that version's tag, at a URL built here, not taken from the file.
//   - The SHA-256 comes from the same release as the file. It catches a broken or swapped download, not a release
//     published by someone with write access to the repository: that needs signed releases.
package update

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"ThroneCore/crown/update/route"
)

const (
	// VersionFile is the version file of every release, as script/release_version_file.py writes it. The name is a
	// contract (docs/agents/release.md): the permanent links of both channels end with it.
	VersionFile = "crown-update.json"
	// VersionFileFormat is the format of VersionFile this client reads. Fields may be added within a format; a file of
	// another format is refused, so a change old clients would misread needs a new number.
	VersionFileFormat = 1

	// MaxVersionFileSize bounds a version file: the notes are most of it, and a release body is under 128 KiB.
	MaxVersionFileSize = 1 << 20
	// MaxNotesBytes bounds the notes the client shows.
	MaxNotesBytes = 16 << 10
	// MaxFileSize bounds the size a version file may state for a file: the client stops a download past the stated size.
	MaxFileSize = 1 << 30
	// CheckTimeout bounds one check, both version files included.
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
	// StableURL is the version file of the newest stable release, PreviewURL that of the newest preview.
	StableURL  string
	PreviewURL string
	// DownloadURL + tag + "/" + file is a release's file.
	DownloadURL string
	// PageURL + tag is a release's page.
	PageURL string
}

// GitHub is FolkiDevv/CrownDesktop on GitHub. releases/latest follows the release marked Latest, which only a stable
// release is; preview is the rolling pre-release release.yml replaces with every preview.
var GitHub = Source{
	StableURL:   "https://github.com/FolkiDevv/CrownDesktop/releases/latest/download/" + VersionFile,
	PreviewURL:  "https://github.com/FolkiDevv/CrownDesktop/releases/download/preview/" + VersionFile,
	DownloadURL: "https://github.com/FolkiDevv/CrownDesktop/releases/download/",
	PageURL:     "https://github.com/FolkiDevv/CrownDesktop/releases/tag/",
}

// TestSource is a local server that stands in for GitHub in a test build, with GitHub's paths: base/latest/download/
// and base/download/preview/ answer the version files, base/download/<tag>/<file> the files, base/tag/<tag> a page.
// Only a loopback address over http is taken, so a source given over the socket cannot send the core anywhere else.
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
	return Source{
		StableURL:   root + "/latest/download/" + VersionFile,
		PreviewURL:  root + "/download/preview/" + VersionFile,
		DownloadURL: root + "/download/",
		PageURL:     root + "/tag/",
	}, nil
}

// Release is what a version file says of its release, checked by ParseRelease.
type Release struct {
	Version Version
	// Notes is the release body, as script/release_notes.sh writes it; Notes makes it what the client shows.
	Notes string
	// Files are the release files by name.
	Files map[string]File
}

// File is one release file in a version file.
type File struct {
	// SHA256 is lowercase hex.
	SHA256 string
	// Size is in bytes, 1 to MaxFileSize.
	Size int64
}

// versionFile is VersionFile as JSON.
type versionFile struct {
	Format  int    `json:"format"`
	Version string `json:"version"`
	Tag     string `json:"tag"`
	Channel string `json:"channel"`
	Notes   string `json:"notes"`
	Files   []struct {
		Name   string `json:"name"`
		SHA256 string `json:"sha256"`
		Size   int64  `json:"size"`
	} `json:"files"`
}

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ParseRelease reads a version file. Its format must be VersionFileFormat; its version a Crown version, its tag that
// version's tag and its channel "stable" or "preview" as the version is; every file must have a name given once, a
// SHA-256 of 64 lowercase hex digits and a size from 1 to MaxFileSize. Unknown fields are ignored.
func ParseRelease(data []byte) (Release, error) {
	var raw versionFile
	if err := json.Unmarshal(data, &raw); err != nil {
		return Release{}, fmt.Errorf("%s: %w", VersionFile, err)
	}
	if raw.Format != VersionFileFormat {
		return Release{}, fmt.Errorf("%s: format %d, this client reads %d", VersionFile, raw.Format, VersionFileFormat)
	}
	version, err := ParseVersion(raw.Version)
	if err != nil {
		return Release{}, fmt.Errorf("%s: %w", VersionFile, err)
	}
	if raw.Tag != version.Tag() {
		return Release{}, fmt.Errorf("%s: tag %q is not that of version %s", VersionFile, raw.Tag, version)
	}
	if want := channelOf(version); raw.Channel != want {
		return Release{}, fmt.Errorf("%s: channel %q, version %s is %s", VersionFile, raw.Channel, version, want)
	}
	release := Release{Version: version, Notes: raw.Notes, Files: make(map[string]File, len(raw.Files))}
	for _, f := range raw.Files {
		if f.Name == "" {
			return Release{}, fmt.Errorf("%s: a file without a name", VersionFile)
		}
		if _, twice := release.Files[f.Name]; twice {
			return Release{}, fmt.Errorf("%s lists %q twice", VersionFile, f.Name)
		}
		if !sha256Pattern.MatchString(f.SHA256) {
			return Release{}, fmt.Errorf("%s: %q has no SHA-256", VersionFile, f.Name)
		}
		if f.Size < 1 || f.Size > MaxFileSize {
			return Release{}, fmt.Errorf("%s: %q has the size %d", VersionFile, f.Name, f.Size)
		}
		release.Files[f.Name] = File{SHA256: f.SHA256, Size: f.Size}
	}
	return release, nil
}

func channelOf(v Version) string {
	if v.Stable() {
		return "stable"
	}
	return "preview"
}

// Select picks the newest release newer than current that the channel allows: stable releases only, or previews as
// well with allowPreview. A release counts only with file in it. ok is false when none does.
func Select(releases []Release, current Version, allowPreview bool, file string) (choice Release, ok bool) {
	for _, release := range releases {
		if !release.Version.Stable() && !allowPreview {
			continue
		}
		if release.Version.Compare(current) <= 0 || (ok && release.Version.Compare(choice.Version) <= 0) {
			continue
		}
		if _, has := release.Files[file]; !has {
			continue
		}
		choice, ok = release, true
	}
	return choice, ok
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
	// File is the platform's file, FileURL where to download it, SHA256 its sum (lowercase hex) and Size its size in
	// bytes, both from the version file.
	File    string
	FileURL string
	SHA256  string
	Size    int64
}

// channelLink is where a channel's version file is.
type channelLink struct {
	address string
	// name is "stable" or "preview", as channelOf.
	name string
}

// Check reads the version files of the channels the request allows and returns the update, nil when there is none
// newer. A version file the server does not have (404) is a channel without a release: before the first stable
// release, and for the seconds release.yml takes to replace the preview release.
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

	channels := []channelLink{{c.Source.StableURL, "stable"}}
	if request.AllowPreview {
		channels = append(channels, channelLink{c.Source.PreviewURL, "preview"})
	}
	var releases []Release
	for _, channel := range channels {
		data, err := get(ctx, client, channel.address, MaxVersionFileSize)
		var status *statusError
		if errors.As(err, &status) && status.code == http.StatusNotFound {
			continue
		}
		if err != nil {
			return nil, err
		}
		release, err := ParseRelease(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", channel.address, err)
		}
		// The link says the channel: a preview at the stable link would reach the stable channel.
		if channelOf(release.Version) != channel.name {
			return nil, fmt.Errorf("%s: version %s is not a %s release", channel.address, release.Version, channel.name)
		}
		releases = append(releases, release)
	}
	choice, ok := Select(releases, current, request.AllowPreview, file)
	if !ok {
		return nil, nil
	}
	tag := choice.Version.Tag()
	asset := choice.Files[file]
	return &Offer{
		Version: choice.Version,
		Preview: !choice.Version.Stable(),
		Notes:   Notes(choice.Notes),
		PageURL: c.Source.PageURL + tag,
		File:    file,
		FileURL: c.Source.DownloadURL + tag + "/" + file,
		SHA256:  asset.SHA256,
		Size:    asset.Size,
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

// CanRetry distinguishes transport failures from TLS policy, redirect,
// parsing and integrity failures.
func CanRetry(err error) bool {
	var status *statusError
	var cert *tls.CertificateVerificationError
	var op *net.OpError
	var dns *net.DNSError
	switch {
	case err == nil, errors.Is(err, context.Canceled), errors.As(err, &cert):
		return false
	case errors.As(err, &status):
		return route.NextRoute("tunnel", "http", int32(status.code), true, true, false) == "direct"
	case errors.As(err, &op), errors.As(err, &dns), errors.Is(err, context.DeadlineExceeded), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return route.NextRoute("tunnel", "network", 0, true, true, false) == "direct"
	default:
		return false
	}
}

func get(ctx context.Context, client *http.Client, address string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "Crown-updater")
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
