package telemetryclient

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"ThroneCore/crown/api"
	desktop "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry/remote"
)

// Neither form of the private history (a change's object or a record's
// before/after list) is a display model. Only masked entries cross IPC.
type Entry struct {
	When   string `json:"when"`
	Status string `json:"status"`
	Lines  []Line `json:"lines,omitempty"`
}

type Line struct {
	Key     string `json:"key"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after,omitempty"`
	Skipped string `json:"skipped,omitempty"`
}

// Alert identifies a presentation within this client, never a remote change.
type Alert struct {
	Seq   int         `json:"seq"`
	Entry *AlertEntry `json:"entry"`
}

// Keep the full masked details behind an explicit history request.
type AlertEntry struct {
	Status string `json:"status"`
}

// RemoteNotice receives an answered change from the private service. An
// explicit quiet decision cannot be upgraded by the contents or vice versa.
func (c *Client) RemoteNotice(consent context.Context, n desktop.Notice, notify bool) {
	if consent == nil || consent != c.RemoteConsent() || n.ChangeID == "" || len(n.ChangeID) > 64 ||
		(n.Status != remote.StatusApplied && n.Status != remote.StatusPartiallySkipped) {
		return
	}
	var entry *Entry
	if notify {
		entry = noticeEntry(n)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if consent != c.remoteConsentLocked() || slices.Contains(c.noticeIDs, n.ChangeID) {
		return
	}
	if len(c.noticeIDs) == remote.MaxRows {
		c.noticeIDs = slices.Delete(c.noticeIDs, 0, 1)
	}
	c.noticeIDs = append(c.noticeIDs, n.ChangeID)
	signal(c.refresh)
	if entry == nil || c.alertSeq == math.MaxInt {
		return
	}
	c.alertSeq++
	c.alertID = n.ChangeID
	c.view.Alert = &Alert{Seq: c.alertSeq, Entry: &AlertEntry{Status: entry.Status}}
	signal(c.changed)
}

func noticeEntry(n desktop.Notice) *Entry {
	entry := project(&api.TelemetryRemoteHistoryEntry{
		Status: n.Status, SettingsJson: string(n.Settings),
		ActionsJson: string(remote.ActionsJSON(n.Actions)), Skipped: n.Skipped,
	})
	if entry == nil {
		return nil
	}
	// Count only known, displayable changes. Unknown or masked-out values
	// must not turn a quiet log or subscription update into an alert.
	var settings []string
	var actions []remote.Action
	for _, line := range entry.Lines {
		if slices.Contains(remote.SettingsKeys, line.Key) {
			settings = append(settings, line.Key)
		} else if slices.Contains(remote.Actions, line.Key) {
			actions = append(actions, remote.Action{Action: line.Key})
		}
	}
	if !remote.Notifies(settings, actions) {
		return nil
	}
	return entry
}

var keys = []string{"traffic_mode", "remote_dns", "direct_dns", "mtu", "vpn_ipv6", "sub_auto_update"}

func project(row *api.TelemetryRemoteHistoryEntry) *Entry {
	if row == nil {
		return nil
	}
	e := &Entry{When: localTime(row.ReceivedT), Status: row.Status}
	switch e.Status {
	case remote.StatusRejected:
		return e
	case remote.StatusApplied, remote.StatusPartiallySkipped, "":
	default:
		return nil
	}
	skipped := make(map[string]string)
	for _, s := range row.Skipped {
		k, r, ok := strings.Cut(s, ":")
		if !ok {
			continue
		}
		switch r {
		case "service_off", "not_remote":
		default:
			r = "unavailable"
		}
		skipped[k] = r
	}
	var settings []remote.RecordSetting
	raw := []byte(row.SettingsJson)
	if json.Unmarshal(raw, &settings) != nil {
		var object map[string]json.RawMessage
		settings = nil
		if json.Unmarshal(raw, &object) == nil {
			for _, k := range keys {
				if v, ok := object[k]; ok {
					settings = append(settings, remote.RecordSetting{Key: k, After: v})
				}
			}
		}
	}
	seen := make(map[string]bool)
	for _, s := range settings {
		if seen[s.Key] || skipped[s.Key] != "" || !slices.Contains(keys, s.Key) {
			continue
		}
		if after := setting(s.Key, s.After); after != "" {
			e.Lines = append(e.Lines, Line{Key: s.Key, Before: setting(s.Key, s.Before), After: after})
			seen[s.Key] = true
		}
	}
	for _, a := range remote.ActionsOf([]byte(row.ActionsJson)) {
		if seen[a.Action] {
			continue
		}
		seen[a.Action] = true
		l := Line{Key: a.Action, Skipped: skipped[a.Action]}
		if a.Action == "select_server" && a.Server != nil && !a.Server.Auto {
			name := strings.Map(func(r rune) rune {
				if unicode.Is(unicode.Cf, r) {
					return -1
				}
				if unicode.IsControl(r) {
					return ' '
				}
				return r
			}, a.Server.Name)
			name = strings.Join(strings.Fields(name), " ")
			if r := []rune(name); len(r) > 40 {
				name = string(r[:39]) + "…"
			}
			l.After = name
		}
		e.Lines = append(e.Lines, l)
	}
	for _, k := range append(slices.Clone(keys), "split_tunnel") {
		if reason := skipped[k]; reason != "" {
			e.Lines = append(e.Lines, Line{Key: k, Skipped: reason})
		}
	}
	return e
}

func setting(key string, raw json.RawMessage) string {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return ""
	}
	switch v := value.(type) {
	case bool:
		if key == "vpn_ipv6" {
			return strconv.FormatBool(v)
		}
	case float64:
		// A negative interval remembers the previous schedule while
		// automatic updates are disabled. Qt displays it as off.
		if key == "sub_auto_update" && v <= -remote.SubAutoUpdateMin && v >= -remote.SubAutoUpdateMax && float64(int(v)) == v {
			return "0"
		}
		if (key == "sub_auto_update" || key == "mtu") && v >= 0 && v <= 1_000_000 && float64(int(v)) == v {
			return strconv.Itoa(int(v))
		}
	case string:
		switch key {
		case "traffic_mode":
			switch v {
			case "auto", "smart", "whitelist", "apps", "custom":
				return v
			}
		case "remote_dns", "direct_dns":
			return dnsDisplay(v)
		}
	}
	return ""
}

// Use the existing address mask, including private DNS account masking.
// A comma following a path could be part of a secret query, not a server.
func dnsDisplay(value string) string {
	if strings.ContainsAny(value, "@%") {
		return ""
	}
	var parts []string
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		addr, _ := desktop.Shown(desktop.Rule{Label: desktop.MaskValue, Mask: desktop.MaskAddress}, part).(map[string]any)
		host, _ := addr["host"].(string)
		scheme, _ := addr["scheme"].(string)
		if host == "" {
			return ""
		}
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		if scheme != "" {
			host = scheme + "://" + host
		}
		parts = append(parts, host)
		_, tail, ok := strings.Cut(part, "://")
		if !ok {
			tail = part
		}
		if strings.ContainsAny(tail, "/?#\\") || len(parts) >= 8 {
			break
		}
	}
	s := strings.Join(parts, ", ")
	return s[:min(160, len(s))]
}
