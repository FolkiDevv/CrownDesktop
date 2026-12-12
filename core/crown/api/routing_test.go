package api

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"ThroneCore/crown/routing"

	"google.golang.org/protobuf/proto"
)

func TestGetRoutingServicesAnswersTheListForThisOS(t *testing.T) {
	previous := RoutingServices
	t.Cleanup(func() { RoutingServices = previous })
	list, err := routing.Parse([]byte(`{"version": 7,
	  "groups": [{"id": "games", "title": "Популярные игры"}, {"id": "empty", "title": "Пусто"}],
	  "services": [
	    {"id": "twitch", "title": "Twitch", "subtitle": "Видео", "default": "direct", "rules": [
	      {"ruleSets": [{"source": "roscomvpn", "name": "twitch-ads"}], "direction": "vpn"},
	      {"ruleSets": [{"source": "metacubex", "name": "twitch"}]}]},
	    {"id": "game", "group": "games", "title": "Game", "default": "direct", "rules": [
	      {"processes": {"windows": ["game.exe"], "linux": ["game"], "macos": ["Game"]}}]}
	  ]}`))
	if err != nil {
		t.Fatal(err)
	}
	RoutingServices = func() routing.List { return list }

	// Through the dispatch table, as the client calls it.
	payload, err := Handlers()["CrownGetRoutingServices"](context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var response GetRoutingServicesResponse
	if err := proto.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	if response.GetVersion() != 7 || len(response.GetServices()) != 2 {
		t.Fatalf("got %v", &response)
	}
	if groups := response.GetGroups(); len(groups) != 1 || groups[0].GetId() != "games" || groups[0].GetTitle() != "Популярные игры" {
		t.Errorf("groups: %v", groups)
	}
	twitch := response.GetServices()[0]
	if twitch.GetId() != "twitch" || twitch.GetSubtitle() != "Видео" || twitch.GetDefaultDirection() != "direct" || len(twitch.GetRules()) != 2 {
		t.Fatalf("twitch: %v", twitch)
	}
	ads, video := twitch.GetRules()[0], twitch.GetRules()[1]
	if ads.GetFixedDirection() != "vpn" || video.GetFixedDirection() != "" {
		t.Errorf("directions: %q %q", ads.GetFixedDirection(), video.GetFixedDirection())
	}
	if got := strings.Join(ads.GetRuleSets(), ","); got != "https://raw.githubusercontent.com/hydraponique/roscomvpn-geosite/release/sing-box/twitch-ads.srs" {
		t.Errorf("twitch-ads: %s", got)
	}
	if got := strings.Join(video.GetRuleSets(), ","); got != "geosite-twitch" {
		t.Errorf("twitch: %s", got)
	}
	want := map[string]string{"windows": "game.exe", "linux": "game", "darwin": "Game"}[runtime.GOOS]
	if got := strings.Join(response.GetServices()[1].GetRules()[0].GetProcessNames(), ","); got != want {
		t.Errorf("process names on %s: %q, want %q", runtime.GOOS, got, want)
	}
}

func TestRoutingServicesBeforeSetupIsBundled(t *testing.T) {
	wiringAccess.Lock()
	previous := routingStore
	routingStore = nil
	wiringAccess.Unlock()
	t.Cleanup(func() {
		wiringAccess.Lock()
		routingStore = previous
		wiringAccess.Unlock()
	})
	if got := storedRoutingServices(); got.Version != routing.Bundled().Version || len(got.Services) != len(routing.Bundled().Services) {
		t.Errorf("got version %d", got.Version)
	}
}

func TestNewRoutingStoreKeepsElevatedCopyInMemory(t *testing.T) {
	if path := newRoutingStore(t.TempDir(), true).Path(); path != "" {
		t.Errorf("elevated store writes to %s", path)
	}
	if path := newRoutingStore("", false).Path(); path != "" {
		t.Errorf("store without data dir writes to %s", path)
	}
	if path := newRoutingStore(t.TempDir(), false).Path(); path == "" {
		t.Errorf("store with a data dir keeps no file")
	}
}
