package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"ThroneCore/crown/auto"
	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/update"
)

const testSum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// releaseServer answers the version file of the preview v1.0.0-pre.2 at the preview link and none at the stable
// link (no stable release yet), as GitHub would.
func releaseServer(t *testing.T) *httptest.Server {
	t.Helper()
	versionFile := map[string]any{
		"format":  update.VersionFileFormat,
		"version": "1.0.0-pre.2",
		"tag":     "v1.0.0-pre.2",
		"channel": "preview",
		"notes":   "## Что нового\n\n* Апдейтер\n\n## Установка\n",
		"files": []map[string]any{
			{"name": "Crown-Setup-windows-x64.exe", "sha256": testSum, "size": 42},
			{"name": "Crown-linux-x64.zip", "sha256": testSum, "size": 43},
		},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download/preview/" + update.VersionFile:
			_ = json.NewEncoder(w).Encode(versionFile)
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
	if previous != update.GitHub || !strings.HasPrefix(previous.StableURL, "https://github.com/FolkiDevv/CrownDesktop/releases/") {
		t.Errorf("default source = %+v", previous)
	}
}

func TestCheckUpdateRefusesForeignSource(t *testing.T) {
	request := &CheckUpdateRequest{CurrentVersion: "1.0.0", Platform: "windows-x64", Source: "https://example.com:443"}
	if err := call(t, "CrownCheckUpdate", request, &CheckUpdateResponse{}); err == nil {
		t.Error("a source outside loopback was taken")
	}
}

func TestUpdateRouteRechecksWhitelist(t *testing.T) {
	watcher := useFake(t)
	wiringAccess.Lock()
	original := coreDialer
	coreDialer = checkconfig.DialFunc(func(context.Context, string, string) (net.Conn, error) { return nil, context.Canceled })
	wiringAccess.Unlock()
	t.Cleanup(func() { wiringAccess.Lock(); coreDialer = original; wiringAccess.Unlock() })
	request := &UpdateRouteRequest{TunnelAvailable: true, DirectAllowed: true}
	var response UpdateRouteResponse
	if err := call(t, "CrownNextUpdateRoute", request, &response); err != nil || response.Route != "tunnel" {
		t.Fatalf("first: %v %v", response.Route, err)
	}
	watcher.setState(auto.State{Session: true, WhitelistRules: true})
	request.Previous = "tunnel"
	request.Failure = "network"
	response.Reset()
	if err := call(t, "CrownNextUpdateRoute", request, &response); err != nil || response.Route != "" {
		t.Fatalf("after policy change: %v %v", response.Route, err)
	}
}

func TestUpdateRouteRejectsUnknown(t *testing.T) {
	for _, r := range []string{"unknown", "tunnel"} {
		request := &CheckUpdateRequest{CurrentVersion: "1.0.0", Platform: "windows-x64", Route: r}
		if err := call(t, "CrownCheckUpdate", request, &CheckUpdateResponse{}); err == nil {
			t.Errorf("%q with no tunnel was accepted", r)
		}
	}
}

func TestIdleUpdatesUseSystemNetwork(t *testing.T) {
	watcher := useFake(t)
	watcher.setState(auto.State{WhitelistRules: true})
	server := releaseServer(t)
	previous := updateSource
	t.Cleanup(func() { updateSource = previous })
	updateSource, _ = update.TestSource(server.URL)
	for _, tc := range []struct {
		previous string
		allowed  bool
		want     string
	}{
		{"", true, "direct"}, {"", false, ""}, {"tunnel", true, ""},
	} {
		request := &UpdateRouteRequest{Previous: tc.previous, Failure: "network", DirectAllowed: tc.allowed}
		var response UpdateRouteResponse
		if err := call(t, "CrownNextUpdateRoute", request, &response); err != nil || response.Route != tc.want {
			t.Fatalf("%+v: %q, %v", tc, response.Route, err)
		}
	}
	request := &CheckUpdateRequest{CurrentVersion: "1.0.0-pre.1", AllowPreview: true, Platform: "windows-x64", Route: "system"}
	var found CheckUpdateResponse
	if err := call(t, "CrownCheckUpdate", request, &found); err != nil || !found.Found {
		t.Fatalf("system route: %v, %v", found.Found, err)
	}
	request.Route = "direct"
	if err := call(t, "CrownCheckUpdate", request, &CheckUpdateResponse{}); err == nil {
		t.Fatal("bound retry unexpectedly permitted while idle")
	}
}
