package importplan

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"io"
	"net/url"
	"slices"
	"strings"

	"ThroneCore/crown/launchplan"
	"ThroneCore/crown/subscription"
)

func decode(s string) []byte {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b
		}
	}
	return nil
}

// Qt's vpn:// accepts qCompress data (big-endian length and zlib). Bound
// actual output as well as the claimed length. No recursive decompression.
func vpnText(payload string) string {
	payload, _, _ = strings.Cut(payload, "#")
	payload, err := url.PathUnescape(payload)
	if err != nil {
		return ""
	}
	b := decode(payload)
	if len(b) >= 6 && b[0] == 0 {
		n := binary.BigEndian.Uint32(b)
		if n == 0 || n > subscription.MaxTextBytes {
			return ""
		}
		r := bytes.NewReader(b[4:])
		z, err := zlib.NewReader(r)
		if err != nil {
			return ""
		}
		b, err = io.ReadAll(io.LimitReader(z, int64(n)+1))
		if z.Close() != nil || err != nil || len(b) != int(n) || r.Len() != 0 {
			return ""
		}
	}
	return clean(string(b))
}

func document(text string) ([]subscription.Entry, string) {
	var vpn bool
	if scheme, body, ok := strings.Cut(text, "://"); ok && strings.EqualFold(scheme, "vpn") {
		if strings.ContainsAny(body, "\r\n") {
			return nil, subscription.ReasonBadLink
		}
		text = vpnText(body)
		vpn = true
	} else if !strings.Contains(text, "://") && !strings.ContainsAny(text, "[{:#") {
		if b := decode(strings.Join(strings.Fields(text), "")); len(b) > 0 {
			text = clean(string(b))
		}
	}
	if text == "" || !validText(text) {
		return nil, subscription.ReasonMalformed
	}
	lower := strings.ToLower(text)
	switch {
	case strings.HasPrefix(text, "{"), strings.HasPrefix(text, "[") && !strings.HasPrefix(lower, "[interface]"):
		if vpn {
			var export struct {
				Containers []object `json:"containers"`
			}
			if jsonv2.Unmarshal([]byte(text), &export) == nil && export.Containers != nil {
				return vpnContainers(export.Containers)
			}
		}
		return jsonEntries([]byte(text), false)
	case strings.Contains(lower, "[interface]") && strings.Contains(lower, "[peer]"):
		return wireGuardFile(text)
	}

	lines := strings.FieldsFuncSeq(text, func(r rune) bool { return r == '\r' || r == '\n' })
	if strings.Contains(text, "proxies:") {
		// Only bypass whole-document parsing for a list with the marker
		// inside a link. The normal loop still validates each scheme and body.
		markerInLink := false
		for item := range lines {
			line := linkLine(item)
			if line == "" {
				continue
			}
			scheme, body, ok := strings.Cut(line, "://")
			if !ok || scheme == "" || strings.ContainsAny(scheme, " \t:") {
				return clashEntries(text)
			}
			markerInLink = markerInLink || strings.Contains(body, "proxies:")
		}
		if !markerInLink {
			return clashEntries(text)
		}
	}

	var out []subscription.Entry
	for item := range lines {
		line := linkLine(item)
		if line == "" {
			continue
		}
		scheme, body, ok := strings.Cut(line, "://")
		if !ok {
			return nil, subscription.ReasonFormat
		}
		scheme = strings.ToLower(scheme)
		var entries []subscription.Entry
		var reason string
		switch scheme {
		case "crown", "throne", "json":
			var payload string
			if scheme == "json" {
				_, payload, _ = strings.Cut(body, "#")
			} else if command, path, ok := strings.Cut(body, "/"); ok && strings.EqualFold(command, "add") {
				payload, _, _ = strings.Cut(path, "#")
			} else {
				return nil, subscription.ReasonCommand
			}
			payload, err := url.PathUnescape(payload)
			if err != nil || payload == "" {
				return nil, subscription.ReasonBadLink
			}
			entries, reason = jsonEntries(decode(payload), true)
		case "warp":
			return nil, subscription.ReasonWarp
		default:
			if _, err := launchplan.SchemeType(scheme); err != nil || body == "" {
				return nil, subscription.ReasonUnknownScheme
			}
			if (scheme == "http" || scheme == "https") && !proxyURL(line) {
				return nil, subscription.ReasonCommand
			}
			rows := subscription.ParseBody([]byte(line))
			// Leave refused and blocked inputs untouched. Reparse any Qt
			// spelling change so Check and Plan see the same stored text.
			if len(rows) == 1 && rows[0].Type == "socks" {
				normalized, ok := localSOCKSLink(line)
				if !ok {
					return nil, subscription.ReasonMalformed
				}
				if normalized != line {
					rows = subscription.ParseBody([]byte(normalized))
				}
			}
			entries, reason = validate(rows)
		}
		if reason != "" {
			return nil, reason
		}
		if len(entries) != 1 {
			return nil, subscription.ReasonMalformed
		}
		out = append(out, entries[0])
		if len(out) > maxEntries {
			return nil, subscription.ReasonTooLarge
		}
	}
	return out, ""
}

func linkLine(item string) string {
	line := strings.TrimSpace(item)
	if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
		return ""
	}
	return line
}

// Amnezia exports put their INI inside last_config, either as text, as a
// JSON object, or as a stringified object. Accept complete WG exports only.
// Never apply setup commands or import a subset of a mixed export.
func vpnContainers(containers []object) ([]subscription.Entry, string) {
	var entries []subscription.Entry
	for _, container := range containers {
		found := false
		for _, raw := range container {
			var section struct {
				Last json.RawMessage `json:"last_config"`
			}
			if jsonv2.Unmarshal(raw, &section) != nil || len(section.Last) == 0 {
				continue
			}
			if found {
				return nil, subscription.ReasonFormat
			}
			found = true
			var text string
			if jsonv2.Unmarshal(section.Last, &text) != nil {
				text = string(section.Last)
			}
			text = clean(text)
			if strings.HasPrefix(text, "{") {
				var settings object
				if jsonv2.Unmarshal([]byte(text), &settings) != nil || jsonv2.Unmarshal(settings["config"], &text) != nil {
					return nil, subscription.ReasonFormat
				}
				if mtu := wgValue(settings, "mtu"); mtu != "" && mtu != "0" {
					text = withMTU(text, mtu)
				}
			}
			rows, reason := wireGuardFile(clean(text))
			if reason != "" {
				return nil, reason
			}
			entries = append(entries, rows...)
		}
		if !found {
			return nil, subscription.ReasonFormat
		}
	}
	return entries, ""
}

// subscription.ParseBody truncates at 10,000 rows. Reject oversized local
// inputs so the user never confirms a silently truncated file.
const maxEntries = 10000

func clashEntries(text string) ([]subscription.Entry, string) {
	rows := subscription.ParseBody([]byte(text))
	if len(rows) == 0 || rows[0].Scheme != "clash" || len(rows) >= maxEntries {
		return nil, subscription.ReasonFormat
	}
	return validate(rows)
}

type object = map[string]json.RawMessage

// A typed add link is exactly one outbound. In a document also handle Qt's
// endpoints array and SIP008 Shadowsocks lists alongside the existing parser.
func jsonEntries(raw []byte, single bool) ([]subscription.Entry, string) {
	var root object
	var list []object
	switch {
	case jsonv2.Unmarshal(raw, &root) == nil && root != nil:
		switch {
		case root["type"] != nil:
			if root["outbounds"] != nil || root["endpoints"] != nil || root["protocol"] != nil {
				return nil, subscription.ReasonFormat
			}
			list = []object{root}
		case single:
			return nil, subscription.ReasonFormat
		case root["outbounds"] != nil || root["endpoints"] != nil:
			for _, key := range []string{"outbounds", "endpoints"} {
				var rows []object
				if value := root[key]; value != nil {
					if jsonv2.Unmarshal(value, &rows) != nil || rows == nil {
						return nil, subscription.ReasonFormat
					}
					list = append(list, rows...)
				}
			}
		case root["version"] != nil && root["servers"] != nil:
			if jsonv2.Unmarshal(root["servers"], &list) != nil {
				return nil, subscription.ReasonFormat
			}
		case root["proxies"] != nil:
			// JSON arrays are valid YAML flow sequences. Use the same
			// Clash parser and option checks for both document spellings.
			return clashEntries("proxies: " + string(root["proxies"]))
		}
	case single || jsonv2.Unmarshal(raw, &list) != nil:
		return nil, subscription.ReasonFormat
	}
	if len(list) == 0 || len(list) > maxEntries {
		return nil, subscription.ReasonFormat
	}
	for _, m := range list {
		if !single && m["type"] == nil && m["method"] != nil && m["server_port"] != nil && m["server"] != nil {
			m["type"] = json.RawMessage(`"shadowsocks"`)
			if m["tag"] == nil && m["remarks"] != nil {
				m["tag"] = m["remarks"]
			}
			delete(m, "remarks")
			delete(m, "id")
		}
		var kind string
		if jsonv2.Unmarshal(m["type"], &kind) != nil || kind == "" || m["protocol"] != nil {
			return nil, subscription.ReasonFormat
		}
	}
	b, err := json.Marshal(list)
	if err != nil || len(b) > subscription.MaxTextBytes {
		return nil, subscription.ReasonTooLarge
	}
	return validate(subscription.ParseBody(b))
}

func validate(entries []subscription.Entry) ([]subscription.Entry, string) {
	if len(entries) == 0 {
		return nil, subscription.ReasonFormat
	}
	for i := range entries {
		e := &entries[i]
		switch e.Reason {
		case subscription.ReasonMalformed, subscription.ReasonFormat, subscription.ReasonUnknownScheme, subscription.ReasonWarp:
			return nil, e.Reason
		}
		if e.Scheme == "sing-box" || e.Scheme == "clash" {
			var row struct {
				Type string `json:"type"`
			}
			if jsonv2.Unmarshal([]byte(e.Raw), &row) != nil || !importable(e.Scheme, row.Type) {
				return nil, subscription.ReasonProtocol
			}
			if strings.EqualFold(row.Type, "wireguard") || row.Type == "awg" {
				if !wireGuardRecord(e.Raw) {
					return nil, subscription.ReasonMalformed
				}
				e.Reason = subscription.ReasonCheckedOnly
			} else if e.Address == "" {
				return nil, subscription.ReasonMalformed
			}
		} else if row, err := launchplan.SchemeType(e.Scheme); err != nil || !row.Import {
			return nil, subscription.ReasonProtocol
		} else if row.ID == "wireguard" {
			if !wireGuardLink(e.Raw) {
				return nil, subscription.ReasonMalformed
			}
			e.Reason = subscription.ReasonCheckedOnly
		}
	}
	return entries, ""
}

func importable(scheme, kind string) bool {
	for _, row := range launchplan.Types() {
		if row.Import && (scheme == "sing-box" && slices.Contains(row.SingBox, kind) ||
			scheme == "clash" && slices.Contains(row.Clash, strings.ToLower(kind))) {
			return true
		}
	}
	return false
}
