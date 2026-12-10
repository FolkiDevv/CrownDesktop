// Package overlay puts the whitelist rules on a config at Start, next to its routing profile's own, under the clash
// mode ModeWhitelist, and switches the running core between the two without a rebuild (FolkiDevv/Crown#104). The
// Kotlin reference is ClashModeOverlay with its ConfigGenerator blocks and AutoRegime in FolkiDevv/Crown.
package overlay

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/sagernet/sing-box/option"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/json"
)

const (
	// ModeWhitelist is the clash mode of the whitelist rules.
	ModeWhitelist = "whitelist"
	// ModeDefault is sing-box's default clash mode, in which the config routes by its routing profile alone.
	ModeDefault = "Rule"
)

// Params says where the overlay goes in a config the client generated and which tags it names. The tags are the
// client's own: the desktop's are in include/configs/generate_internal.h, Android has its own.
type Params struct {
	// RouteIndex is the position in route.rules of the routing profile's first rule, after the generator's head rules.
	RouteIndex int
	// DNSIndex is the position in dns.rules the overlay's DNS rules go to.
	DNSIndex int

	Direct    string
	Proxy     string
	DNSRemote string
	DNSLocal  string
	DNSDirect string

	// InitialMode is the clash mode the core starts in; empty is ModeDefault.
	InitialMode string
}

// Apply puts the overlay on options; boxmain.Create's adjust step. An index out of range is an error, so the core does
// not start rather than route past the profile's rules. A config that already carries the overlay is left as it is.
func Apply(options *option.Options, p Params) error {
	if err := p.check(); err != nil {
		return err
	}
	var routeCount, dnsCount int
	if options.Route != nil {
		routeCount = len(options.Route.Rules)
	}
	if options.DNS != nil {
		dnsCount = len(options.DNS.Rules)
	}
	if p.RouteIndex < 0 || p.RouteIndex > routeCount {
		return E.New("clash mode overlay: route rule index ", p.RouteIndex, " is out of range, the config has ", routeCount, " route rules")
	}
	if p.DNSIndex < 0 || p.DNSIndex > dnsCount {
		return E.New("clash mode overlay: DNS rule index ", p.DNSIndex, " is out of range, the config has ", dnsCount, " DNS rules")
	}
	if options.Route == nil {
		options.Route = &option.RouteOptions{}
	}
	if options.DNS == nil {
		options.DNS = &option.DNSOptions{}
	}
	route, dns := options.Route, options.DNS
	overlay, err := overlayRouteRules(p)
	if err != nil {
		return err
	}
	if !carriesOverlay(route.Rules, p.RouteIndex, overlay) {
		route.Rules = insert(route.Rules, p.RouteIndex, overlay)
		var dnsRules []option.DNSRule
		// A raw DNS object replaces the generator's servers: without the remote DNS it keeps its own rules, as in Kotlin.
		if members := remoteMembers(dns, p.DNSRemote); len(members) > 0 {
			dnsRules, err = overlayDNSRules(dns, p, members)
			if err != nil {
				return err
			}
		}
		marker, err := defaultModeMarker()
		if err != nil {
			return err
		}
		dns.Rules = insert(dns.Rules, p.DNSIndex, append(dnsRules, marker...))
		useLocalResolver(options, p)
	}
	ensureModeManager(options, p.initialMode())
	return nil
}

func (p Params) check() error {
	for _, tag := range []struct{ name, value string }{
		{"direct", p.Direct}, {"proxy", p.Proxy}, {"dns-remote", p.DNSRemote}, {"dns-local", p.DNSLocal}, {"dns-direct", p.DNSDirect},
	} {
		if tag.value == "" {
			return E.New("clash mode overlay: no tag for ", tag.name)
		}
	}
	if mode := p.initialMode(); mode != ModeWhitelist && mode != ModeDefault {
		return E.New("clash mode overlay: unknown initial mode ", strconv.Quote(p.InitialMode))
	}
	return nil
}

func (p Params) initialMode() string {
	switch {
	case p.InitialMode == "":
		return ModeDefault
	case strings.EqualFold(p.InitialMode, ModeWhitelist):
		return ModeWhitelist
	case strings.EqualFold(p.InitialMode, ModeDefault):
		return ModeDefault
	}
	return p.InitialMode
}

// carriesOverlay says whether the overlay's own route rules already stand at index: it was applied once. A rule of the
// config that merely names ModeWhitelist does not count, or the whitelist mode would run without its catch-all.
func carriesOverlay(rules []option.Rule, index int, overlay []option.Rule) bool {
	if index+len(overlay) > len(rules) {
		return false
	}
	present, err := json.Marshal(rules[index : index+len(overlay)])
	if err != nil {
		return false
	}
	wanted, err := json.Marshal(overlay)
	return err == nil && bytes.Equal(present, wanted)
}

// overlayRouteRules are the whitelist rules beyond the generator's head rules: private networks direct, everything
// else through the proxy (AutoRegime.overlay with its catch-all).
func overlayRouteRules(p Params) ([]option.Rule, error) {
	return decode[option.Rule](
		map[string]any{"clash_mode": ModeWhitelist, "ip_is_private": true, "action": "route", "outbound": p.Direct},
		map[string]any{"clash_mode": ModeWhitelist, "action": "route", "outbound": p.Proxy},
	)
}

// overlayDNSRules send every query the rules ahead leave to the remote DNS, the way the generator's appendDnsRoute sends
// one there: behind an AAAA guard when the config's remote DNS rules have one, and as a race when it races several
// remote servers.
func overlayDNSRules(dns *option.DNSOptions, p Params, members []string) ([]option.DNSRule, error) {
	conditions := func(extra map[string]any) map[string]any {
		rule := map[string]any{"clash_mode": ModeWhitelist}
		for key, value := range extra {
			rule[key] = value
		}
		return rule
	}
	var rules []any
	if remoteDisablesIPv6(dns.Rules, p.DNSRemote) {
		rules = append(rules, conditions(map[string]any{"query_type": []string{"AAAA"}, "action": "predefined"}))
	}
	if len(members) < 2 {
		rules = append(rules, conditions(map[string]any{"action": "route", "server": p.DNSRemote}))
		return decode[option.DNSRule](rules...)
	}
	// Evaluates precede the race rules: an armed race rule would hold back each later non-speculative evaluate.
	prefix := freeRacePrefix(dns.Rules)
	for i, member := range members {
		rules = append(rules, conditions(map[string]any{"action": "evaluate", "server": member, "tag": prefix + strconv.Itoa(i)}))
	}
	for _, rcode := range []string{"NOERROR", "NXDOMAIN"} {
		for i := range members {
			rules = append(rules, map[string]any{"match_response": prefix + strconv.Itoa(i), "response_rcode": rcode, "action": "respond", "race": true})
		}
	}
	// Held until every race rule missed; without it the query would fall through to a later rule's server.
	rules = append(rules, conditions(map[string]any{"action": "predefined", "rcode": "SERVFAIL"}))
	return decode[option.DNSRule](rules...)
}

// defaultModeMarker is a DNS rule that never matches, a core in both modes at once, and only puts ModeDefault in the
// core's mode list: sing-box lists the modes the rules name and adds default_mode, so a core started in ModeWhitelist
// would otherwise have no mode to switch back to.
func defaultModeMarker() ([]option.DNSRule, error) {
	return decode[option.DNSRule](map[string]any{
		"type": "logical",
		"mode": "and",
		"rules": []any{
			map[string]any{"clash_mode": ModeDefault},
			map[string]any{"clash_mode": ModeWhitelist},
		},
		"action": "reject",
	})
}

// remoteMembers are the remote DNS servers a race over the remote DNS runs, lead first: the generator tags them
// <remote>, <remote>-1, <remote>-2 and so on (dnsRoleTags). None when the config has no remote DNS.
func remoteMembers(dns *option.DNSOptions, remote string) []string {
	tags := make(map[string]bool, len(dns.Servers))
	for _, server := range dns.Servers {
		tags[server.Tag] = true
	}
	if !tags[remote] {
		return nil
	}
	members := []string{remote}
	for i := 1; tags[remote+"-"+strconv.Itoa(i)]; i++ {
		members = append(members, remote+"-"+strconv.Itoa(i))
	}
	return members
}

// remoteDisablesIPv6 says whether the config's first rule that sends queries to the remote DNS stands behind an AAAA
// guard, which the generator puts there when IPv6 is off for the remote DNS. Without such a rule it is unknown and the
// overlay sends AAAA queries on.
func remoteDisablesIPv6(rules []option.DNSRule, remote string) bool {
	for i, rule := range rules {
		action := rule.DefaultOptions.DNSRuleAction
		routes := action.Action == "route" && action.RouteOptions.Server == remote
		evaluates := action.Action == "evaluate" && action.EvaluateOptions.Server == remote
		if rule.Type != "" && rule.Type != "default" || !routes && !evaluates {
			continue
		}
		// A race group's guard stands before its first evaluate.
		for evaluates && i > 0 && rules[i-1].DefaultOptions.Action == "evaluate" {
			i--
		}
		return i > 0 && isIPv6Guard(rules[i-1])
	}
	return false
}

func isIPv6Guard(rule option.DNSRule) bool {
	options := rule.DefaultOptions
	predefined := options.PredefinedOptions
	return (rule.Type == "" || rule.Type == "default") && options.Action == "predefined" &&
		len(options.QueryType) == 1 && options.QueryType[0].String() == "AAAA" &&
		(predefined.Rcode == nil || *predefined.Rcode == 0) && len(predefined.Answer) == 0
}

// freeRacePrefix is a race tag prefix no rule of the config uses yet.
func freeRacePrefix(rules []option.DNSRule) string {
	used := func(prefix string) bool {
		for _, rule := range rules {
			options := rule.DefaultOptions
			if options.Action == "evaluate" && strings.HasPrefix(options.EvaluateOptions.Tag, prefix) ||
				options.MatchResponse != nil && strings.HasPrefix(options.MatchResponse.Tag, prefix) {
				return true
			}
		}
		return false
	}
	for i := 0; ; i++ {
		if prefix := "race" + strconv.Itoa(i) + "-"; !used(prefix) {
			return prefix
		}
	}
}

// useLocalResolver (FolkiDevv/Crown#109): with the whitelist overlay, server hostnames resolve through the network's
// own DNS, which the whitelists leave open; the direct DNS, which the user may point elsewhere, may be closed there.
// Direct traffic to a hostname keeps the resolver it had on its own outbound.
func useLocalResolver(options *option.Options, p Params) {
	hasLocal := false
	for _, server := range options.DNS.Servers {
		hasLocal = hasLocal || server.Tag == p.DNSLocal
	}
	if !hasLocal {
		return
	}
	previous := options.Route.DefaultDomainResolver
	if previous == nil {
		previous = &option.DomainResolveOptions{Server: p.DNSDirect}
	}
	options.Route.DefaultDomainResolver = &option.DomainResolveOptions{Server: p.DNSLocal, Strategy: previous.Strategy}
	for _, outbound := range options.Outbounds {
		if direct, isDirect := outbound.Options.(*option.DirectOutboundOptions); isDirect && outbound.Tag == p.Direct {
			resolver := *previous
			direct.DomainResolver = &resolver
		}
	}
}

// ensureModeManager makes sing-box build its clash mode manager, without which a clash_mode rule never matches: it
// builds one only for the Clash API (or a platform log writer, which the desktop has not). An API without
// external_controller listens nowhere.
func ensureModeManager(options *option.Options, mode string) {
	if options.Experimental == nil {
		options.Experimental = &option.ExperimentalOptions{}
	}
	if options.Experimental.ClashAPI == nil {
		options.Experimental.ClashAPI = &option.ClashAPIOptions{}
	}
	options.Experimental.ClashAPI.DefaultMode = mode
}

func insert[T any](rules []T, at int, added []T) []T {
	result := make([]T, 0, len(rules)+len(added))
	result = append(result, rules[:at]...)
	result = append(result, added...)
	return append(result, rules[at:]...)
}

// decode builds rules through their JSON form, as sing-box parses a config.
func decode[T any](rules ...any) ([]T, error) {
	content, err := json.Marshal(rules)
	if err != nil {
		return nil, err
	}
	decoded, err := json.UnmarshalExtended[[]T](content)
	if err != nil {
		return nil, E.Cause(err, "clash mode overlay: build rules")
	}
	return decoded, nil
}
