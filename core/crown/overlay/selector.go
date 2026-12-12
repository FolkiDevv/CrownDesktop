package overlay

import (
	"reflect"
	"slices"
	"time"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing/common/json/badoption"
)

// The copy of «Авто» for the whitelist rules. The managed «Авто» runs ordinary servers first and the servers for
// whitelists as its last tier, so a core that switched to the whitelist rules would wait for every ordinary server to
// fail before it reached a server that works there. Before FolkiDevv/Crown#108 whitelists rebuilt the core with
// «Авто · белые списки», servers for whitelists first. The overlay keeps the switch without a rebuild and adds a copy
// of «Авто» with its last tier first: the whitelist rules and their remote DNS go through the copy, so the servers for
// whitelists carry the traffic from the moment the rules do. «Авто» itself is left as it is: its return to an ordinary
// server still tells the watcher that whitelists ended (regime.HintReturned).

// whitelistSuffix makes the tags of the copy of «Авто» and of the remote DNS servers that dial through it.
const whitelistSuffix = "-whitelist"

// defaultInterval is the core's interval of an auto-selector without one (protocol/group/autoselector.go).
const defaultInterval = time.Minute

// WhitelistSelector is the tag of the copy of the managed «Авто» autoSelector that the whitelist rules route through.
func WhitelistSelector(autoSelector string) string { return autoSelector + whitelistSuffix }

// WhitelistSelectorOf is the copy of «Авто» options carry after Apply with p, "" when the whitelist rules route through
// p.Proxy itself.
func WhitelistSelectorOf(options *option.Options, p Params) string {
	if p.AutoSelector == "" || p.AutoSelector != p.Proxy {
		return ""
	}
	tag := WhitelistSelector(p.AutoSelector)
	for _, outbound := range options.Outbounds {
		if _, isSelector := outbound.Options.(*option.AutoSelectorOutboundOptions); isSelector && outbound.Tag == tag {
			return tag
		}
	}
	return ""
}

// addWhitelistSelector puts the copy of «Авто» on options and returns its tag. It returns "" and changes nothing when
// the whitelist rules keep routing through p.Proxy: no managed «Авто», «Авто» behind another outbound (an exit or a
// chain in front of it, which the copy would bypass), a selector without tiers, or no member outside its tiers.
//
// The copy takes every setting of «Авто», autotune's included, except two: the tiers, the last first, and the watch of
// the selected server, which runs with the tier's own interval instead of on its own. Without traffic, in an ordinary
// network, the copy then probes no more than its tier needs.
func addWhitelistSelector(options *option.Options, p Params) string {
	if p.AutoSelector == "" || p.AutoSelector != p.Proxy {
		return ""
	}
	tag := WhitelistSelector(p.AutoSelector)
	var source *option.AutoSelectorOutboundOptions
	for _, outbound := range options.Outbounds {
		switch outbound.Tag {
		case tag:
			// Applied before, or a tag of the config's own: no second outbound of that tag.
			if _, isSelector := outbound.Options.(*option.AutoSelectorOutboundOptions); isSelector {
				return tag
			}
			return ""
		case p.AutoSelector:
			if outbound.Type == C.TypeAutoSelector {
				source, _ = outbound.Options.(*option.AutoSelectorOutboundOptions)
			}
		}
	}
	if source == nil || source.Strategy != group.StrategyPriority {
		return ""
	}
	tiers := lastTierFirst(source.Outbounds, source.Tiers)
	if tiers == nil {
		return ""
	}
	copied := *source
	// The members in the order of the tiers as well: a cold start, before any check, picks the first member listed.
	copied.Outbounds = inTierOrder(source.Outbounds, tiers)
	copied.Tiers = tiers
	copied.Warm = slices.Clone(source.Warm)
	interval := time.Duration(source.Interval)
	if interval <= 0 {
		interval = defaultInterval
	}
	copied.WatchInterval = badoption.Duration(interval)
	options.Outbounds = append(options.Outbounds, option.Outbound{Type: C.TypeAutoSelector, Tag: tag, Options: &copied})
	return tag
}

// lastTierFirst moves the members that no tier lists, the selector's last tier, ahead of the tiers; nil when there are
// none (or no tiers at all).
func lastTierFirst(members []string, tiers [][]string) [][]string {
	if len(tiers) == 0 {
		return nil
	}
	listed := make(map[string]bool, len(members))
	for _, tier := range tiers {
		for _, member := range tier {
			listed[member] = true
		}
	}
	var last []string
	for _, member := range members {
		if !listed[member] && !slices.Contains(last, member) {
			last = append(last, member)
		}
	}
	if len(last) == 0 {
		return nil
	}
	result := [][]string{last}
	for _, tier := range tiers {
		result = append(result, slices.Clone(tier))
	}
	return result
}

// inTierOrder lists members tier by tier, each in its order within members; members that no tier lists come last.
func inTierOrder(members []string, tiers [][]string) []string {
	result := make([]string, 0, len(members))
	for _, tier := range tiers {
		for _, member := range members {
			if slices.Contains(tier, member) && !slices.Contains(result, member) {
				result = append(result, member)
			}
		}
	}
	for _, member := range members {
		if !slices.Contains(result, member) {
			result = append(result, member)
		}
	}
	return result
}

// remoteThrough gives the remote DNS servers the whitelist rules query: each of members that dials through proxy is
// replaced by a copy that dials through selector, added to dns once. The rest stay as they are, and so does a member
// whose copy's tag is taken by a server that does not dial through selector.
func remoteThrough(dns *option.DNSOptions, members []string, proxy, selector string) []string {
	result := make([]string, len(members))
	for i, member := range members {
		result[i] = member
		index := slices.IndexFunc(dns.Servers, func(server option.DNSServerOptions) bool { return server.Tag == member })
		if index < 0 {
			continue
		}
		tag := member + whitelistSuffix
		if taken := slices.IndexFunc(dns.Servers, func(server option.DNSServerOptions) bool { return server.Tag == tag }); taken >= 0 {
			if _, ok := dialingThrough(dns.Servers[taken], selector, selector); ok {
				result[i] = tag
			}
			continue
		}
		if copied, ok := dialingThrough(dns.Servers[index], proxy, selector); ok {
			copied.Tag = tag
			dns.Servers = append(dns.Servers, copied)
			result[i] = tag
		}
	}
	return result
}

// dialingThrough copies server with its detour moved from proxy to selector; false when it does not dial through proxy.
func dialingThrough(server option.DNSServerOptions, proxy, selector string) (option.DNSServerOptions, bool) {
	value := reflect.ValueOf(server.Options)
	if value.Kind() != reflect.Pointer || value.IsNil() {
		return server, false
	}
	// A shallow copy: only the detour changes, the rest is shared with the server copied.
	copied := reflect.New(value.Elem().Type())
	copied.Elem().Set(value.Elem())
	wrapper, ok := copied.Interface().(option.DialerOptionsWrapper)
	if !ok {
		return server, false
	}
	dialer := wrapper.TakeDialerOptions()
	if dialer.Detour != proxy {
		return server, false
	}
	dialer.Detour = selector
	wrapper.ReplaceDialerOptions(dialer)
	return option.DNSServerOptions{Type: server.Type, Tag: server.Tag, Options: copied.Interface()}, true
}
