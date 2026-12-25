package telemetry

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSnapshotSendsOnlyLabelledKeys(t *testing.T) {
	const secret = "TESTSECRET-9f2c"
	throne := map[string]any{
		"log_level":        "info",
		"device_id":        secret,
		"extra_core_paths": "C:/Users/" + secret + "/xray.exe",
		"inbound_address":  "127.0.0.1",
		"direct_dns":       "https://" + secret + ".dns.nextdns.io/dns-query, tls://user:" + secret + "@1.1.1.1:853",
		"test_url":         "https://" + secret + "@probe.test:8443/path?token=" + secret,
		"brand_new_key":    secret,
	}
	crown := map[string]any{
		"routing_own_rules":      "example.org\n" + secret + ".test\nC:/Program Files/app.exe",
		"routing_smart_template": secret,
		"unknown_crown_key":      secret,
	}
	out, unlabeled := SnapshotSettings(throne, crown)
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), secret) {
		t.Fatalf("the secret leaked: %s", raw)
	}
	if unlabeled != 2 {
		t.Fatalf("unlabeled %d", unlabeled)
	}
	for _, gone := range []string{"device_id", "extra_core_paths", "brand_new_key", "crown.unknown_crown_key", "crown.routing_smart_template"} {
		if _, ok := out[gone]; ok {
			t.Errorf("%s is in the snapshot", gone)
		}
	}
	if out["log_level"] != "info" || out["inbound_address"] != "127.0.0.1" {
		t.Errorf("sent values: %v %v", out["log_level"], out["inbound_address"])
	}
	if got := out["crown.routing_own_rules"].(map[string]any); got["count"] != 3 {
		t.Errorf("own rules %v", got)
	}
	if got, _ := json.Marshal(out["direct_dns"]); string(got) != `[{"host":"dns.nextdns.io","scheme":"https"},{"set":true}]` {
		t.Errorf("direct_dns %s", got)
	}
	if out["crown.connection_method"] != "tun" {
		t.Errorf("default %v", out["crown.connection_method"])
	}
}

func TestRemoteKeysStayInTheClosedList(t *testing.T) {
	for _, key := range []string{"inbound_address", "device_id", "crown.routing_own_rules"} {
		if _, ok := RemoteKey(key); ok {
			t.Errorf("%s in reach of a remote change", key)
		}
	}
	if name, ok := RemoteKey("vpn_mtu"); !ok || name != "mtu" {
		t.Errorf("vpn_mtu: %q %v", name, ok)
	}
}
