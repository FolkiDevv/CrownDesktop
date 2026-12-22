package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"ThroneCore/crown/auto"
	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/telemetry/sender"
	"ThroneCore/crown/update"
)

func TestUpdateNetworkResponse(t *testing.T) {
	wifi := netwatch.Network{Handle: 1, Index: 3, Name: "wifi0"}
	if got := updateNetworkResponse(wifi, false); got.InterfaceIndex != 3 || got.InterfaceName != wifi.Name {
		t.Fatalf("wrong physical interface: %v", got)
	}
	for _, n := range []netwatch.Network{
		{Index: 3, Name: "wifi0"},
		{Handle: 1, Name: "wifi0"},
		{Handle: 1, Index: -1, Name: "wifi0"},
		{Handle: 1, Index: 3},
	} {
		if got := updateNetworkResponse(n, false); got.InterfaceIndex != 0 || got.InterfaceName != "" {
			t.Fatalf("unexpected interface for %v: %v", n, got)
		}
	}
	if got := updateNetworkResponse(wifi, true); got.InterfaceIndex != 0 || got.InterfaceName != "" {
		t.Fatalf("unexpected interface with foreign VPN: %v", got)
	}
}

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
	request.CheckId, request.Route = rand.Text(), "direct"
	response.Reset()
	if err := call(t, "CrownCheckUpdate", request, &response); err != nil || response.GetFound() {
		t.Errorf("previews off: %v, %v", &response, err)
	}
}

func TestCancelBeforeFirstAttempt(t *testing.T) {
	id := rand.Text()
	for _, cancelled := range []string{id, rand.Text()} {
		if _, err := CancelUpdateCheck(t.Context(), &CancelUpdateCheckRequest{CheckId: cancelled}); err != nil {
			t.Fatal(err)
		}
	}
	req := &CheckUpdateRequest{CheckId: id, Route: "system"}
	if _, err := CheckUpdate(t.Context(), req); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled first attempt after delayed RPC: %v", err)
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

func TestUpdateRetryEndpoints(t *testing.T) {
	useFake(t)
	// Both servers receive requests for the same nominal release origin. The
	// production RPC selects the dialer; only the network endpoints are fake.
	var viaTunnel, viaDirect atomic.Int32
	var tunnelStatus, directStatus atomic.Int32
	serving := make(chan struct{})
	endpoint := func(count, status *atomic.Int32) sender.Dial {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			count.Add(1)
			code := int(status.Load())
			if code == 0 {
				close(serving)
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
				}
				return
			}
			if code == http.StatusOK {
				_ = json.NewEncoder(w).Encode(map[string]any{"format": update.VersionFileFormat, "version": "2.0.0", "tag": "v2.0.0", "channel": "stable", "files": []map[string]any{{"name": "Crown-Setup-windows-x64.exe", "sha256": testSum, "size": 42}}})
				return
			}
			w.WriteHeader(code)
		}))
		t.Cleanup(server.Close)
		return func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		}
	}
	tunnel := endpoint(&viaTunnel, &tunnelStatus)
	direct := endpoint(&viaDirect, &directStatus)
	oldSource, oldRoutes := updateSource, updateRoutes
	oldDial := currentDialer()
	t.Cleanup(func() {
		updateSource, updateRoutes = oldSource, oldRoutes
		wiringAccess.Lock()
		coreDialer = oldDial
		wiringAccess.Unlock()
	})
	updateSource, _ = update.TestSource("http://127.0.0.1:1")
	updateRoutes = func() sender.Routes { return sender.Routes{Core: tunnel, Direct: direct} }
	wiringAccess.Lock()
	coreDialer = checkconfig.DialFunc(tunnel)
	wiringAccess.Unlock()
	for _, tc := range []struct {
		name                  string
		first, second         int32
		permit, cancel, found bool
		wantDirect            int32
	}{
		{"success", 200, 200, true, false, true, 0},
		{"retry", 503, 200, true, false, true, 1},
		{"both-fail", 503, 502, true, false, false, 1},
		{"forbidden", 503, 200, false, false, false, 0},
		{"cancel-between", 503, 200, true, true, false, 0},
		{"permanent", 403, 200, true, false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			viaTunnel.Store(0)
			viaDirect.Store(0)
			tunnelStatus.Store(tc.first)
			directStatus.Store(tc.second)
			req := &CheckUpdateRequest{CheckId: rand.Text(), CurrentVersion: "1.0.0", Platform: "windows-x64"}
			plan := &UpdateRouteRequest{CheckId: req.CheckId, TunnelAvailable: true, DirectAllowed: tc.permit}
			var found bool
			for range 2 {
				var selected UpdateRouteResponse
				if err := call(t, "CrownNextUpdateRoute", plan, &selected); err != nil {
					t.Fatal(err)
				}
				if selected.Route == "" {
					break
				}
				req.Route = selected.Route
				var response CheckUpdateResponse
				if err := call(t, "CrownCheckUpdate", req, &response); err != nil {
					break
				}
				found = response.Found
				if response.RetryableError == "" {
					break
				}
				if tc.cancel {
					if err := call(t, "CrownCancelUpdateCheck", &CancelUpdateCheckRequest{CheckId: req.CheckId}, &CancelUpdateCheckResponse{}); err != nil {
						t.Fatal(err)
					}
					// Cancellation runs on another thread. An older RPC can arrive last.
					if _, err := CancelUpdateCheck(t.Context(), &CancelUpdateCheckRequest{CheckId: "older"}); err != nil {
						t.Fatal(err)
					}
					req.Route = "direct"
					if _, err := CheckUpdate(t.Context(), req); !errors.Is(err, context.Canceled) {
						t.Fatalf("cancelled retry after delayed RPC: %v", err)
					}
				}
				plan.Previous, plan.Failure = selected.Route, "network"
			}
			if found != tc.found || viaTunnel.Load() != 1 || viaDirect.Load() != tc.wantDirect {
				t.Fatalf("found=%v tunnel=%d direct=%d", found, viaTunnel.Load(), viaDirect.Load())
			}
		})
	}
	tunnelStatus.Store(0)
	viaDirect.Store(0)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req := &CheckUpdateRequest{CheckId: rand.Text(), Route: "tunnel", CurrentVersion: "1.0.0", Platform: "windows-x64"}
	done := make(chan error, 1)
	go func() { _, err := CheckUpdate(ctx, req); done <- err }()
	select {
	case <-serving:
	case <-ctx.Done():
		t.Fatal("request did not reach tunnel")
	}
	if err := call(t, "CrownCancelUpdateCheck", &CancelUpdateCheckRequest{CheckId: req.CheckId}, &CancelUpdateCheckResponse{}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("in-flight request: %v", err)
	}
	req.Route = "direct"
	if _, err := CheckUpdate(ctx, req); !errors.Is(err, context.Canceled) || viaDirect.Load() != 0 {
		t.Fatalf("late retry: %v direct=%d", err, viaDirect.Load())
	}
}
