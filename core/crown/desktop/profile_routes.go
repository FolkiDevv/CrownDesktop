package desktop

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/storage"
	services "ThroneCore/crown/routing"
	"golang.org/x/net/idna"
)

const routeProxy routing.Mode = "proxy"

// The private overlay is distinct from Qt's managed route IDs. Its only
// legal base is the fresh library's original, unmodified proxy route.
// Catalog authorization still sees and verifies that base at every start.
type routePolicy struct {
	// Older private clients rejected "auto". Require an explicit opt-in
	// before a stored policy can start direct physical-network probes.
	Detect  bool                          `json:"detect,omitempty"`
	Mode    routing.Mode                  `json:"mode"`
	Choices map[string]services.Direction `json:"choices"`
	Own     []routing.OwnRule             `json:"own"`
}

type routeSettings struct {
	saved *catalog.SavedRoutes
	routePolicy
	group, dns, vm bool
}

func (r *routeSettings) plain() bool { return r != nil && r.Mode == routeProxy }

func (p routePolicy) same(q routePolicy) bool {
	return p.Mode == q.Mode && p.Detect == q.Detect && maps.Equal(p.Choices, q.Choices) && slices.Equal(p.Own, q.Own)
}

func routeDirection(d services.Direction) bool { return d == services.Direct || d == services.VPN }

func routeService(id string) bool {
	for _, s := range services.Bundled().ForOS(runtime.GOOS).Services {
		if s.ID == id {
			return true
		}
	}
	return false
}

// Match Qt's bare site notation. Do not silently extract a host from a
// credential-bearing URL, accept an address, or broaden a program path.
func routeValue(kind routing.OwnKind, raw string) string {
	if len(raw) > 4096 || strings.IndexFunc(raw, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return ""
	}
	switch kind {
	case routing.OwnDomain:
		host := strings.TrimSpace(raw)
		host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(host, "*."), "."), ".")
		host, err := idna.Lookup.ToASCII(host)
		if err != nil || host == "" || len(host) > 253 || strings.HasSuffix(host, ".") {
			return ""
		}
		for label := range strings.SplitSeq(host, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || strings.HasSuffix(label, "-") {
				return ""
			}
			for _, r := range label {
				if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
					return ""
				}
			}
		}
		if strings.Trim(host[strings.LastIndexByte(host, '.')+1:], "0123456789") == "" {
			return ""
		}
		return host
	case routing.OwnProgram:
		path := filepath.FromSlash(raw)
		if path != strings.TrimSpace(path) || !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == path || strings.ContainsAny(path, "*?") {
			return ""
		}
		if runtime.GOOS == "windows" && (len(filepath.VolumeName(path)) != 2 || strings.ContainsAny(path[2:], `:<>|"`)) {
			return ""
		}
		return path
	}
	return ""
}

func (p routePolicy) valid() bool {
	if p.Detect != (p.Mode == routing.ModeAuto) || (p.Mode != routeProxy && !p.Mode.Selectable()) || len(p.Own) > routing.MaxOwnRules {
		return false
	}
	for id, d := range p.Choices {
		if !routeDirection(d) || !routeService(id) {
			return false
		}
	}
	seen := map[string]bool{}
	for _, r := range p.Own {
		if !routeDirection(r.Direction) || r.Value == "" || routeValue(r.Kind, r.Value) != r.Value || seen[r.Value] {
			return false
		}
		seen[r.Value] = true
	}
	return true
}

func routeFrom(ctx context.Context, tx *sql.Tx, v catalog.View, prefs []byte, vm bool) (*routeSettings, error) {
	var fields struct {
		Policy json.RawMessage `json:"simple_routing"`
	}
	if jsonv2.Unmarshal(prefs, &fields) != nil {
		return nil, errProfileData
	}
	r := &routeSettings{vm: vm, group: v.Routes.GroupRoute.ID != 0}
	r.Mode = routeProxy
	if fields.Policy != nil && (jsonv2.Unmarshal(fields.Policy, &r.routePolicy, jsonv2.RejectUnknownMembers(true)) != nil ||
		r.Choices == nil || r.Own == nil || !r.valid() || vm && r.Detect) {
		return nil, errProfileData
	}
	if saved := catalog.ReadSavedRoutes(ctx, tx, v); saved != nil {
		if vm || r.Mode != routeProxy || len(r.Own) > 0 || len(r.Choices) > 0 {
			saved = &catalog.SavedRoutes{Reason: "unsupported"}
		}
		r.saved = saved
		r.Mode = routing.ModeCustom
		for _, item := range saved.Items {
			if item.Active {
				r.dns = item.DNS
			}
		}
		return r, nil
	}
	if v.Routes.Effective() <= 0 {
		r.Mode = routing.ModeCustom
		return r, nil
	}
	var plain bool
	// Treat any structured profile, even a disabled rule or a group
	// pointing to the plain profile, as user-owned. Never rewrite its DNS.
	if tx.QueryRowContext(ctx, `SELECT custom_dns<>0 OR EXISTS(SELECT 1 FROM settings WHERE
 (key='direct_dns' AND value<>'localhost') OR (key='remote_dns' AND value<>'https://8.8.8.8/dns-query')
 OR (key IN ('use_dns_object','fakedns') AND value NOT IN ('0','false',''))
 OR (key='enable_dns_routing' AND value NOT IN ('1','true'))),
 default_outbound_id=-1 AND is_raw=0 AND is_remote=0 AND custom_dns=0
 AND trim(endpoint_profile_ids) IN ('','[]') AND trim(inner_hop_endpoint_ids) IN ('','[]')
 AND NOT EXISTS(SELECT 1 FROM route_rules WHERE route_profile_id=r.id)
 FROM route_profiles r WHERE r.id=?`, v.Routes.Effective()).Scan(&r.dns, &plain) != nil {
		return nil, errProfileData
	}
	if !plain || r.dns || r.group || v.Routes.GlobalRoute != 1 || v.Routes.SmartRoute != 0 || v.Routes.WhitelistRoute != 0 ||
		v.State.Mode != routing.ModeCustom || v.Mode != routing.ModeCustom || len(v.State.Own) > 0 || len(v.State.Choices) > 0 {
		r.Mode = routing.ModeCustom
	}
	return r, nil
}

func (src ProfileSource) readRoutes(ctx context.Context, tx *sql.Tx, v catalog.View) (*routeSettings, error) {
	var prefs []byte
	var rev int64
	if tx.QueryRowContext(ctx, readLibrarySettings).Scan(&rev, &prefs) != nil {
		return nil, errProfileData
	}
	return routeFrom(ctx, tx, v, prefs, src.library.options.allowPlan != nil)
}

// Preflight and commit use the same path. No network, child or system
// changes are made here. After a confirmed stop, repeat all checks inside
// the transaction that advances the private library revision.
func (src ProfileSource) saveRoute(ctx context.Context, before profileList, next routePolicy, dry bool) (profileList, error) {
	return src.writeRoute(ctx, before, next, dry, nil)
}

func (src ProfileSource) writeRoute(ctx context.Context, before profileList, next routePolicy, dry bool, live *trafficSession) (profileList, error) {
	fail := func(err error) (profileList, error) { return profileList{}, err }
	if !src.supportsSelectors() || src.library.options.allowPlan != nil || before.routes == nil ||
		before.routes.Mode == routing.ModeCustom || before.protection.custom() || !next.valid() || before.port == 0 {
		return fail(catalog.ErrUnsupported)
	}
	// A failed SQLite COMMIT can leave the transaction open after
	// database/sql has marked the Tx done. Keep exclusive ownership
	// through cleanup so a retry never inherits the pending write.
	conn, err := src.DB.Conn(ctx)
	if err != nil {
		return fail(errProfileData)
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fail(errProfileData)
	}
	defer tx.Rollback()
	var rev int64
	var prefs []byte
	if tx.QueryRowContext(ctx, readLibrarySettings).Scan(&rev, &prefs) != nil || rev != before.generation || sha256.Sum256(prefs) != before.settings {
		return fail(catalog.ErrChanged)
	}
	old, err := routeFrom(ctx, tx, before.view, prefs, false)
	if err != nil || !old.same(before.routes.routePolicy) {
		return fail(catalog.ErrChanged)
	}
	delta, err := jsonv2.Marshal(map[string]routePolicy{"simple_routing": next})
	if err != nil {
		return fail(errProfileData)
	}
	merged, err := storage.MergeCrownJSON(prefs, delta)
	if err != nil {
		return fail(errProfileData)
	}
	settings := &routeSettings{routePolicy: next}
	client := ProfileConnector{routes: settings, protection: before.protection, system: before.system}
	if before.view.Selection.Effective.Kind != routing.ChoiceServer {
		client.selectorURL = profileCheckURL
	}
	// Build isolated bindings from the proposed preferences. In particular,
	// learning can adapt the selector header before the final policy check.
	// Neither this preflight nor a failed edit mutates the running keeper.
	candidate := before
	candidate.routes, candidate.settings = settings, sha256.Sum256(merged)
	preview := profileWindow{source: src, list: candidate}
	planCtx := preview.experienceSession(preview.trafficSession(ctx))
	req, err := client.verifiedRequest(planCtx, tx, before.view, merged)
	if err != nil {
		return fail(err)
	}
	if _, err = client.trafficContext(planCtx, before.view, req); err != nil {
		return fail(err)
	}
	if req.Listener.Port != before.port || live != nil && live.config != sha256.Sum256(req.Config) {
		return fail(catalog.ErrChanged)
	}
	if dry {
		return before, nil
	}
	if err = updateLibrarySettings(ctx, tx, rev, prefs, merged); err != nil {
		return fail(err)
	}
	commit := func() error { return commitRoute(ctx, tx, conn) }
	if live != nil {
		// The owner has revalidated the exact choice and proposed settings,
		// and SQLite has accepted the write. Only this stream may apply it.
		if err = live.commit(ctx, commit, before, settings); err != nil {
			return fail(err)
		}
	} else if err = commit(); err != nil {
		return fail(err)
	}
	candidate.generation++
	return candidate, nil
}

func commitRoute(ctx context.Context, tx *sql.Tx, conn *sql.Conn) error {
	if ctx.Err() != nil {
		return errProfileData
	}
	if tx.Commit() != nil {
		// SQLite may already have rolled back on its own.
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		return errProfileData
	}
	return nil
}
