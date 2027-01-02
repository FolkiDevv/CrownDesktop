package subscription_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"ThroneCore/crown/launchplan"
	"ThroneCore/crown/subscription"
	"ThroneCore/internal/boxmain"

	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"
)

const socksRow = `{"type":"socks","tag":"fixture","server":"10.6.0.2","server_port":1080`

func socksObject(t *testing.T, raw string) map[string]any {
	t.Helper()
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewBufferString(raw))
	dec.UseNumber() // Preserve fractions that float64 rounds to a valid version.
	if err := dec.Decode(&obj); err != nil {
		t.Fatal(err)
	}
	return obj
}

// Keep the provider's options even on disabled rows. LaunchServer reparses Raw.
func savedSOCKS(t *testing.T, row string) (subscription.Entry, subscription.Record) {
	t.Helper()
	entries := subscription.ParseBody([]byte(`{"outbounds":[` + row + `]}`))
	if len(entries) != 1 || entries[0].Scheme != "sing-box" {
		t.Fatalf("want one sing-box entry, got %d entries", len(entries))
	}
	data, err := json.Marshal(subscription.Record{ID: 7, Entry: entries[0]})
	if err != nil {
		t.Fatal(err)
	}
	var saved subscription.Record
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Raw != entries[0].Raw || !reflect.DeepEqual(socksObject(t, saved.Raw), socksObject(t, row)) {
		t.Fatal("SOCKS options changed during import or storage")
	}
	return entries[0], saved
}

func TestSOCKSSubscriptionUoT(t *testing.T) {
	const port = 20808
	for _, tc := range []struct {
		name, fields string
		enabled      bool
		version      int
	}{
		{"absent", "", false, 0},
		{"disabled", `,"udp_over_tcp":false`, false, 0},
		{"default", `,"udp_over_tcp":true`, true, 0},
		{"v1", `,"udp_over_tcp":{"enabled":true,"version":1}`, true, 1},
		{"v2", `,"udp_over_tcp":{"enabled":true,"version":2}`, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := socksRow + tc.fields + "}"
			fresh, saved := savedSOCKS(t, row)
			if !fresh.Launchable() || !saved.Launchable() {
				t.Fatalf("SOCKS refused: %s (%s)", fresh.Reason, fresh.Detail)
			}
			server, err := saved.LaunchServer()
			if err != nil {
				t.Fatal(err)
			}
			plan, err := launchplan.ProxyOnly(server, port)
			if err != nil {
				t.Fatal(err)
			}
			actual, err := saved.Plan(launchplan.Settings{LocalPort: port})
			if err != nil || !bytes.Equal(actual, plan) {
				t.Fatalf("stored record plan differs from ProxyOnly: %v", err)
			}

			// Compare JSON before core defaults can hide a lost explicit version.
			want := socksObject(t, row)
			if !tc.enabled {
				// savedSOCKS checks that an explicit false survives storage.
				delete(want, "udp_over_tcp")
			}
			want["tag"] = "proxy"
			var cfg struct{ Outbounds []map[string]any }
			dec := json.NewDecoder(bytes.NewReader(plan))
			dec.UseNumber()
			if err := dec.Decode(&cfg); err != nil {
				t.Fatal(err)
			}
			if len(cfg.Outbounds) != 1 || !reflect.DeepEqual(cfg.Outbounds[0], want) {
				t.Fatalf("outbounds = %v, want only %v", cfg.Outbounds, want)
			}
			if err := boxmain.Check(plan); err != nil {
				t.Fatalf("boxmain.Check: %v", err)
			}
			opts, err := sjson.UnmarshalExtendedContext[option.Options](include.Context(context.Background()), plan)
			if err != nil {
				t.Fatal(err)
			}
			if len(opts.Outbounds) != 1 || opts.Route == nil || opts.Route.Final != "proxy" {
				t.Fatal("expected a single proxy outbound as the final route")
			}
			socks, ok := opts.Outbounds[0].Options.(*option.SOCKSOutboundOptions)
			if !ok || socks == nil {
				t.Fatalf("core parsed %T instead of SOCKS", opts.Outbounds[0].Options)
			}
			uot := socks.UDPOverTCP
			switch {
			case !tc.enabled && uot != nil:
				t.Fatalf("core added UDP over TCP: %+v", uot)
			case tc.enabled && (uot == nil || !uot.Enabled):
				t.Fatal("core lost UDP over TCP")
			case tc.version != 0 && int(uot.Version) != tc.version:
				t.Fatalf("core parsed version %d, want %d", uot.Version, tc.version)
			}
		})
	}
}

func TestSOCKSSubscriptionUoTRefusals(t *testing.T) {
	for _, tc := range []struct{ name, fields string }{
		{"unsupported", `"udp_over_tcp":{"enabled":true,"version":3}`},
		{"withoutEnable", `"udp_over_tcp":{"version":1}`},
		{"string", `"udp_over_tcp":"true"`},
		{"number", `"udp_over_tcp":1`},
		{"null", `"udp_over_tcp":null`},
		{"enabledType", `"udp_over_tcp":{"enabled":"true","version":1}`},
		{"versionType", `"udp_over_tcp":{"enabled":true,"version":"2"}`},
		{"fraction", `"udp_over_tcp":{"enabled":true,"version":1.5}`},
		{"roundsToV1", `"udp_over_tcp":{"enabled":true,"version":1.00000000000000001}`},
		{"roundsToV2", `"udp_over_tcp":{"enabled":true,"version":1.99999999999999999}`},
		{"tcp", `"udp_over_tcp":true,"network":"tcp"`},
		{"unknownNested", `"udp_over_tcp":{"enabled":true,"version":1,"extra":true}`},
		{"unknownSibling", `"udp_over_tcp":true,"extra":true`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh, saved := savedSOCKS(t, socksRow+","+tc.fields+"}")
			for stage, entry := range map[string]subscription.Entry{"fresh": fresh, "saved": saved.Entry} {
				a := entry.Check()
				if entry.Reason == "" || entry.Launchable() || a.Reason == "" || a.Key != "" {
					t.Errorf("%s: expected a disabled record, got %+v", stage, a)
				}
				if server, err := entry.LaunchServer(); server != nil || !errors.Is(err, subscription.ErrNoServer) {
					t.Errorf("%s: expected no server, got %T, %v", stage, server, err)
				}
				plan, err := entry.Plan(launchplan.Settings{LocalPort: 20808})
				if plan != nil || !errors.Is(err, subscription.ErrNoServer) {
					t.Errorf("%s: expected no plan, got %d bytes, %v", stage, len(plan), err)
				}
			}
		})
	}
}
