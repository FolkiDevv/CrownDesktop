package desktop

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"net/http"
	"strings"

	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

// These are the request fields consumed by this owner. An HWID setting
// constrains an independently authorized header. It never supplies one.
type requestSettings struct {
	agent, hwid, os, osVersion, model string
	send                              bool
}

type requestReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func requestValue(s string) bool {
	return s != "" && len(s) < 1000 && strings.TrimSpace(s) == s && strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r > 0x7e }) < 0
}

// Read only the private copy. Fresh Simple groups have no sub_options_json
// column. Where present, inherit each missing field independently.
func effectiveRequest(ctx context.Context, db requestReader, g *subscription.Group, existing bool) (requestSettings, bool) {
	var agent, custom, send string
	var hasOptions bool
	if db.QueryRowContext(ctx, `SELECT
 coalesce((SELECT value FROM settings WHERE key='user_agent2'),''),
 coalesce((SELECT value FROM settings WHERE key='sub_custom_hwid_params'),''),
 coalesce((SELECT value FROM settings WHERE key='sub_send_hwid'),''),
 EXISTS(SELECT 1 FROM pragma_table_info('groups') WHERE name='sub_options_json')`).Scan(&agent, &custom, &send, &hasOptions) != nil {
		return requestSettings{}, false
	}
	var options struct {
		Agent     string `json:"user_agent"`
		HWID      string `json:"hwid"`
		OS        string `json:"hwid_os"`
		OSVersion string `json:"hwid_os_version"`
		Model     string `json:"hwid_model"`
		Send      int    `json:"send_hwid"`
	}
	if existing && hasOptions {
		var raw []byte
		if db.QueryRowContext(ctx, "SELECT sub_options_json FROM groups WHERE id=? AND url=?", g.ID, g.URL).Scan(&raw) != nil ||
			len(raw) > subscription.DefaultMaxBytes || json.Unmarshal(raw, &options) != nil {
			return requestSettings{}, false
		}
	}
	settings := requestSettings{agent: subscription.DefaultUserAgent}
	for _, candidate := range []string{agent, g.UserAgent, options.Agent} {
		if requestValue(candidate) {
			settings.agent = candidate
		}
	}
	// No stored preference leaves the existing identity gate in control.
	switch send {
	case "", "1", "true":
		settings.send = true
	case "0", "false":
	default:
		return requestSettings{}, false
	}
	switch options.Send {
	case 0:
	case 1:
		settings.send = true
	case 2:
		settings.send = false
	default:
		return requestSettings{}, false
	}
	for entry := range strings.SplitSeq(custom, ",") {
		k, v, ok := strings.Cut(entry, "=")
		v = strings.TrimSpace(v)
		if !ok || !requestValue(v) {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "hwid":
			settings.hwid = v
		case "os":
			settings.os = v
		case "osversion":
			settings.osVersion = v
		case "model":
			settings.model = v
		}
	}
	// Recheck the whole effective identity at commit. Only X-Hwid can
	// pass the existing header gate. Other fields never leave the worker.
	override := func(field *string, value string) {
		if requestValue(value) {
			*field = value
		}
	}
	override(&settings.hwid, options.HWID)
	override(&settings.os, options.OS)
	override(&settings.osVersion, options.OSVersion)
	override(&settings.model, options.Model)
	return settings, true
}

// The Qt own-hop exception still requires the existing owner resolver.
// The fetcher's stricter foreign redirect policy remains in effect.
func (s requestSettings) allows(g subscription.Group) bool {
	return s.send || telemetry.IsOwn(g.URL, telemetry.Std().Config().DomainHashes)
}

func (s requestSettings) headers(a *acceptedRequestIdentity, h http.Header, g subscription.Group) http.Header {
	headers := a.authorized(h, g)
	if s.hwid != "" && a.request.HWID != s.hwid {
		*a = acceptedRequestIdentity{}
		return nil
	}
	return headers
}
