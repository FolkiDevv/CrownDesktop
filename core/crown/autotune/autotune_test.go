package autotune

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/internal/boxmain"

	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/common/json/badoption"
)

const (
	managed   = "Авто"
	managedWL = "Авто · белые списки"
	user      = "mine"
)

var (
	now     = time.Unix(1_000_000, 0)
	allowed = checkconfig.Config{Version: 1, ProbesAllowed: []string{"https://vk.com/", "https://ya.ru/"}}
)

func parse(t *testing.T, config string) *option.Options {
	t.Helper()
	options, err := json.UnmarshalExtendedContext[option.Options](include.Context(context.Background()), []byte(config))
	if err != nil {
		t.Fatalf("core is built against unpatched sing-box? run core-patches/apply.sh: %v", err)
	}
	return &options
}

func fixture(t *testing.T) *option.Options {
	t.Helper()
	data, err := os.ReadFile("testdata/config.json")
	if err != nil {
		t.Fatal(err)
	}
	return parse(t, string(data))
}

func params(networkSince time.Time) Params {
	return Params{ManagedTags: []string{managed, managedWL}, Config: allowed, NetworkSince: networkSince, Now: now}
}

func apply(t *testing.T, options *option.Options, p Params) {
	t.Helper()
	if err := Apply(options, p); err != nil {
		t.Fatal(err)
	}
}

func selector(t *testing.T, options *option.Options, tag string) *option.AutoSelectorOutboundOptions {
	t.Helper()
	for _, outbound := range options.Outbounds {
		if outbound.Tag == tag {
			return outbound.Options.(*option.AutoSelectorOutboundOptions)
		}
	}
	t.Fatalf("no outbound %q", tag)
	return nil
}

func marshal(t *testing.T, ctx context.Context, value any) string {
	t.Helper()
	data, err := json.MarshalContext(ctx, value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A selector with one warm result per age, the managed one.
func withWarm(t *testing.T, ages ...uint32) *option.Options {
	t.Helper()
	options := parse(t, `{"outbounds": [{"type": "auto-selector", "tag": "Авто", "outbounds": ["a"]}]}`)
	s := selector(t, options, managed)
	for _, age := range ages {
		s.Warm = append(s.Warm, option.AutoSelectorWarmEntry{Tag: "a", RTT: 40, Age: age})
	}
	return options
}

func ages(warm []option.AutoSelectorWarmEntry) []uint32 {
	out := []uint32{}
	for _, entry := range warm {
		out = append(out, entry.Age)
	}
	return out
}

func assertAges(t *testing.T, s *option.AutoSelectorOutboundOptions, want ...uint32) {
	t.Helper()
	if got := ages(s.Warm); !slices.Equal(got, want) {
		t.Fatalf("warm ages: want %v, got %v", want, got)
	}
}

func restoreSelected(s *option.AutoSelectorOutboundOptions) string {
	switch {
	case s.RestoreSelected == nil:
		return "unset"
	case *s.RestoreSelected:
		return "true"
	default:
		return "false"
	}
}

// ------------------------------------------------------------------------------------------ WarmCutoffTest (Crown)

// theSameNetworkCountsFromWhenTheSessionFirstSawIt: the cutoff is the second the session first saw the network.
func TestTheSameNetworkCountsFromWhenTheSessionFirstSawIt(t *testing.T) {
	options := withWarm(t, 599, 600, 601)
	apply(t, options, params(now.Add(-600*time.Second+999*time.Millisecond)))
	assertAges(t, selector(t, options, managed), 599, 600)
}

// anotherNetworkCountsNothing, anUnknownNetworkCountsNothing: the client passes a zero NetworkSince for both.
func TestAnUnknownNetworkCountsNothing(t *testing.T) {
	options := withWarm(t, 0, 60, 600)
	apply(t, options, params(time.Time{}))
	s := selector(t, options, managed)
	if s.Warm != nil {
		t.Fatalf("an unknown network: want no warm results, got %v", ages(s.Warm))
	}
	if restoreSelected(s) != "false" {
		t.Fatalf("results were dropped: want restore_selected false, got %s", restoreSelected(s))
	}
}

func TestASightingAfterNowNeverCutsPastNow(t *testing.T) {
	options := withWarm(t, 0, 1)
	apply(t, options, params(now.Add(60*time.Second)))
	assertAges(t, selector(t, options, managed), 0)
}

func TestTheWarmHealthLeavesOutResultsBeforeTheCutoff(t *testing.T) {
	options := fixture(t)
	apply(t, options, params(now.Add(-300*time.Second)))
	s := selector(t, options, managed)
	if len(s.Warm) != 1 || s.Warm[0].RTT != 55 || s.Warm[0].Age != 60 {
		t.Fatalf("want only the result after the cutoff (rtt 55, age 60), got %+v", s.Warm)
	}
	// Results were dropped: the core must not start from the cache file's pick of the other network either.
	if restoreSelected(s) != "false" {
		t.Fatalf("want restore_selected false, got %s", restoreSelected(s))
	}
}

func TestWithTheCutoffAtTheBuildNoWarmHealthIsPassed(t *testing.T) {
	options := fixture(t)
	apply(t, options, params(now))
	s := selector(t, options, managed)
	if s.Warm != nil || restoreSelected(s) != "false" {
		t.Fatalf("want no warm and restore_selected false, got %v and %s", ages(s.Warm), restoreSelected(s))
	}
	// Marshalled, the field is gone rather than an empty list.
	if text := marshal(t, include.Context(context.Background()), s); strings.Contains(text, `"warm"`) {
		t.Fatalf("an empty warm list is still written: %s", text)
	}
}

// Nothing dropped (no stored results at all): the core keeps its own restore of the last pick.
func TestWithNothingDroppedTheLastPickIsRestoredAsBefore(t *testing.T) {
	options := fixture(t)
	apply(t, options, params(now))
	if s := selector(t, options, managedWL); restoreSelected(s) != "unset" {
		t.Fatalf("no warm results: want restore_selected unset, got %s", restoreSelected(s))
	}
}

func TestWithoutACutoffEveryValidResultIsWarm(t *testing.T) {
	options := fixture(t)
	apply(t, options, params(now.Add(-time.Hour)))
	s := selector(t, options, managed)
	assertAges(t, s, 600, 600, 60)
	if restoreSelected(s) != "unset" {
		t.Fatalf("nothing dropped: want restore_selected unset, got %s", restoreSelected(s))
	}
}

// ------------------------------------------------------------------------------ ManagedAutoProbeTimeoutTest (Crown)

func TestAManagedSelectorGetsTheShortTimeout(t *testing.T) {
	options := fixture(t)
	apply(t, options, params(now))
	for _, tag := range []string{managed, managedWL} {
		if got := time.Duration(selector(t, options, tag).Timeout); got != 3500*time.Millisecond {
			t.Fatalf("%s: want timeout 3.5s, got %v", tag, got)
		}
	}
}

// A selector the user made keeps the core's default: no timeout in its config.
func TestAUserSelectorsConfigHasNoTimeout(t *testing.T) {
	options := fixture(t)
	apply(t, options, params(now))
	if got := selector(t, options, user).Timeout; got != 0 {
		t.Fatalf("user selector: want no timeout, got %v", time.Duration(got))
	}
}

// The value stays above the slowest whole check measured on a working server (2.84 s on edge) and below the watch
// interval, so a failed check of the active server ends before the next one is due.
func TestTheTimeoutFitsBetweenAnEdgeCheckAndTheWatchInterval(t *testing.T) {
	if ProbeTimeout <= 2840*time.Millisecond || ProbeTimeout >= WatchInterval {
		t.Fatalf("timeout %v is outside (2.84s, %v)", ProbeTimeout, WatchInterval)
	}
}

// ---------------------------------------------------------------------------------------- ManagedAutoTest (Crown)

// watchIntervalOfTheConfig: a managed selector watches every 5 s, never above its own interval; others keep theirs.
func TestWatchIntervalOfTheConfig(t *testing.T) {
	options := fixture(t)
	apply(t, options, params(now))
	for tag, want := range map[string]time.Duration{managed: 5 * time.Second, managedWL: 3 * time.Second, user: 15 * time.Second} {
		if got := time.Duration(selector(t, options, tag).WatchInterval); got != want {
			t.Fatalf("%s: want watch_interval %v, got %v", tag, want, got)
		}
	}
	// Without an interval the core's default of a minute applies, so the watch is 5 s.
	options = withWarm(t)
	apply(t, options, params(now))
	if got := time.Duration(selector(t, options, managed).WatchInterval); got != 5*time.Second {
		t.Fatalf("no interval: want watch_interval 5s, got %v", got)
	}
}

// theNetworkCheckIsTheFirstAllowedProbe.
func TestTheNetworkCheckIsTheFirstAllowedProbe(t *testing.T) {
	if got := ConnectivityURL(allowed); got != "https://vk.com/" {
		t.Fatalf("want the first allowed probe, got %q", got)
	}
	bundled := checkconfig.Bundled()
	if got := ConnectivityURL(bundled); got != bundled.ProbesAllowed[0] {
		t.Fatalf("bundled: want %q, got %q", bundled.ProbesAllowed[0], got)
	}
}

// A refused address is skipped; with none left the fallback is used (never with a parsed config.json).
func TestARefusedProbeIsSkipped(t *testing.T) {
	config := checkconfig.Config{ProbesAllowed: []string{"ftp://vk.com/", "https://ya.ru:0/", "https://mail.ru/"}}
	if got := ConnectivityURL(config); got != "https://mail.ru/" {
		t.Fatalf("want the first address that passes, got %q", got)
	}
	config.ProbesAllowed = config.ProbesAllowed[:2]
	if got := ConnectivityURL(config); got != FallbackConnectivityURL {
		t.Fatalf("want the fallback, got %q", got)
	}
	if got := ConnectivityURL(checkconfig.Config{}); got != FallbackConnectivityURL {
		t.Fatalf("no probes: want the fallback, got %q", got)
	}
}

// ManagedAutoConfigTest: the managed selector checks the network with the configured address, not the global direct
// test URL the client put there; a user selector keeps its own.
func TestTheManagedSelectorChecksTheNetworkWithTheConfiguredAddress(t *testing.T) {
	options := fixture(t)
	apply(t, options, params(now))
	for tag, want := range map[string]string{managed: "https://vk.com/", managedWL: "https://vk.com/", user: "https://blocked.example/"} {
		if got := selector(t, options, tag).ConnectivityURL; got != want {
			t.Fatalf("%s: want connectivity_url %q, got %q", tag, want, got)
		}
	}
}

// ------------------------------------------------------------------------------------------------------ desktop

func TestIsAutoSelectorURL(t *testing.T) {
	for text, want := range map[string]bool{
		"https://ya.ru/":                 true,
		"http://ya.ru":                   true,
		"HTTPS://ya.ru/path?q=1#f":       true,
		"  https://ya.ru/  ":             true,
		"https://user@ya.ru:443/":        true,
		"https://[2001:db8::1]:8443/":    true,
		"https://192.0.2.1/generate_204": true,
		"":                               false,
		"ya.ru":                          false,
		"ftp://ya.ru/":                   false,
		"https:ya.ru":                    false,
		"https://":                       false,
		"https:///path":                  false,
		"https://ya.ru:0/":               false,
		"https://ya.ru:65536/":           false,
		"https://ya.ru:http/":            false,
		"https://ya .ru/":                false,
		"https://ya.ru/\u00a0":           true, // NBSP is white space to QString::trimmed and Kotlin trim()
		"https://[2001:db8::1/":          false,
		"https://[2001:db8::1]x/":        false,
		"https://ya<ru/":                 false,
		// What the core's net/url cannot parse: it would fail every network check.
		"https://ya.ru/\x00":   false,
		"https://ya.ru/%ZZ":    false,
		"https://ya.ru:+80/":   false,
		"https://a:b:80/":      false,
		"https://ya.ru/%D0%B0": true,
	} {
		if got := IsAutoSelectorURL(text); got != want {
			t.Errorf("IsAutoSelectorURL(%q) = %v, want %v", text, got, want)
		}
	}
}

// Apply touches only the listed auto-selectors: the user's one and every other outbound stay as built.
func TestAUserSelectorIsLeftAlone(t *testing.T) {
	ctx := include.Context(context.Background())
	before := fixture(t)
	after := fixture(t)
	apply(t, after, params(now.Add(-300*time.Second)))
	for i := range before.Outbounds {
		if tag := before.Outbounds[i].Tag; tag == managed || tag == managedWL {
			continue
		}
		if b, a := marshal(t, ctx, before.Outbounds[i]), marshal(t, ctx, after.Outbounds[i]); b != a {
			t.Fatalf("outbound %q changed:\n%s\n%s", before.Outbounds[i].Tag, b, a)
		}
	}
	// The fields autotune does not own stay on the managed selector too.
	b, a := selector(t, before, managed), selector(t, after, managed)
	a.Timeout, a.WatchInterval, a.ConnectivityURL, a.Warm, a.RestoreSelected = b.Timeout, b.WatchInterval, b.ConnectivityURL, b.Warm, b.RestoreSelected
	if bt, at := marshal(t, ctx, b), marshal(t, ctx, a); bt != at {
		t.Fatalf("other fields of the managed selector changed:\n%s\n%s", bt, at)
	}
}

func TestAMissingTagIsSkipped(t *testing.T) {
	options := fixture(t)
	p := params(now)
	p.ManagedTags = []string{"gone", managed}
	apply(t, options, p)
	if got := time.Duration(selector(t, options, managed).Timeout); got != ProbeTimeout {
		t.Fatalf("the present tag is still tuned: want %v, got %v", ProbeTimeout, got)
	}
}

func TestAManagedTagOfAnotherTypeFails(t *testing.T) {
	options := fixture(t)
	p := params(now)
	p.ManagedTags = []string{"direct"}
	if err := Apply(options, p); err == nil {
		t.Fatal("a managed tag of a direct outbound: want an error")
	}
}

// The core takes the tuned config: it parses with the patched options (restore_selected) and passes boxmain.Check.
func TestTheTunedConfigPassesTheCoreCheck(t *testing.T) {
	ctx := include.Context(context.Background())
	options := fixture(t)
	apply(t, options, params(now.Add(-300*time.Second)))
	content := marshal(t, ctx, options)
	for _, want := range []string{`"restore_selected":false`, `"timeout":"3.5s"`, `"connectivity_url":"https://vk.com/"`} {
		if !strings.Contains(content, want) {
			t.Fatalf("tuned config lacks %s: %s", want, content)
		}
	}
	if err := boxmain.Check([]byte(content)); err != nil {
		t.Fatalf("boxmain.Check: %v", err)
	}
	// Parsed again, the values survive the round trip.
	again := parse(t, content)
	s := selector(t, again, managed)
	if time.Duration(s.Timeout) != ProbeTimeout || s.WatchInterval != badoption.Duration(WatchInterval) || restoreSelected(s) != "false" {
		t.Fatalf("round trip lost the tuning: %+v", s)
	}
}
