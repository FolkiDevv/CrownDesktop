package subscription

import (
	"testing"

	"ThroneCore/crown/launchplan"
)

func TestProfileSOCKSLinkUoT(t *testing.T) {
	const prefix = "socks://west.example.test:1080?"
	for _, tc := range []struct {
		query string
		want  bool
	}{
		{"uot=1", true},
		{"uot=true", true},
		{"uot=%20TRUE%20", true},
		{"uot=2", true},
		{"%75ot=%32", true},
		{"uot=%20%2B002%20", true},
		{"uot=2147483647", true},
		{"uot=2147483648", false},
		{"uot=-2", false},
		{"uot=0", false},
		{"uot=false", false},
	} {
		t.Run(tc.query, func(t *testing.T) {
			raw := prefix + tc.query + "#West"
			entries := ParseBody([]byte(raw))
			if len(entries) != 1 || entries[0].Raw != raw {
				t.Fatal("expected one unchanged SOCKS link")
			}
			e := entries[0]
			if a := e.Check(); !a.Available() {
				t.Fatalf("Check refused link: %s %s", a.Reason, a.Detail)
			}
			server, err := e.LaunchServer()
			if err != nil {
				t.Fatal(err)
			}
			s, ok := server.(launchplan.SOCKSServer)
			if !ok || s.UDPOverTCP != tc.want || s.UoTVersion != 0 {
				t.Fatalf("got %T, UDPOverTCP=%t, UoTVersion=%d, want SOCKS with %t and 0", server, s.UDPOverTCP, s.UoTVersion, tc.want)
			}
		})
	}

	for _, query := range []string{"uot=2&uot=0", "uot=0&%75ot=%32"} {
		entries := ParseBody([]byte(prefix + query))
		if len(entries) != 1 || entries[0].Reason != ReasonOption || entries[0].Detail != "uot" {
			t.Fatalf("%s: expected duplicate uot refusal", query)
		}
		if a := entries[0].Check(); a.Reason != ReasonOption || a.Detail != "uot" {
			t.Fatalf("%s: Check lost duplicate refusal", query)
		}
		if _, err := entries[0].LaunchServer(); err == nil {
			t.Fatalf("%s: LaunchServer accepted duplicate", query)
		}
	}
}
