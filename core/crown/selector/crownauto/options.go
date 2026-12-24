// Package crownauto is the outbound type crown-auto-selector (ADR 0013, FolkiDevv/CrownDesktop#205): the auto-selectors
// Crown builds («Авто», «Авто · белые списки», a country) on the model of package selector instead of sing-box's
// auto-selector. The type implements the interfaces of auto-selector the router, the RPC and the client use
// (adapter.OutboundGroup, adapter.URLTestGroup, adapter.InterfaceUpdateListener, adapter.DialFailureListener,
// group.AutoSelectorGroup), so none of them changes.
//
// # Parts
//
//   - Options and Convert: the type's own options, and the step of a Start that moves the auto-selectors Crown built
//     onto the type (core/crown/api); the selectors of the classic interface stay on auto-selector.
//   - runner: one selector.Machine per box and per set of check settings, shared by every crown-auto-selector of the
//     box over those settings, so a server is checked once for all of them. One lock serializes the events; the
//     checks run in goroutines and come back as events.
//   - Outbound: one policy of the machine. New connections go through the selection (UDP through Machine.ForUDP); a dial
//     that fails is tried again through Machine.Fallback; the connections are kept by server and only those of the
//     failed server close. A UDP flow does not close: it opens again through the server for UDP in place (udpFlow), when
//     its server fails or its server's UDP breaks.
//   - traffic: every connection of a plain server is watched; traffic through a server with no answer from it for
//     stallAfter is selector.ConnStalled. The UDP check (udpcheck.go) is a DNS query through the server.
//   - NetworkSource: the Crown core's word on the physical network (netwatch on the desktop).
//   - Learn: the step of a Start that lets the selectors remember their servers (package experience, ADR 0014).
//   - Events (events.go): what the selectors do goes out to the listeners of the box (Listen), in order: the «Авто»
//     watcher and telemetry hear the selection, «никто не отвечает», «снова отвечают» and the checks instead of
//     reading the status over and over. The watcher puts the servers for whitelists first with the whitelist rules
//     (Outbound.PreferWhitelists).
package crownauto

import (
	"slices"

	"ThroneCore/crown/selector/experience"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/group"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/json/badoption"
)

// Type is the outbound type.
const Type = "crown-auto-selector"

// Options configure a crown-auto-selector. A zero number takes the default of selector.DefaultParams.
type Options struct {
	// Outbounds are the servers in the order of the config: it orders the untested ones.
	Outbounds []string `json:"outbounds"`
	// Strategy "priority" orders the servers by Tiers, "latency" (or empty) by latency over all of them.
	Strategy string `json:"strategy,omitempty"`
	// Tiers order the servers for the priority strategy, most preferred first: a server is in the first tier listing
	// it, and the servers no tier lists share one more tier after the last. Without tiers each server is a tier of its
	// own, in the order of Outbounds.
	Tiers [][]string `json:"tiers,omitempty"`
	// URL is checked through a server to tell whether it works.
	URL string `json:"url,omitempty"`
	// Timeout is how long one check may take (selector.Params.ProbeTimeout).
	Timeout badoption.Duration `json:"timeout,omitempty"`
	// WatchInterval is how often the selected server is checked (selector.Params.WatchInterval).
	WatchInterval badoption.Duration `json:"watch_interval,omitempty"`
	// RefreshInterval is how often every other server is checked, in the background.
	RefreshInterval badoption.Duration `json:"refresh_interval,omitempty"`
	// Tolerance, in milliseconds, is how much faster a server of the same tier must be to take the selection.
	Tolerance uint16 `json:"tolerance,omitempty"`
	// Warm are the latencies of the last run, to order the untested servers; an entry with rtt 0 orders nothing.
	Warm []option.AutoSelectorWarmEntry `json:"warm,omitempty"`
	// Pinned is a server the user chose by hand: new connections go through it while it is not down.
	Pinned string `json:"pinned,omitempty"`
	// RestoreSelected false: the selection of the last run (the cache file) is not the first one.
	RestoreSelected *bool `json:"restore_selected,omitempty"`
	// DialRetries is how many more servers one dial may try after the first fails; zero takes 2.
	DialRetries int `json:"dial_retries,omitempty"`
	// PreferLast: the servers no tier lists go first from the start (Outbound.PreferWhitelists): «Авто» of a core
	// that starts with the whitelist rules.
	PreferLast bool `json:"prefer_last,omitempty"`

	// name, memory and servers are set by Learn, on the options in memory only: the config never carries them.
	name    string
	memory  *experience.Memory
	servers map[string]identity
}

// defaultDialRetries is the auto-selector's own default (dial_retries).
const defaultDialRetries = 2

// Convert moves the auto-selectors of options whose tags are in tags onto the type, in place, and returns the tags it
// moved. A tag that names no auto-selector, or one that balances its traffic (the type has no balancing), stays as
// it is. The check numbers of the auto-selector are not taken: they mean other things there, and the type runs on
// the defaults of the model. RestoreSelected is the type's own (core/crown/autotune sets it).
func Convert(options *option.Options, tags []string) []string {
	var moved []string
	for i := range options.Outbounds {
		outbound := &options.Outbounds[i]
		if outbound.Type != C.TypeAutoSelector || !slices.Contains(tags, outbound.Tag) {
			continue
		}
		source, ok := outbound.Options.(*option.AutoSelectorOutboundOptions)
		// A balancer, and a selector behind a hop (upstream): the model checks neither the spread nor the hop.
		if !ok || source == nil || source.Balance || source.Upstream != "" {
			continue
		}
		outbound.Type = Type
		outbound.Options = FromAutoSelector(source)
		moved = append(moved, outbound.Tag)
	}
	return moved
}

// FromAutoSelector is the options of the type for an auto-selector's.
func FromAutoSelector(source *option.AutoSelectorOutboundOptions) *Options {
	options := &Options{
		Outbounds:   slices.Clone(source.Outbounds),
		URL:         source.URL,
		Tolerance:   source.Tolerance,
		Warm:        slices.Clone(source.Warm),
		Pinned:      source.Pinned,
		DialRetries: source.DialRetries,
	}
	if source.Strategy == group.StrategyPriority {
		options.Strategy = group.StrategyPriority
		for _, tier := range source.Tiers {
			options.Tiers = append(options.Tiers, slices.Clone(tier))
		}
	}
	return options
}

// tiers are the tiers of the model for options, numbered as the priorities of auto-selector (the «Авто» watcher reads
// the tier of the selection as its priority): by the priority strategy, the listed tiers, an empty one kept, and one
// tier more for the servers no tier lists; without tiers, each server a tier of its own; by latency, one tier of every
// server. A tier that lists a server outside Outbounds is an error, as in auto-selector.
func (o *Options) tiers() ([][]string, error) {
	if o.Strategy != group.StrategyPriority {
		return [][]string{slices.Clone(o.Outbounds)}, nil
	}
	listed := map[string]bool{}
	var tiers [][]string
	if len(o.Tiers) == 0 {
		for _, tag := range o.Outbounds {
			if !listed[tag] {
				listed[tag] = true
				tiers = append(tiers, []string{tag})
			}
		}
		return tiers, nil
	}
	for i, tier := range o.Tiers {
		kept := []string{}
		for _, tag := range tier {
			if !slices.Contains(o.Outbounds, tag) {
				return nil, E.New("tier ", i, ": unknown member ", tag)
			}
			if !listed[tag] {
				listed[tag] = true
				kept = append(kept, tag)
			}
		}
		tiers = append(tiers, kept)
	}
	var rest []string
	for _, tag := range o.Outbounds {
		if !listed[tag] {
			listed[tag] = true
			rest = append(rest, tag)
		}
	}
	if len(rest) > 0 {
		tiers = append(tiers, rest)
	}
	return tiers, nil
}
