package redact

import (
	"encoding/json"
	"reflect"
	"testing"
)

// What the cleaning takes and what it leaves: only real credentials become secret values — never a profile, group,
// history or rule `id` — and the names of the other profiles (foreign, manual, Custom) become their server's label,
// whole names only. All values are made up. The scenarios of ReportRedactorScopeTest.kt.

const (
	ownHost  = "nl1.own-scope-test.example"
	userUUID = "b1a2c3d4-0000-4abc-8def-00000000beef"
	// As the app stores an «Auto» profile: its members by profile id, numbers.
	autoProfile = `{"type":"autoselector","name":"Auto","gid":3,"gids":[3,4],"pinned_id":2,"passive":true,"history":[{"id":1,"ms":120},{"id":2},{"id":5},{"id":6},{"id":19},{"id":20}]}`
	ownProfile  = `{"type":"vless","name":"Own 1","server":"` + ownHost + `","server_port":443,"uuid":"` + userUUID + `"}`
)

func ownRedactor(t *testing.T, more ...string) *Redactor {
	var servers, values []string
	for _, p := range append([]string{autoProfile, ownProfile}, more...) {
		var fields struct{ Server string }
		if err := json.Unmarshal([]byte(p), &fields); err != nil {
			t.Fatal(err)
		}
		servers = append(servers, ServerNames(fields.Server, p)...)
		values = append(values, SecretValues(p)...)
	}
	return New(servers, nil, values, map[string]string{ownHost: "Own 1"}, nil)
}

func TestTheAutoselectorsHistoryIDsAreNoSecrets(t *testing.T) {
	if got := SecretValues(autoProfile); len(got) != 0 {
		t.Error(got)
	}
	r := ownRedactor(t)
	assertEq(t, "2026/12/03 17:16:01 [Info] outbound/vless[Own 1]: dial <server:Own 1>:443 in 19 ms, 2 of 20, /19 /20",
		r.Redact("2026/12/03 17:16:01 [Info] outbound/vless[Own 1]: dial "+ownHost+":443 in 19 ms, 2 of 20, /19 /20"))
	assertEq(t, "12-03 17:16:05.006  1234  1250 I Auto: picked 5 then 6", r.Redact("12-03 17:16:05.006  1234  1250 I Auto: picked 5 then 6"))
}

// jsonString writes s as a JSON string.
func jsonString(t *testing.T, v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestANumericProfileIDBesideARealUserIDOnlyTheUserIDIsSecret(t *testing.T) {
	// A Custom profile with an Xray config: the user id sits in vnext[].users[].id; the profile has a number id, and
	// the routing section (not a server of the profile) is not walked.
	xray := `{"outbounds":[{"protocol":"vless","settings":{"vnext":[{"address":"xr.custom-scope-test.example","port":443,"users":[{"id":"` + userUUID + `","encryption":"none"}]}]}},` +
		`{"protocol":"trojan","settings":{"servers":[{"address":"tr.custom-scope-test.example","port":443,"password":"Tr0janPassScope"}]}}],` +
		`"routing":{"rules":[{"id":"rule-direct","outboundTag":"direct"}]}}`
	custom := `{"id":7,"type":"custom","name":"My Xray","config":` + jsonString(t, xray) + `}`
	values := SecretValues(custom)
	if !contains(values, userUUID) || !contains(values, "Tr0janPassScope") || contains(values, "7") || contains(values, "rule-direct") {
		t.Error(values)
	}
	// A user id of Xray that is not in the UUID form (Xray maps any string to one) is still a credential in users[].
	named := `{"outbounds":[{"protocol":"vmess","settings":{"vnext":[{"users":[{"id":"just-a-user-pass","alterId":0}]}]}}]}`
	if got := SecretValues(`{"type":"custom","config":` + jsonString(t, named) + `}`); !reflect.DeepEqual([]string{"just-a-user-pass"}, got) {
		t.Error(got)
	}
	// A string id is a credential wherever it sits; a number never.
	if got := SecretValues(`{"id":"` + userUUID + `","group":{"id":12}}`); !reflect.DeepEqual([]string{userUUID}, got) {
		t.Error(got)
	}
	if got := SecretValues(`{"id":12,"users":[{"id":34}]}`); len(got) != 0 {
		t.Error(got)
	}
}

// The app's own Xray VLESS profile keeps its id flat in `settings`, and Xray takes any string or the UUID form without
// dashes: masked in the log and in config.json, beside a number id that stays.
func TestAFlatXrayVLESSIDOfAnyForm(t *testing.T) {
	for _, id := range []string{"alice-pass-2024", "0123456789abcdef0123456789abcdef"} {
		host := "flat.scope-test.example"
		p := `{"protocol":"vless","settings":{"address":"` + host + `","port":443,"id":"` + id + `","encryption":"none"},"history":[{"id":3}]}`
		if got := SecretValues(p); !reflect.DeepEqual([]string{id}, got) {
			t.Error(got)
		}
		r := New(ServerNames(host, p), nil, SecretValues(p), nil, nil)
		config := r.RedactJSON(`{"xray":{"outbounds":[` + p + `]},"n":3}`)
		assertNotContains(t, config, id)
		if decode(t, config)["n"].(float64) != 3 {
			t.Error(config)
		}
		assertEq(t, "[Warn] vless: user <redacted> rejected after 3 s", r.Redact("[Warn] vless: user "+id+" rejected after 3 s"))
	}
}

func TestSettingsThatMerelyContainKeyOrAuthAreNoSecrets(t *testing.T) {
	openvpn := `{"type":"openvpn","key_direction":1,"rekey_after_time":3600,"rekey_timeout":20,"auth_retry":"nointeract","password_authentication_disabled":true,"bypass_domain":["lan"]}`
	if got := SecretValues(openvpn); len(got) != 0 {
		t.Error(got)
	}
	if got := SecretValues(`{"private_key":"Pr1vKeyScope=","key_direction":1}`); !reflect.DeepEqual([]string{"Pr1vKeyScope="}, got) {
		t.Error(got)
	}
}

// A short real password stays masked where it stands as a credential, and wherever it stands alone: a whole number or
// word, never inside a longer one. A long numeric one is not taken out of a longer number (a timestamp).
func TestAShortRealPassword(t *testing.T) {
	r := ownRedactor(t,
		`{"type":"socks","server":"s.scope-test.example","password":4321}`,
		`{"type":"http","server":"h.scope-test.example","password":"qz7"}`,
		`{"type":"socks","server":"l.scope-test.example","password":"98765432"}`,
	)
	assertEq(t, "[Warn] socks: password=<redacted> rejected", r.Redact("[Warn] socks: password=4321 rejected"))
	assertEq(t, "[Warn] rejected credential <redacted>", r.Redact("[Warn] rejected credential 4321"))
	assertEq(t, "[Info] 14321 4321ms v4321 1.4321 10.0.43.21", r.Redact("[Info] 14321 4321ms v4321 1.4321 10.0.43.21"))
	assertEq(t, "[Warn] rejected <redacted>, qz77 ok", r.Redact("[Warn] rejected qz7, qz77 ok"))
	assertEq(t, "[Warn] id<redacted> x", r.Redact("[Warn] id98765432 x"))
	assertEq(t, "[Info] at 1798765432123 ms", r.Redact("[Info] at 1798765432123 ms"))
	// As a JSON value under its credential key it is masked as well.
	assertEq(t, "<redacted>", decode(t, r.RedactJSON(`{"password":4321}`))["password"].(string))
}

func TestReportNumbersAndTimestampsAreUntouched(t *testing.T) {
	r := ownRedactor(t)
	out := decode(t, r.RedactJSON(`{"format":2,"servers":{"total":19,"ok":1},"elapsed_ms":20,"steps":[{"elapsed_ms":5,"at":"17:16:06"}]}`))
	for _, c := range []struct {
		got  any
		want float64
	}{
		{out["format"], 2}, {path(out, "servers", "total"), 19}, {path(out, "servers", "ok"), 1},
		{out["elapsed_ms"], 20}, {path(out, "steps", 0, "elapsed_ms"), 5},
	} {
		if c.got != c.want {
			t.Error(c.got, c.want)
		}
	}
	assertEq(t, "17:16:06", path(out, "steps", 0, "at").(string))
	config := decode(t, r.RedactJSON(`{"route":{"rules":[{"ip_cidr":["10.0.0.0/19","172.16.0.0/20"]}]}}`))
	assertEq(t, "10.0.0.0/19", path(config, "route", "rules", 0, "ip_cidr", 0).(string))
}

// ------------------------------------------------------------------------------------------------ names

const (
	foreignHost = "edge.foreign-scope-test.example"
	manualIP    = "203.0.113.45"
	customHost  = "custom.scope-test.example"
)

func TestANameThatIsItsHostGetsTheHostsLabel(t *testing.T) {
	r := New([]string{ownHost, foreignHost, manualIP}, nil, nil, map[string]string{ownHost: "Own 1"},
		map[string]string{foreignHost: foreignHost, "Manual": manualIP})
	assertEq(t, "[Info] dial <server-1> ok, <server-2> down", r.Redact("[Info] dial "+foreignHost+" ok, Manual down"))
}

func TestANameWithSpacesAndEmoji(t *testing.T) {
	r := New([]string{ownHost, foreignHost, customHost}, nil, nil, map[string]string{ownHost: "Own 1"},
		map[string]string{"🇩🇪 Германия Fast": foreignHost, "My  custom": customHost})
	assertEq(t, "[Info] outbound/vless[<server-1>]: selected; <server-2> next", r.Redact("[Info] outbound/vless[🇩🇪 Германия Fast]: selected; My  custom next"))
	// In the JSON files too: a value and a key.
	config := decode(t, r.RedactJSON(`{"outbounds":[{"tag":"🇩🇪 Германия Fast"}],"stats":{"My  custom":3}}`))
	assertEq(t, "<server-1>", path(config, "outbounds", 0, "tag").(string))
	if path(config, "stats", "<server-2>") != float64(3) {
		t.Error(config)
	}
}

func TestANameInsideAnotherNameIsTheLongerOne(t *testing.T) {
	r := New([]string{ownHost, foreignHost, manualIP}, nil, nil, map[string]string{ownHost: "Own 1"},
		map[string]string{"Germany": foreignHost, "Germany 2": manualIP})
	assertEq(t, "[Info] <server-2> down → <server-1> up", r.Redact("[Info] Germany 2 down → Germany up"))
	// Whole tokens, case as written: a part of a word or another spelling stays.
	assertEq(t, "[Info] Germanyx germany GERMANY", r.Redact("[Info] Germanyx germany GERMANY"))
	// Inside an own server's name it is the own name.
	own := New([]string{ownHost, foreignHost}, nil, nil, map[string]string{ownHost: "Fast Germany"}, map[string]string{"Germany": foreignHost})
	assertEq(t, "[Info] Fast Germany ok, <server-1> down", own.Redact("[Info] Fast Germany ok, Germany down"))
}

// A common word: matched as a whole token in its case only ("Home" leaves "home" and "Homeless"); the words the app
// and the core write themselves (tags such as "proxy", "direct", in any case) are never names; a name under three
// characters ("DE") is not replaced: it would take ordinary text and spells no address.
func TestACommonWordAndShortNames(t *testing.T) {
	r := New([]string{ownHost, foreignHost, manualIP, customHost}, nil, nil, map[string]string{ownHost: "Own 1"},
		map[string]string{"Home": foreignHost, "Proxy": manualIP, "direct": manualIP, "DE": customHost, "Own 1": customHost})
	assertEq(t, "[Info] <server-1> up; home Homeless", r.Redact("[Info] Home up; home Homeless"))
	assertEq(t, "[Info] outbound/direct[direct]: Proxy proxy", r.Redact("[Info] outbound/direct[direct]: Proxy proxy"))
	assertEq(t, "[Info] DE 2 down", r.Redact("[Info] DE 2 down"))
	assertEq(t, "", OtherName("DE"))
	assertEq(t, "", OtherName("  Direct "))
	assertEq(t, "Fra", OtherName(" Fra "))
	// A name that is also an own server's name is left to the own one.
	assertEq(t, "[Info] Own 1 ok", r.Redact("[Info] Own 1 ok"))
}
