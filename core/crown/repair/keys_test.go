package repair

import (
	"slices"
	"testing"
)

// The vocabulary of the «Починка» API contract (issue #84), written out here so a key changed by mistake fails.
var contract = struct {
	steps, statuses, skips, findings, fixes, owners, kinds, causes []string
}{
	steps: []string{
		"internet", "whitelists", "clock", "other_vpn", "service", "proxy_port", "firewall", "dns_direct",
		"subscription", "servers", "dns_vpn", "sites_vpn", "ru_direct",
	},
	statuses: []string{"ok", "warn", "fail", "skipped", "fixed", "client"},
	skips: []string{
		"no_internet", "no_working_server", "other_vpn", "vpn_off", "vpn_start_failed", "no_subscription",
		"unsupported_dns", "no_time_source", "tests_busy", "timed_out", "error", "stopped",
		"not_applicable", "unsupported_os", "service_down", "port_busy",
	},
	findings: []string{
		"no_network", "nothing_answers", "whitelists_found", "no_whitelists", "clock_off", "other_vpn",
		"other_tun", "other_client", "foreign_proxy", "stale_proxy", "port_busy", "service_missing",
		"service_stopped", "firewall_block", "dns_no_answer", "subscription_expired", "traffic_exhausted",
		"subscription_empty", "subscription_ends_soon", "traffic_low", "no_servers", "no_server_answers",
		"current_server_down", "vpn_dns_no_answer", "vpn_sites_down", "ru_sites_down",
	},
	fixes: []string{
		"switched_server", "direct_dns_whitelisted", "vpn_dns_alternative", "subscription_updated", "mtu_lowered",
		"service_started", "stale_proxy_cleared", "port_changed",
	},
	owners: []string{"core", "client"},
	kinds:  []string{"fixed", "cause_found", "unknown"},
	causes: []string{
		"clock", "no_internet", "other_vpn", "service_down", "port_busy", "firewall", "subscription_ended",
		"subscription_empty", "no_servers", "whitelists_no_servers", "whitelists_servers_down", "all_servers_down",
		"current_server_down",
	},
}

// roundTrip checks that every key of the contract parses and prints back, that the package has no other key, and
// that unknown keys are errors.
func roundTrip[T ~string](t *testing.T, what string, keys []string, all []T, parse func(string) (T, error)) {
	t.Helper()
	var printed []string
	for _, v := range all {
		printed = append(printed, string(v))
	}
	if !slices.Equal(printed, keys) {
		t.Errorf("%s keys = %q, want %q", what, printed, keys)
	}
	for _, key := range keys {
		v, err := parse(key)
		if err != nil {
			t.Errorf("parse %s %q: %v", what, key, err)
			continue
		}
		if string(v) != key {
			t.Errorf("%s %q printed back as %q", what, key, v)
		}
	}
	for _, bad := range []string{"", "OK", "Internet", "private_dns", "battery_optimized", "routes_updated", "battery", "nope"} {
		if v, err := parse(bad); err == nil {
			t.Errorf("parse %s %q = %q, want an error", what, bad, v)
		}
	}
}

func TestEveryContractKeyParsesAndPrintsBack(t *testing.T) {
	roundTrip(t, "step", contract.steps, Order(), ParseStep)
	roundTrip(t, "status", contract.statuses, Statuses(), ParseStatus)
	roundTrip(t, "skip reason", contract.skips, Skips(), ParseSkip)
	roundTrip(t, "finding", contract.findings, Findings(), ParseFinding)
	roundTrip(t, "fix", contract.fixes, Fixes(), ParseFix)
	roundTrip(t, "owner", contract.owners, Owners(), ParseOwner)
	roundTrip(t, "verdict kind", contract.kinds, Kinds(), ParseKind)
	roundTrip(t, "cause", contract.causes, Causes(), ParseCause)
}

func TestTheAndroidOnlyKeysAreNotCarriedOver(t *testing.T) {
	for _, key := range []string{"no_vpn_permission", "unsupported_android", "app_bypasses_vpn", "headless"} {
		if _, err := ParseSkip(key); err == nil {
			t.Errorf("skip reason %q is Android-only", key)
		}
	}
	for _, key := range []string{"private_dns", "battery_optimized", "background_restricted"} {
		if _, err := ParseFinding(key); err == nil {
			t.Errorf("finding %q is Android-only", key)
		}
	}
	for _, key := range []string{"private_dns_vpn", "background"} {
		if _, err := ParseStep(key); err == nil {
			t.Errorf("step %q is Android-only", key)
		}
	}
	if _, err := ParseFix("routes_updated"); err == nil {
		t.Error("routes_updated has no desktop route profiles to update")
	}
	for _, key := range []string{"private_dns", "battery"} {
		if _, err := ParseCause(key); err == nil {
			t.Errorf("cause %q is Android-only", key)
		}
	}
}

func TestTheListsAreCopies(t *testing.T) {
	steps := Order()
	steps[0] = "changed"
	if Order()[0] != Internet {
		t.Fatal("Order leaks the plan")
	}
	req := Requires(DNSVPN)
	req[0] = "changed"
	if Requires(DNSVPN)[0] != Service {
		t.Fatal("Requires leaks the table")
	}
}
