package connection

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The connection events from reference inputs (Crown T/telemetry/ConnectionEventsTest): a foreign server leaves
// nothing but {"foreign": true}, whatever its name, address or error text.

var (
	own          = OwnServer("Own NL-1")
	foreign      = Server{Own: false, Name: "Foreign DE 203.0.113.77"}
	foreignError = "dial tcp 203.0.113.77:8443: connect: connection refused (foreign.example.net)"
)

// foreignTraces are what a foreign server must never leave in an event.
var foreignTraces = []string{"203.0.113.77", "8443", "Foreign DE", "foreign.example.net", "connection refused"}

func encode(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// assertJSON compares value's JSON with want's, as objects.
func assertJSON(t *testing.T, want string, value any) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal([]byte(want), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(encode(t, value)), &b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("want %s, have %s", want, encode(t, value))
	}
}

func assertNoForeign(t *testing.T, value any) {
	t.Helper()
	text := encode(t, value)
	for _, trace := range foreignTraces {
		if strings.Contains(text, trace) {
			t.Fatalf("%s leaked: %s", trace, text)
		}
	}
}

func has(fields Fields, key string) bool {
	_, found := fields[key]
	return found
}

func TestServerRefOfOwnAndForeign(t *testing.T) {
	assertJSON(t, `{"name":"Own NL-1"}`, own)
	assertJSON(t, `{"foreign":true}`, foreign)
	assertJSON(t, `{"foreign":true}`, Foreign)
	if name := OwnServer(strings.Repeat("x", 500)).Name; len(name) != 200 {
		t.Fatalf("name of %d characters", len(name))
	}
	// Characters, not bytes: a Cyrillic name is not cut inside a letter.
	if name := OwnServer(strings.Repeat("я", 300)).Name; len([]rune(name)) != 200 || !strings.HasSuffix(name, "я") {
		t.Fatalf("cut %q", name)
	}
}

func TestFailedStartOnForeignServerHasKindOnly(t *testing.T) {
	connectMs := int64(1200)
	fields := ConnectAttempt(false, &connectMs, nil, ErrorCore, false, foreign, false)
	assertNoForeign(t, fields)
	if fields["outcome"] != "failed" || fields["error_kind"] != "core" {
		t.Fatal(fields)
	}
	assertJSON(t, `{"foreign":true}`, fields["server"])
	if has(fields, "error_text") || has(fields, "first_ok_ms") || has(fields, "connect_ms") {
		t.Fatal(fields)
	}
}

func TestFailedStartOnOwnServerHasKindOnly(t *testing.T) {
	// The error text carries hosts, addresses and ports even for an own server: never sent.
	connectMs := int64(10)
	assertJSON(t, `{"outcome":"failed","mode":"manual","server":{"name":"Own NL-1"},"restore":false,"error_kind":"rule_set"}`,
		ConnectAttempt(false, &connectMs, nil, ErrorRuleSet, false, own, false))
}

func TestAutoProbesBetweenPolls(t *testing.T) {
	check := func(successes, failures, wantOK, wantFailed int) {
		t.Helper()
		if successes != wantOK || failures != wantFailed {
			t.Fatalf("(%d, %d), want (%d, %d)", successes, failures, wantOK, wantFailed)
		}
	}
	// A dead member with a full failure window: the window counter no longer moves, the probes do.
	s, f := NewProbes(1, false, true, 0)
	check(s, f, 0, 1)
	s, f = NewProbes(3, true, false, 9)
	check(s, f, 3, 0)
	// A failure, then two successes.
	s, f = NewProbes(3, true, true, 2)
	check(s, f, 2, 1)
	s, f = NewProbes(2, true, true, 5)
	check(s, f, 1, 1)
	// A new core (counter back to 0) or nothing new.
	s, f = NewProbes(-40, true, false, 1)
	check(s, f, 0, 0)
	s, f = NewProbes(0, false, false, 1)
	check(s, f, 0, 0)
}

func TestConnectedAttemptHasTimesAndNullFirstOK(t *testing.T) {
	connectMs := int64(900)
	fields := ConnectAttempt(true, &connectMs, nil, "", true, own, true)
	if fields["outcome"] != "connected" || fields["mode"] != "auto" || fields["restore"] != true || fields["connect_ms"] != int64(900) {
		t.Fatal(fields)
	}
	if value, found := fields["first_ok_ms"]; !found || value != nil {
		t.Fatalf("first_ok_ms %v, %v", value, found)
	}
	if has(fields, "error_kind") {
		t.Fatal(fields)
	}
	if !strings.Contains(encode(t, fields), `"first_ok_ms":null`) {
		t.Fatal(encode(t, fields))
	}
	okMs := int64(4200)
	ok := ConnectAttempt(true, &connectMs, &okMs, "", false, foreign, false)
	if ok["first_ok_ms"] != int64(4200) {
		t.Fatal(ok)
	}
	assertNoForeign(t, ok)
}

func TestFirstOKOnlyWithinTheWindow(t *testing.T) {
	at := func(ms int64) *int64 { return &ms }
	if got := FirstOK(10_000, at(11_500)); got == nil || *got != 1500 {
		t.Fatal(got)
	}
	for _, okAt := range []*int64{at(10_000 + 60_001), nil, at(9_000)} {
		if got := FirstOK(10_000, okAt); got != nil {
			t.Fatalf("%v: %d", okAt, *got)
		}
	}
}

func TestSessionEndReasons(t *testing.T) {
	restarts := 2
	assertJSON(t, `{"duration_s":3600,"reason":"revoked","restarts":2}`, SessionEnd(3600, EndRevoked, &restarts))
	if fields := SessionEnd(5, EndConsentMissing, nil); has(fields, "restarts") {
		t.Fatal(fields)
	}
	if want := []string{"user", "app", "revoked", "start_failed", "no_profile", "consent_missing", "farewell"}; !slices.Equal(EndReasons, want) {
		t.Fatal(EndReasons)
	}
	// A clock that went back is no negative duration.
	if fields := SessionEnd(-3, EndUser, nil); fields["duration_s"] != int64(0) {
		t.Fatal(fields)
	}
}

func TestAutoSwitchFromForeignHasNoReasonNorStats(t *testing.T) {
	stats := &NodeStats{AvgMs: 120, MinMs: 80, MaxMs: 900, Failures: 3, DialFail: 1}
	fields := AutoSwitch(foreign, own, "member failed: "+foreignError, stats)
	assertNoForeign(t, fields)
	if has(fields, "reason") || has(fields, "from_stats") {
		t.Fatal(fields)
	}
	assertJSON(t, `{"foreign":true}`, fields["from"])
	toForeign := AutoSwitch(own, foreign, foreignError, stats)
	assertNoForeign(t, toForeign)
	if has(toForeign, "reason") || toForeign["from_stats"].(NodeStats).AvgMs != 120 {
		t.Fatal(toForeign)
	}
}

func TestAutoSwitchBetweenOwnServers(t *testing.T) {
	fields := AutoSwitch(own, OwnServer("Own FI-2"), "faster member", &NodeStats{1, 2, 3, 4, 5})
	if fields["reason"] != "faster member" {
		t.Fatal(fields)
	}
	// Any other text (a later core could put an error with a URL there) goes only as "other".
	odd := AutoSwitch(own, OwnServer("Own FI-2"), `probe Post "https://dns.example/tok": eof`, nil)
	if odd["reason"] != "other" {
		t.Fatal(odd)
	}
	assertJSON(t, `{"avg_ms":1,"min_ms":2,"max_ms":3,"failures":4,"dial_fail":5}`, fields["from_stats"])
}

func TestAutoRebuildCountsOnlyWhenExhausted(t *testing.T) {
	no, yes := false, true
	assertJSON(t, `{"trigger":"exhausted","members_probed":8,"alive":0,"qualified":0,"has_network":false}`,
		AutoRebuild(RebuildExhausted, &RebuildCounts{8, 0, 0}, &no))
	assertJSON(t, `{"trigger":"pin"}`, AutoRebuild(RebuildPin, &RebuildCounts{8, 1, 1}, &yes))
}

func TestRegimeChange(t *testing.T) {
	assertJSON(t, `{"from":"normal","to":"whitelist"}`, RegimeChange("normal", "whitelist"))
	if fields := RegimeChange(strings.Repeat("a", 40), "b"); len(fields["from"].(string)) != MaxRegime {
		t.Fatal(fields)
	}
}

// The kind of a failed Start of the desktop core, from its error; never the text.
func TestStartErrorKinds(t *testing.T) {
	for text, want := range map[string]string{
		"set up the system DNS: access denied":                               ErrorLocalDNS,
		"initialize rule-set[2]: download https://203.0.113.77/geo.srs: EOF": ErrorRuleSet,
		"open geoip.db: no such file":                                        ErrorGeoOther,
		"download geosite: timeout":                                          ErrorGeoDownload,
		"initialize outbound[3]: parse vless uuid":                           ErrorInvalidServer,
		"initialize outbound[2]: lookup geosite.example.net: no such host":   ErrorInvalidServer,
		"start inbound/mixed[mixed-in]: listen tcp 127.0.0.1:2080: bind":     ErrorCore,
	} {
		if got := StartErrorKind(errors.New(text)); got != want {
			t.Fatalf("%q: %s, want %s", text, got, want)
		}
	}
	if got := StartErrorKind(nil); got != ErrorOther {
		t.Fatal(got)
	}
}
