package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"net/url"
	"runtime"
	"slices"
	"strconv"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/keywords"
	services "ThroneCore/crown/routing"
)

// Apply only to the owner's already authorized launchplan. Detached
// callers and the VM relay have no authority to enable a direct outbound.
func (r *routeSettings) apply(ctx context.Context, tx *sql.Tx, v catalog.View, prefs []byte, req *connection.Request) error {
	if r == nil {
		var fields map[string]json.RawMessage
		if len(prefs) > 0 && (jsonv2.Unmarshal(prefs, &fields) != nil || fields["simple_routing"] != nil) {
			return catalog.ErrUnsupported
		}
		return nil
	}
	current, err := routeFrom(ctx, tx, v, prefs, r.vm)
	if err != nil || !current.same(r.routePolicy) {
		return catalog.ErrChanged
	}
	if r.plain() {
		return nil
	}
	if r.vm || r.Mode == routing.ModeCustom || req.KillSwitch || req.Listener.Host != listenAddr || req.Validate() != nil {
		return catalog.ErrUnsupported
	}
	config, err := r.compose(v, req.Config)
	if err != nil {
		return err
	}
	req.Config = config
	return ctx.Err()
}

// Match the pinned Bypass_Russia resource. A private profile never parses
// a route link from an import or accepts a rule-set URL from the renderer.
// These are Throne's built-in list entries, not service names. In
// particular, two entries come from a different source than MetaCubeX.
var smartSets = []struct{ tag, address string }{
	{"geoip-ru", "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geoip/ru.srs"},
	{"geosite-ru", "https://raw.githubusercontent.com/hiddify/hiddify-geo/rule-set/country/geosite-ru.srs"},
	{"geosite-category-ru", "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/category-ru.srs"},
	{"geosite-ru-available-only-inside", "https://raw.githubusercontent.com/runetfreedom/russia-v2ray-rules-dat/release/sing-box/rule-set-geosite/geosite-ru-available-only-inside.srs"},
}

type routeObject map[string]any

const trafficRouteIndex = 2

// Refuse any additional DNS rules, servers or resolver settings before
// negotiating the insertion indices with the core.
func trafficDNS(dns, resolver json.RawMessage) bool {
	var d struct {
		Servers []struct {
			Type string `json:"type"`
			Tag  string `json:"tag"`
		} `json:"servers"`
		Final string `json:"final"`
	}
	var r struct {
		Server string `json:"server"`
	}
	strict := jsonv2.RejectUnknownMembers(true)
	return jsonv2.Unmarshal(dns, &d, strict) == nil && len(d.Servers) == 1 && d.Servers[0].Type == "local" && d.Servers[0].Tag == "dns-local" &&
		d.Final == "dns-local" && jsonv2.Unmarshal(resolver, &r, strict) == nil && r.Server == "dns-local"
}

func (p routePolicy) compose(v catalog.View, config []byte) ([]byte, error) {
	var top, route map[string]json.RawMessage
	var out []json.RawMessage
	var final string
	if !p.Mode.Selectable() || !p.valid() ||
		jsonv2.Unmarshal(config, &top) != nil || jsonv2.Unmarshal(top["route"], &route) != nil ||
		len(route) != 2 || route["default_domain_resolver"] == nil || jsonv2.Unmarshal(route["final"], &final) != nil || final != "proxy" {
		return nil, catalog.ErrUnsupported
	}
	if trafficOverlay(p.Mode) && !trafficDNS(top["dns"], route["default_domain_resolver"]) {
		return nil, catalog.ErrUnsupported
	}
	if raw := top["outbounds"]; raw != nil && jsonv2.Unmarshal(raw, &out) != nil {
		return nil, catalog.ErrUnsupported
	}
	if v.Selection.Effective.Kind == routing.ChoiceAuto {
		if len(out) == 0 {
			return nil, catalog.ErrUnsupported
		}
		header, err := p.selector(v.Servers, out[0])
		if err != nil {
			return nil, err
		}
		out[0] = header
	}
	// The existing DNS object, default domain resolver, proxy final, mixed
	// inbound, endpoint and every user outbound stay intact. The launch
	// probe must traverse the proxy even if a program or site says direct.
	probe, err := url.Parse(profileCheckURL)
	if err != nil || probe.Hostname() == "" || probe.Scheme != "https" {
		return nil, catalog.ErrUnsupported
	}
	rules := []routeObject{
		{"domain": []string{probe.Hostname()}, "port": 443, "action": "route", "outbound": "proxy"},
		{"protocol": "dns", "action": "hijack-dns"},
		{"ip_is_private": true, "action": "route", "outbound": "direct"},
	}
	input := routing.ComposeInput{Mode: p.Mode, GOOS: runtime.GOOS, Own: p.Own, Choices: p.Choices}
	if trafficOverlay(p.Mode) {
		input.Base = []routing.BaseRule{{Name: "Bypass_Russia", ComposedRule: routing.ComposedRule{
			Direction: services.Direct, Match: routing.MatchRuleSet,
		}}}
		input.Services = services.Bundled()
	}
	var sets []routeObject
	// Only the core can mark service sets optional after accepting the
	// overlay. Every download, including a retry, must use the proxy.
	seen := map[string]string{}
	addSet := func(tag, address string) bool {
		if previous, ok := seen[tag]; ok {
			return previous == address
		}
		seen[tag] = address
		sets = append(sets, routeObject{"type": "remote", "tag": tag, "format": "binary", "url": address, "http_client": routeObject{"detour": "proxy"}})
		return true
	}
	for _, rule := range routing.Compose(input) {
		outbound := "proxy"
		if rule.Direction == services.Direct {
			outbound = "direct"
		} else if rule.Direction != services.VPN {
			return nil, catalog.ErrUnsupported
		}
		values := rule.Values
		switch rule.Match {
		case routing.MatchRuleSet:
			if rule.Origin == routing.OriginBase {
				for _, set := range smartSets {
					if !addSet(set.tag, set.address) {
						return nil, catalog.ErrUnsupported
					}
					values = append(values, set.tag)
				}
			}
			for _, set := range rule.RuleSets {
				tag := set.ListName()
				if tag == "" {
					tag = set.Source + "-" + set.Name
				}
				values = append(values, tag)
				if !addSet(tag, set.URL()) {
					return nil, catalog.ErrUnsupported
				}
			}
		case routing.MatchProcessName, routing.MatchProcessPath, routing.MatchDomainSuffix:
		default:
			return nil, catalog.ErrUnsupported
		}
		if len(values) == 0 {
			return nil, catalog.ErrUnsupported
		}
		rules = append(rules, routeObject{string(rule.Match): values, "action": "route", "outbound": outbound})
	}
	out = append(out, json.RawMessage(`{"type":"direct","tag":"direct"}`))
	if len(sets) > 0 {
		route["rule_set"], err = json.Marshal(sets)
	}
	if err == nil {
		route["rules"], err = json.Marshal(rules)
	}
	if err == nil {
		top["route"], err = json.Marshal(route)
	}
	if err == nil {
		top["outbounds"], err = json.Marshal(out)
	}
	if err != nil {
		return nil, catalog.ErrUnsupported
	}
	data, err := json.Marshal(top)
	if err != nil || len(data) > (4<<20)-64 {
		return nil, catalog.ErrUnsupported
	}
	return data, nil
}

// Re-tier only the exact, checked membership from SelectorRequest.
// Auto server selection and automatic traffic mode are independent.
func (p routePolicy) selector(servers routing.Catalog, raw []byte) (json.RawMessage, error) {
	var header map[string]json.RawMessage
	var tags []string
	var kind, tag string
	if jsonv2.Unmarshal(raw, &header) != nil || jsonv2.Unmarshal(header["type"], &kind) != nil || kind != routing.SelectorType ||
		jsonv2.Unmarshal(header["tag"], &tag) != nil || tag != "proxy" || jsonv2.Unmarshal(header["outbounds"], &tags) != nil {
		return nil, catalog.ErrUnsupported
	}
	keys := checkconfig.Bundled().WLKeywords
	pool := servers.Subscriptions
	if len(pool) == 0 {
		pool = servers.Own
	}
	pool = slices.Clone(pool)
	for i := range pool {
		pool[i].Whitelist = keywords.IsWhitelistServer(pool[i].Name, keys)
	}
	spec, wl, ok := routing.AutoSpecs(routing.Catalog{Subscriptions: pool})
	if !ok {
		return nil, catalog.ErrChanged
	}
	if p.Mode == routing.ModeWhitelist {
		spec = wl
	}
	var tiers [][]string
	var expected []string
	for _, ids := range spec.Tiers {
		tier := make([]string, 0, len(ids))
		for _, id := range ids {
			tier = append(tier, "member-"+strconv.FormatInt(id, 10))
		}
		expected = append(expected, tier...)
		tiers = append(tiers, tier)
	}
	slices.Sort(expected)
	slices.Sort(tags)
	if !slices.Equal(expected, tags) {
		return nil, catalog.ErrChanged
	}
	if len(tiers) < 2 {
		return raw, nil
	}
	header["strategy"] = json.RawMessage(`"priority"`)
	header["outbounds"], _ = json.Marshal(slices.Concat(tiers...))
	if trafficOverlay(p.Mode) {
		// PreferWhitelists targets only the implicit last tier. Keep all
		// members in order, naming only ordinary servers in the tiers.
		tiers = tiers[:len(tiers)-1]
	}
	header["tiers"], _ = json.Marshal(tiers)
	return json.Marshal(header)
}
