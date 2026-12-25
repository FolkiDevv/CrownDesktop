package launchplan

import (
	"fmt"
	"strings"
	"testing"

	"ThroneCore/internal/boxmain"

	"github.com/sagernet/sing-box/option"
)

func TestOpenVPNLiveFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		a    OpenVPNAuth
		want OpenVPNAuthFields
	}{
		{"password", OpenVPNAuth{Username: "u", Password: "p{otp}"},
			OpenVPNAuthFields{Username: "u", AuthRetry: "interact", AuthNoCache: true, QueryCredentials: true}},
		{"username", OpenVPNAuth{Username: "u{otp}", Password: "p", AuthRetry: "none"},
			OpenVPNAuthFields{AuthRetry: "none", AuthNoCache: true, QueryCredentials: true}},
		{"combined", OpenVPNAuth{Username: "u", Password: "p{otp}", StaticChallenge: "prompt", StaticChallengeEcho: true},
			OpenVPNAuthFields{AuthRetry: "interact", AuthNoCache: true, QueryCredentials: true, StaticChallenge: "prompt", StaticChallengeEcho: true}},
		{"secret", OpenVPNAuth{Username: "u", Password: "p", StaticChallenge: "prompt", AuthRetry: "nointeract"},
			OpenVPNAuthFields{Username: "u", Password: "p", AuthRetry: "nointeract", AuthNoCache: true, StaticChallenge: "prompt"}},
		{"dynamic", OpenVPNAuth{Username: "u", Password: "p{OTP}"},
			OpenVPNAuthFields{Username: "u", Password: "p{OTP}"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := tc.a.LiveFields()
			if err != nil || f != tc.want {
				t.Fatalf("unexpected live authentication fields: %v", err)
			}
			checkOpenVPNFragment(t, f)
		})
	}
	for _, id := range []string{"openvpn", "openvpn-client"} {
		if codeOf(CanLaunch(id)) != CodeNotPorted || codeOf(CanCheck(id)) != CodeNotPorted {
			t.Fatal("authentication alone cannot enable an endpoint")
		}
	}
}

// A synthetic envelope exercises the pinned parser and, with with_openvpn,
// the CheckConfig implementation. It never starts the endpoint.
func checkOpenVPNFragment(t *testing.T, fields OpenVPNAuthFields) {
	t.Helper()
	endpoint := struct {
		Type   string            `json:"type"`
		Tag    string            `json:"tag"`
		Server string            `json:"server"`
		Port   int               `json:"server_port"`
		TLS    map[string]string `json:"tls"`
		OpenVPNAuthFields
	}{"openvpn-client", tagProxy, "192.0.2.1", 1194,
		map[string]string{"peer_fingerprint": strings.Repeat("ab", 32)}, fields}
	plan, err := proxyOnlyConfig(nil, []any{endpoint}, localPort).marshal()
	if err != nil {
		t.Fatal("cannot marshal synthetic endpoint")
	}
	if err := boxmain.Check(plan); err != nil && !strings.Contains(err.Error(), "OpenVPN is not included in this build") {
		t.Fatal("CheckConfig refused synthetic OpenVPN endpoint", err)
	}
	opts := parse(t, plan).Endpoints[0].Options.(*option.OpenVPNClientEndpointOptions)
	if opts.Username != fields.Username || opts.Password != fields.Password || opts.AuthRetry != fields.AuthRetry ||
		opts.StaticChallenge != fields.StaticChallenge || opts.StaticChallengeEcho != fields.StaticChallengeEcho ||
		opts.QueryCredentials != fields.QueryCredentials || opts.AuthNoCache != fields.AuthNoCache {
		t.Fatal("core read different authentication fields")
	}
}

func TestOpenVPNOneShot(t *testing.T) {
	a := OpenVPNAuth{Username: "u{otp}{otp}", Password: "p{otp}", StaticChallenge: "question", StaticChallengeEcho: true}
	f, err := a.TestFields("1234")
	if err != nil || f != (OpenVPNAuthFields{Username: "u12341234", Password: "SCRV1:cDEyMzQ=:MTIzNA=="}) {
		t.Fatal("incorrect static challenge packing")
	}
	checkOpenVPNFragment(t, f)
	for _, code := range []string{"", "123", "12345678901", "12x4"} {
		if _, err := a.TestFields(code); err == nil {
			t.Fatal("accepted invalid code")
		}
	}
	for _, bad := range []OpenVPNAuth{{AuthRetry: "private"}, {Username: "private\x00"}, {Password: strings.Repeat("private", maxSecret)}, {StaticChallenge: "private\xff"}} {
		if _, err := bad.LiveFields(); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("bad or unredacted input")
		}
	}
	for _, v := range []any{a, f} {
		if fmt.Sprintf("%+v %#v", v, v) != v.(fmt.Stringer).String()+" "+v.(fmt.Stringer).String() ||
			!strings.Contains(fmt.Sprint(v), "[redacted]") {
			t.Fatal("unsafe authentication formatting")
		}
	}
}
