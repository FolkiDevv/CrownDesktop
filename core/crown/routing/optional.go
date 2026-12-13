package routing

import (
	"slices"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
)

// MarkOptional makes every remote rule set of options that belongs to a service of l optional (ADR 0012,
// core-patches/sing-box/0004). The caller applies it only to the managed «Умный» profile, the one built with the
// services' rules: a profile of the classic interface may name the same sets for rules of the user's own. Marked:
// with no cached copy, a failed download no longer fails the start, the set matches
// nothing until the core downloads it, and the service's traffic goes by the rules after it. Other rule sets (the
// «Умный» base, the user's own, ad blocking) still fail the start as before.
//
// A rule set belongs to a service by its tag, the name in Throne's built-in list (geosite-steam), which the client
// uses with its mirror, or by its URL, which the client uses for a name its list lacks. It returns the IDs of the
// services by each tag marked; nil when none is.
func MarkOptional(options *option.Options, l List) map[string][]string {
	if options == nil || options.Route == nil {
		return nil
	}
	byName, byURL := map[string][]string{}, map[string][]string{}
	for _, service := range l.Services {
		for _, rule := range service.Rules {
			for _, set := range rule.RuleSets {
				if name := set.ListName(); name != "" && !slices.Contains(byName[name], service.ID) {
					byName[name] = append(byName[name], service.ID)
				}
				if url := set.URL(); !slices.Contains(byURL[url], service.ID) {
					byURL[url] = append(byURL[url], service.ID)
				}
			}
		}
	}
	var marked map[string][]string
	for i := range options.Route.RuleSet {
		set := &options.Route.RuleSet[i]
		if set.Type != C.RuleSetTypeRemote {
			continue
		}
		var services []string
		for _, tag := range set.Tag {
			services = appendNew(services, byName[tag]...)
		}
		services = appendNew(services, byURL[set.RemoteOptions.URL]...)
		if len(services) == 0 {
			continue
		}
		set.RemoteOptions.Optional = true
		if marked == nil {
			marked = map[string][]string{}
		}
		for _, tag := range set.Tag {
			marked[tag] = services
		}
	}
	return marked
}

func appendNew(to []string, ids ...string) []string {
	for _, id := range ids {
		if !slices.Contains(to, id) {
			to = append(to, id)
		}
	}
	return to
}
