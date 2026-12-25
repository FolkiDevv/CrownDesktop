package routing

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	services "ThroneCore/crown/routing"
)

// OwnKind is the kind of an own rule.
type OwnKind string

const (
	// OwnProgram matches a program by the full path of its file.
	OwnProgram OwnKind = "program"
	// OwnDomain matches a site with its subdomains (lowercase punycode, no leading dot).
	OwnDomain OwnKind = "domain"
)

// OwnRule is one of «Свои правила».
type OwnRule struct {
	Kind      OwnKind            `json:"kind"`
	Direction services.Direction `json:"direction"`
	Value     string             `json:"value"`
}

// MaxOwnRules as Qt's kMaxOwnRules: the list goes into every config.
const MaxOwnRules = 512

// Match is what a composed rule matches on, as sing-box names it.
type Match string

const (
	MatchProcessPath      Match = "process_path"
	MatchProcessPathRegex Match = "process_path_regex"
	MatchProcessName      Match = "process_name"
	MatchDomainSuffix     Match = "domain_suffix"
	MatchRuleSet          Match = "rule_set"
)

// RuleOrigin says which layer a composed rule comes from.
type RuleOrigin string

const (
	OriginLeading RuleOrigin = "leading"
	OriginOwn     RuleOrigin = "own"
	OriginService RuleOrigin = "service"
	OriginBase    RuleOrigin = "base"
)

// ComposedRule is one rule of the routing in effect.
type ComposedRule struct {
	Origin    RuleOrigin
	Name      string
	Direction services.Direction
	Match     Match
	Values    []string
	// Service is the service ID of a service rule.
	Service string
	// RuleSets of a service rule: the URL or the name of Throne's list.
	RuleSets []services.RuleSet
}

// BaseRule is a rule of Bypass_Russia (or the whitelist base) that the composition keeps as it is.
type BaseRule struct {
	Name string
	// Leading: a service rule that stays ahead of everything (DNS hijacking, sniffing, private networks direct).
	Leading bool
	ComposedRule
}

// ComposeInput is everything the routing of a mode is built from.
type ComposeInput struct {
	Mode             Mode
	WhitelistNetwork bool
	Base             []BaseRule
	Services         services.List
	// Choices are the user's moved switches by service ID.
	Choices map[string]services.Direction
	Own     []OwnRule
	// FolderPattern is the process_path_regex for a program whose folder changes with updates, "" for one matched by
	// its path (RoutingSettings::ProgramPattern).
	FolderPattern func(path string) string
	// GOOS picks the process names of game services.
	GOOS string
}

// Compose is Routing::ComposeRules: the base's leading service rules, then «Свои правила» (program paths, program
// folders, sites; «Напрямую» before «Через VPN»; a deeper site before the site it belongs to), then the services in the
// list's order at their switches, then the rest of the base. Where overrides do not apply (OverridesApply) only the
// base runs: «Белые списки» and «Авто» in a network with whitelists ignore own and service rules.
func Compose(in ComposeInput) []ComposedRule {
	var out []ComposedRule
	base := 0
	for ; base < len(in.Base) && in.Base[base].Leading; base++ {
		r := in.Base[base].ComposedRule
		r.Origin, r.Name = OriginLeading, in.Base[base].Name
		out = append(out, r)
	}
	if OverridesApply(in.Mode, in.WhitelistNetwork) {
		out = append(out, ownRules(in.Own, in.FolderPattern)...)
		out = append(out, serviceRules(in.Services.ForOS(in.GOOS), in.Choices, in.GOOS)...)
	}
	for _, b := range in.Base[base:] {
		r := b.ComposedRule
		r.Origin, r.Name = OriginBase, b.Name
		out = append(out, r)
	}
	return out
}

var directions = [2]services.Direction{services.Direct, services.VPN}

func ownRules(own []OwnRule, folderPattern func(string) string) []ComposedRule {
	var paths, folders [2][]string
	var sites []OwnRule
	for _, r := range own {
		at := 1
		if r.Direction == services.Direct {
			at = 0
		}
		if r.Kind == OwnDomain {
			sites = append(sites, r)
			continue
		}
		pattern := ""
		if folderPattern != nil {
			pattern = folderPattern(r.Value)
		}
		if pattern == "" {
			paths[at] = appendNew(paths[at], r.Value)
		} else {
			folders[at] = appendNew(folders[at], pattern)
		}
	}
	var out []ComposedRule
	for at, d := range directions {
		if len(paths[at]) > 0 {
			out = append(out, ComposedRule{Origin: OriginOwn, Name: "own-programs-" + string(d), Direction: d, Match: MatchProcessPath, Values: paths[at]})
		}
	}
	for at, d := range directions {
		if len(folders[at]) > 0 {
			out = append(out, ComposedRule{Origin: OriginOwn, Name: "own-folders-" + string(d), Direction: d, Match: MatchProcessPathRegex, Values: folders[at]})
		}
	}
	slices.SortStableFunc(sites, func(a, b OwnRule) int {
		da, db := strings.Count(a.Value, "."), strings.Count(b.Value, ".")
		if da != db {
			return db - da
		}
		if a.Direction == services.Direct && b.Direction != services.Direct {
			return -1
		}
		if b.Direction == services.Direct && a.Direction != services.Direct {
			return 1
		}
		return 0
	})
	for from := 0; from < len(sites); {
		d := sites[from].Direction
		var domains []string
		for ; from < len(sites) && sites[from].Direction == d; from++ {
			domains = appendNew(domains, sites[from].Value)
		}
		out = append(out, ComposedRule{Origin: OriginOwn, Name: "own-sites-" + string(d), Direction: d, Match: MatchDomainSuffix, Values: domains})
	}
	return out
}

func serviceRules(list services.List, choices map[string]services.Direction, goos string) []ComposedRule {
	var out []ComposedRule
	for _, s := range list.Services {
		chosen := s.Default
		if d, ok := choices[s.ID]; ok && (d == services.Direct || d == services.VPN) {
			chosen = d
		}
		for i, r := range s.Rules {
			c := ComposedRule{Origin: OriginService, Name: fmt.Sprintf("service-%s-%d", s.ID, i), Direction: r.DirectionFor(chosen), Service: s.ID}
			if len(r.RuleSets) > 0 {
				c.Match, c.RuleSets = MatchRuleSet, slices.Clone(r.RuleSets)
			} else if names := r.Processes.For(goos); len(names) > 0 {
				c.Match, c.Values = MatchProcessName, slices.Clone(names)
			} else {
				continue
			}
			out = append(out, c)
		}
	}
	return out
}

func appendNew(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

// RuleSetFailure is a rule set the core could not load at start.
type RuleSetFailure struct {
	// Service is the service the set belongs to, "" for a set of the base or the user's own.
	Service string
	Tag     string
}

// ErrRequiredRuleSet: a rule set the routing cannot go without failed. The start fails; it never turns into success.
var ErrRequiredRuleSet = errors.New("routing: a required rule set is unavailable")

// Availability is ADR 0012: a service's rule set may be missing only where it is optional — a config built from the
// managed «Умный» with its overrides applied, whose service sets the core marked optional (services.MarkOptional).
// Those services are reported as unavailable for the UI; any other failure is the start's error.
func Availability(mode Mode, whitelistNetwork, overlayTaken bool, failures []RuleSetFailure) (unavailable []string, err error) {
	optional := overlayTaken && OverridesApply(mode, whitelistNetwork)
	for _, f := range failures {
		if f.Service == "" || !optional {
			return nil, fmt.Errorf("%w: %s", ErrRequiredRuleSet, f.Tag)
		}
		unavailable = appendNew(unavailable, f.Service)
	}
	slices.Sort(unavailable)
	return unavailable, nil
}
