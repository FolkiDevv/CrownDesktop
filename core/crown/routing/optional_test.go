package routing

import (
	"slices"
	"testing"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
)

func optionalTestList(t *testing.T) List {
	t.Helper()
	list, err := Parse([]byte(`{"version": 1, "services": [
	  {"id": "twitch", "title": "Twitch", "default": "direct", "rules": [
	    {"ruleSets": [{"source": "roscomvpn", "name": "twitch-ads"}], "direction": "vpn"},
	    {"ruleSets": [{"source": "metacubex", "name": "twitch"}]}]},
	  {"id": "ea", "title": "EA", "default": "direct", "rules": [
	    {"ruleSets": [{"source": "metacubex", "name": "ea"}]}]},
	  {"id": "games", "title": "Games", "default": "direct", "rules": [
	    {"ruleSets": [{"source": "metacubex", "name": "ea"}, {"source": "metacubex", "name": "steam"}]}]}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func remoteSet(tag, url string) option.RuleSet {
	return option.RuleSet{Type: C.RuleSetTypeRemote, Tag: []string{tag}, Format: C.RuleSetFormatBinary,
		RemoteOptions: option.RemoteRuleSet{URL: url}}
}

func TestMarkOptionalMarksOnlyServiceRuleSets(t *testing.T) {
	list := optionalTestList(t)
	twitchAds := RuleSet{Source: "roscomvpn", Name: "twitch-ads"}.URL()
	options := &option.Options{Route: &option.RouteOptions{RuleSet: []option.RuleSet{
		// A built-in list name through a mirror: matched by its tag.
		remoteSet("geosite-ea", "https://mirror.example/geosite-ea.srs"),
		// A set the client's list lacks goes by its URL under a hashed tag.
		remoteSet("rs-1a2b", twitchAds),
		// The «Умный» base and the user's own sets stay required.
		remoteSet("geoip-ru", "https://mirror.example/geoip-ru.srs"),
		remoteSet("own", "https://example.org/own.srs"),
		{Type: C.RuleSetTypeInline, Tag: []string{"geosite-steam"}},
	}}}

	marked := MarkOptional(options, list)

	optional := map[string]bool{}
	for _, set := range options.Route.RuleSet {
		optional[set.Tag[0]] = set.RemoteOptions.Optional
	}
	want := map[string]bool{"geosite-ea": true, "rs-1a2b": true, "geoip-ru": false, "own": false, "geosite-steam": false}
	for tag, wanted := range want {
		if optional[tag] != wanted {
			t.Errorf("%s: optional %t, want %t", tag, optional[tag], wanted)
		}
	}
	if got := marked["geosite-ea"]; !slices.Equal(got, []string{"ea", "games"}) {
		t.Errorf("geosite-ea belongs to %v, want [ea games]", got)
	}
	if got := marked["rs-1a2b"]; !slices.Equal(got, []string{"twitch"}) {
		t.Errorf("twitch-ads belongs to %v, want [twitch]", got)
	}
	if len(marked) != 2 {
		t.Errorf("marked %v, want two tags", marked)
	}
}

func TestMarkOptionalWithoutRouteOrServices(t *testing.T) {
	if marked := MarkOptional(&option.Options{}, optionalTestList(t)); marked != nil {
		t.Errorf("no route: marked %v", marked)
	}
	options := &option.Options{Route: &option.RouteOptions{RuleSet: []option.RuleSet{remoteSet("geosite-ea", "https://x/ea.srs")}}}
	if marked := MarkOptional(options, List{}); marked != nil || options.Route.RuleSet[0].RemoteOptions.Optional {
		t.Errorf("empty list: marked %v", marked)
	}
}
