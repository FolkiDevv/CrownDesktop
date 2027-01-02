package catalog

import (
	"encoding/json"

	"ThroneCore/crown/launchplan"
	"ThroneCore/crown/subscription"
)

// ImportedOutbound projects one runnable subscription entry onto the profile
// format read by FromQt. Verify the parsed plan after conversion, including
// credentials and transport options. Never expose a partial conversion as a
// runnable server. The library stores the original entry even for disabled rows.
func ImportedOutbound(e subscription.Entry) (kind, raw string, usable bool) {
	if e.Scheme == "sing-box" {
		// Native outbounds already have the exact bytes that FromQt will
		// read. Reject resolver overrides before any conversion can strip
		// them. Only reuse a known single outbound with the same label.
		row := qtEntry([]byte(e.Raw))
		if row.Scheme != "sing-box" {
			return unavailable(e.Name)
		}
		if row.Name == e.Name {
			a := e.Check()
			if !a.Available() {
				return unavailable(e.Name)
			}
			switch a.Type {
			case "shadowsocks", "socks", "http", "trojan", "vmess", "vless":
				return a.Type, e.Raw, true
			}
		}
	}
	a := e.Check()
	if a.Available() {
		plan, err := e.Plan(launchplan.Settings{LocalPort: 2080})
		var config struct {
			Outbounds []map[string]json.RawMessage `json:"outbounds"`
			Endpoints []json.RawMessage            `json:"endpoints"`
		}
		if err == nil && json.Unmarshal(plan, &config) == nil && len(config.Outbounds) == 1 && len(config.Endpoints) == 0 && config.Outbounds[0] != nil {
			row := config.Outbounds[0]
			// Only native records have passed the original JSON header
			// checks. Converting a link here could already have lost duplicates.
			if e.Scheme != "sing-box" && a.Type == "http" && row["headers"] != nil {
				return unavailable(e.Name)
			}
			row["tag"], _ = json.Marshal(e.Name)
			encoded, err := json.Marshal(row)
			if err == nil {
				checked := qtEntry(encoded).Check()
				if checked.Available() && checked.Type == a.Type && checked.Key == a.Key {
					return a.Type, string(encoded), true
				}
			}
		}
	}
	return unavailable(e.Name)
}

func unavailable(name string) (string, string, bool) {
	label, _ := json.Marshal(map[string]string{"type": "unavailable", "tag": name})
	return "unavailable", string(label), false
}
