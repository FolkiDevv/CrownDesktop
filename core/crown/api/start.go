package api

import (
	"context"
	"log"
	"slices"
	"sync"
	"time"

	"ThroneCore/crown/autotune"
	"ThroneCore/crown/overlay"
	"ThroneCore/crown/routing"
	"ThroneCore/crown/selector/crownauto"
	"ThroneCore/crown/telemetry/connection"

	"github.com/sagernet/sing-box/option"
	E "github.com/sagernet/sing/common/exceptions"
)

// Start is what CrownPrepareStart asked of one Start. A nil *Start, the Start without a CrownPrepareStart, leaves the
// config as the client built it.
type Start struct {
	overlay     *overlay.Params
	managedTags []string
	// The managed selectors whose events the «Авто» watcher hears for its hints.
	autoTag, autoWhitelistTag string
	// countryTags are the country selectors: with the managed ones they run on crown-auto-selector (ADR 0013).
	countryTags []string
	// learning: these selectors remember their servers (ADR 0014).
	learning bool
	// What telemetry's connection events know of this Start (#101).
	telemetry connection.Plan
	// The config's route is the managed «Умный» profile, the only one built with «Сервисы маршрутизации»: the client asks
	// for the overlay only there (AutoMode::PrepareStart). A profile of the classic interface may name the same rule sets
	// for rules of the user's own, which must keep failing the start (ADR 0012).
	serviceRules bool
	// Set by Adjust: the service rule sets it made optional, by tag, with the IDs of their services (routing.MarkOptional).
	optionalSets map[string][]string

	// Set by Adjust: the clash mode the core starts in.
	mode string
	err  error
}

var (
	preparedAccess sync.Mutex
	prepared       *Start
)

// PrepareStart answers CrownPrepareStart: it keeps the request for the next Start, replacing an earlier one. A request
// the overlay cannot take fails here, and the earlier one stays.
func PrepareStart(_ context.Context, request *PrepareStartRequest) (*PrepareStartResponse, error) {
	start := &Start{
		managedTags:      slices.Clone(request.GetManagedSelectorTags()),
		autoTag:          request.GetAutoSelectorTag(),
		autoWhitelistTag: request.GetAutoWhitelistSelectorTag(),
		telemetry:        telemetryPlan(request),
		serviceRules:     request.GetOverlay(),
		countryTags:      slices.Clone(request.GetCountrySelectorTags()),
		learning:         request.GetAutoLearning(),
	}
	if request.GetOverlay() {
		tags := request.GetOverlayTags()
		if request.GetOverlayRouteIndex() < 0 || request.GetOverlayDnsIndex() < 0 {
			return nil, E.New("crown prepare start: negative overlay index")
		}
		if tags.GetDirect() == "" || tags.GetProxy() == "" || tags.GetDnsRemote() == "" || tags.GetDnsLocal() == "" ||
			tags.GetDnsDirect() == "" {
			return nil, E.New("crown prepare start: the overlay needs every tag of overlay_tags")
		}
		start.overlay = &overlay.Params{
			RouteIndex:           int(request.GetOverlayRouteIndex()),
			DNSIndex:             int(request.GetOverlayDnsIndex()),
			Direct:               tags.GetDirect(),
			Proxy:                tags.GetProxy(),
			DNSRemote:            tags.GetDnsRemote(),
			DNSLocal:             tags.GetDnsLocal(),
			DNSDirect:            tags.GetDnsDirect(),
			RemoteDNSDisableIPv6: request.GetOverlayRemoteDnsDisableIpv6(),
		}
	}
	if start.learning {
		recallAuto(request.GetAutoMemory())
	}
	preparedAccess.Lock()
	prepared = start
	preparedAccess.Unlock()
	return &PrepareStartResponse{}, nil
}

// telemetryPlan is what the connection events take of request; a bad value of it only goes unused, it never fails the
// Start.
func telemetryPlan(request *PrepareStartRequest) connection.Plan {
	plan := connection.Plan{
		ServerTag: request.GetServerTag(),
		Restart:   request.GetRestart(),
		Rebuild:   request.GetAutoRebuild(),
	}
	plan.Auto = plan.ServerTag != "" &&
		(plan.ServerTag == request.GetAutoSelectorTag() || plan.ServerTag == request.GetAutoWhitelistSelectorTag())
	if !connection.RebuildTriggers[plan.Rebuild] {
		plan.Rebuild = ""
	}
	for _, server := range request.GetOwnServers() {
		if server.GetTag() == "" {
			continue
		}
		if plan.Own == nil {
			plan.Own = map[string]string{}
		}
		plan.Own[server.GetTag()] = connection.OwnServer(server.GetName()).Name
	}
	return plan
}

// TakeStart returns what the last CrownPrepareStart asked and forgets it: it holds for one Start, the one calling
// TakeStart, whether that Start succeeds or not. Nil when nothing was prepared. The Start begins here for telemetry's
// connect_attempt.
func TakeStart() *Start {
	preparedAccess.Lock()
	start := prepared
	prepared = nil
	preparedAccess.Unlock()
	var plan connection.Plan
	if start != nil {
		plan = start.telemetry
	}
	connection.Std().Starting(plan)
	return start
}

// Adjust is the first adjust step of boxmain.Create: it puts the overlay on options and tunes the managed
// auto-selectors, before Start keeps the route rules for the route tester. boxmain.Create has no way to fail an adjust
// step, so on an error Adjust leaves an empty config, which starts nothing (no inbound, no Tun), and Started reports
// the error for Start to stop that core.
func (s *Start) Adjust(options *option.Options) {
	if s == nil {
		return
	}
	if s.err = s.apply(options); s.err != nil {
		*options = option.Options{}
	}
}

// selectorNames are the names of the selectors tags in what «Авто» remembers: what the selector is, for the client gives
// the one it runs the same tag, whichever it is.
func (s *Start) selectorNames(tags []string) map[string]string {
	names := make(map[string]string, len(tags))
	for _, tag := range tags {
		switch {
		case tag == s.autoTag:
			names[tag] = "auto"
		case tag == s.autoWhitelistTag:
			names[tag] = "auto for whitelists"
		case slices.Contains(s.countryTags, tag):
			names[tag] = "country"
		default:
			names[tag] = "managed " + tag
		}
	}
	return names
}

func (s *Start) apply(options *option.Options) error {
	if s.serviceRules {
		s.optionalSets = routing.MarkOptional(options, RoutingServices())
	}
	// The selectors Crown built run on its own type, then lose the results of another network; the classic
	// interface's own stay on auto-selector.
	own := append(slices.Clone(s.managedTags), s.countryTags...)
	if len(own) > 0 {
		if moved := crownauto.Convert(options, own); len(moved) > 0 {
			log.Printf("crown auto-select: %q run on %s, learning %t", moved, crownauto.Type, s.learning)
			if s.learning {
				crownauto.Learn(options, s.selectorNames(moved), autoMemory)
			}
		}
		err := autotune.Apply(options, autotune.Params{Tags: own, NetworkSince: NetworkSince(), Now: time.Now()})
		if err != nil {
			return E.Cause(err, "auto-selector tuning")
		}
		logTuned(options, own)
	}
	if s.overlay != nil {
		p := *s.overlay
		p.InitialMode = InitialMode()
		if err := overlay.Apply(options, p); err != nil {
			return err
		}
		s.mode = p.InitialMode
		// A core that starts with the whitelist rules starts «Авто» with the servers for whitelists first; the «Авто»
		// watcher switches them on the run (auto.Watcher.sync).
		if s.mode == overlay.ModeWhitelist {
			preferLast(options, s.autoTag)
		}
	}
	return nil
}

// preferLast puts the servers for whitelists of «Авто», tag, first from the start.
func preferLast(options *option.Options, tag string) {
	for _, outbound := range options.Outbounds {
		if own, ok := outbound.Options.(*crownauto.Options); ok && tag != "" && outbound.Tag == tag {
			own.PreferLast = true
		}
	}
}

// logTuned writes what the tuning left of the last run to the core's log: the one place the tuned config shows.
func logTuned(options *option.Options, tags []string) {
	for _, outbound := range options.Outbounds {
		own, ok := outbound.Options.(*crownauto.Options)
		if !ok || !slices.Contains(tags, outbound.Tag) {
			continue
		}
		restore := own.RestoreSelected == nil || *own.RestoreSelected
		log.Printf("crown autotune: %q warm %d, restore selected %t", outbound.Tag, len(own.Warm), restore)
	}
}

// Started finishes the Start of the core whose context is ctx: it sets the clash mode the overlay starts in, which the
// core took from its cache file instead. An error, here or from Adjust, means the Start must stop that core and fail.
func (s *Start) Started(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if s.err != nil {
		return s.err
	}
	if s.overlay != nil {
		return overlay.Sync(ctx, s.mode)
	}
	return nil
}
