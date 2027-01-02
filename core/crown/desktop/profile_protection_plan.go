package desktop

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"strings"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
)

// Require the exact launchplan listener, DNS and route. In particular never
// overwrite a group's DNS, route rules, alternate resolver or listener auth.
// Preserve the verified outbounds as raw JSON, including selector options.
func plainProtectionPlan(r *connection.Request) (map[string]json.RawMessage, bool) {
	var top map[string]json.RawMessage
	if r.Validate() != nil || r.ProfileID <= 0 || r.KillSwitch || r.TunName != "" || len(r.TunCIDRs) != 0 ||
		r.Listener != (connection.Listener{Host: listenAddr, Port: r.Listener.Port}) ||
		jsonv2.Unmarshal(r.Config, &top) != nil || top["endpoints"] != nil || top["outbounds"] == nil {
		return nil, false
	}
	// Remarshal both sides as maps so object key order is immaterial.
	same := func(name string, want any) bool {
		var got any
		if jsonv2.Unmarshal(top[name], &got) != nil {
			return false
		}
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(want)
		return string(a) == string(b)
	}
	return top, same("inbounds", []map[string]any{{"tag": "mixed-in", "type": "mixed", "listen": listenAddr, "listen_port": r.Listener.Port}}) &&
		same("dns", map[string]any{"servers": []map[string]string{{"type": "local", "tag": "dns-local"}}, "final": "dns-local"}) &&
		same("route", map[string]any{"final": "proxy", "default_domain_resolver": map[string]string{"server": "dns-local"}})
}

// Apply only after catalog and route revalidation, before the final
// allowPlan check. No operation here changes the system resolver.
func (c *ProfileConnector) applyProtection(r *connection.Request) error {
	s := c.protection.defaults()
	if !s.valid() || s.Tun != c.protected || r.KillSwitch || r.Mode == connection.ModeTun {
		return catalog.ErrUnsupported
	}
	if !s.custom() {
		return nil
	}
	if c.allowPlan != nil || !c.routes.plain() || (r.Mode != connection.ModeProxyOnly && (s.Tun || r.Mode != connection.ModeSystemProxy)) {
		return catalog.ErrUnsupported
	}
	top, ok := plainProtectionPlan(r)
	if !ok {
		return catalog.ErrUnsupported
	}
	// Direct DNS resolves only the upstream itself. DNS traffic presented
	// to the core goes over HTTPS through the selected proxy. Neither a
	// DNS listener nor a direct traffic outbound is added.
	direct := map[string]string{"type": "local", "tag": "dns-direct"}
	if s.DirectDNS != "localhost" {
		direct["type"], direct["server"] = "udp", s.DirectDNS
	}
	if s.RemoteDNS == "" {
		s.RemoteDNS = defaultRemoteDNS
	}
	remote := map[string]string{"type": "https", "tag": "dns-remote", "detour": "proxy",
		"server": strings.TrimSuffix(strings.TrimPrefix(s.RemoteDNS, "https://"), "/dns-query"), "path": "/dns-query"}
	dns := map[string]any{"servers": []map[string]string{remote, direct}, "final": "dns-remote", "cache_capacity": 65536, "disable_cache": !s.DNSCache}
	route := map[string]any{"final": "proxy", "default_domain_resolver": map[string]string{"server": "dns-direct"},
		"rules": []map[string]any{{"action": "sniff"}, {"protocol": "dns", "action": "hijack-dns"}}}
	next := *r
	if s.Tun {
		next.Mode, next.KillSwitch = connection.ModeTun, s.KillSwitch
		next.TunName = "throne-tun"
		next.TunCIDRs = []string{"172.19.0.1/24"}
		if s.IPv6 {
			next.TunCIDRs = append(next.TunCIDRs, "fdfe:dcba:9876::1/96")
		}
		// The Linux profile follows SettingsValues and generate_route.
		// Never feed this name or its bypasses to a macOS utun adapter.
		excludes := []string{"127.0.0.0/8", "255.255.255.255/32", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "224.0.0.0/4", "fc00::/7", "fe80::/10", "ff00::/8"}
		if s.StrictRoute && !s.IPv6 {
			excludes = append(excludes, "::1/128")
		}
		tun := map[string]any{"type": "tun", "tag": "tun-in", "interface_name": next.TunName,
			"auto_route": true, "auto_redirect": true, "strict_route": s.StrictRoute, "mtu": s.MTU, "address": next.TunCIDRs, "route_exclude_address": excludes}
		var in []json.RawMessage
		if jsonv2.Unmarshal(top["inbounds"], &in) != nil {
			return catalog.ErrUnsupported
		}
		obj, _ := json.Marshal(tun)
		top["inbounds"], _ = json.Marshal(append(in, obj))
		route["auto_detect_interface"] = true
	}
	top["dns"], _ = json.Marshal(dns)
	top["route"], _ = json.Marshal(route)
	config, err := json.Marshal(top)
	if err != nil || len(config) > (4<<20)-64 || next.Validate() != nil {
		return catalog.ErrUnsupported
	}
	next.Config = config
	*r = next
	return nil
}
