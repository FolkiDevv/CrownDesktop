package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"ThroneCore/crown/update"
)

const testSum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// releaseServer answers a release list with v1.0.0-pre.1, v1.0.0-pre.2 and the rolling preview, and the
// SHA256SUMS of v1.0.0-pre.2, as GitHub would.
func releaseServer(t *testing.T) *httptest.Server {
	t.Helper()
	assets := []update.Asset{{Name: "Crown-Setup-windows-x64.exe", Size: 42}, {Name: update.SumsFile}}
	releases := []update.Release{
		{TagName: "preview", Prerelease: true, Assets: assets},
		{TagName: "v1.0.0-pre.2", Prerelease: true, Body: "## Что нового\n\n* Апдейтер\n\n## Установка\n", Assets: assets},
		{TagName: "v1.0.0-pre.1", Prerelease: true, Assets: assets},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			_ = json.NewEncoder(w).Encode(releases)
		case "/download/v1.0.0-pre.2/SHA256SUMS":
			_, _ = w.Write([]byte(testSum + "  Crown-Setup-windows-x64.exe\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestCheckUpdateFromTestSource(t *testing.T) {
	server := releaseServer(t)
	var response CheckUpdateResponse
	request := &CheckUpdateRequest{CurrentVersion: "1.0.0-pre.1", AllowPreview: true, Platform: "windows-x64", Source: server.URL}
	if err := call(t, "CrownCheckUpdate", request, &response); err != nil {
		t.Fatal(err)
	}
	want := &CheckUpdateResponse{
		Found:   true,
		Version: "1.0.0-pre.2",
		Preview: true,
		Notes:   "* Апдейтер",
		PageUrl: server.URL + "/tag/v1.0.0-pre.2",
		File:    "Crown-Setup-windows-x64.exe",
		FileUrl: server.URL + "/download/v1.0.0-pre.2/Crown-Setup-windows-x64.exe",
		Sha256:  testSum,
		Size:    42,
	}
	if !proto.Equal(&response, want) {
		t.Errorf("response = %v\nwant       %v", &response, want)
	}

	request.AllowPreview = false
	response.Reset()
	if err := call(t, "CrownCheckUpdate", request, &response); err != nil || response.GetFound() {
		t.Errorf("previews off: %v, %v", &response, err)
	}
}

func TestCheckUpdateUsesGitHubWithoutSource(t *testing.T) {
	server := releaseServer(t)
	previous := updateSource
	t.Cleanup(func() { updateSource = previous })
	updateSource, _ = update.TestSource(server.URL)
	var response CheckUpdateResponse
	request := &CheckUpdateRequest{CurrentVersion: "1.0.0-pre.1", AllowPreview: true, Platform: "windows-x64"}
	if err := call(t, "CrownCheckUpdate", request, &response); err != nil || response.GetVersion() != "1.0.0-pre.2" {
		t.Errorf("response = %v, %v", &response, err)
	}
	if !strings.HasPrefix(previous.ReleasesURL, "https://api.github.com/repos/FolkiDevv/CrownDesktop/") {
		t.Errorf("default source = %+v", previous)
	}
}

func TestCheckUpdateRefusesForeignSource(t *testing.T) {
	request := &CheckUpdateRequest{CurrentVersion: "1.0.0", Platform: "windows-x64", Source: "https://example.com:443"}
	if err := call(t, "CrownCheckUpdate", request, &CheckUpdateResponse{}); err == nil {
		t.Error("a source outside loopback was taken")
	}
}
