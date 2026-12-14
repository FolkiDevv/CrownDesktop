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
	// The managed selectors whose state the «Авто» watcher reads for its hints.
	autoTag, autoWhitelistTag string
	// crownSelector: the auto-selectors Crown built run on crown-auto-selector (ADR 0013); countryTags are the country
	// selectors among them.
	crownSelector bool
	countryTags   []string
	// What telemetry's connection events know of this Start (#101).
	telemetry connection.Plan
	// The config's route is the managed «Умный» profile, the only one built with «Сервисы маршрутизации»: the client asks
	// for the overlay only there (AutoMode::PrepareStart). A profile of the classic interface may name the same rule sets
	// for rules of the user's own, which must keep failing the start (ADR 0012).
	serviceRules bool
	// Set by Adjust: the service rule sets it made optional, by tag, with the IDs of their services (routing.MarkOptional).
	optionalSets map[string][]string

	// Set by Adjust. whitelistSelector is the overlay's copy of «Авто» that the whitelist rules route through, "" when
	// they route through the proxy itself.
	whitelistSelector string
	mode              string
	err               error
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
		crownSelector:    request.GetCrownAutoSelector(),
		countryTags:      slices.Clone(request.GetCountrySelectorTags()),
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

func (s *Start) apply(options *option.Options) error {
	if s.serviceRules {
		s.optionalSets = routing.MarkOptional(options, RoutingServices())
	}
	// The tuning first: the overlay's copy of «Авто» takes its settings as tuned. The countries on Crown's own type are
	// tuned too: their stored results of another network must not count either.
	tuneTags := s.managedTags
	if s.crownSelector && len(s.countryTags) > 0 {
		tuneTags = append(slices.Clone(tuneTags), s.countryTags...)
	}
	if len(tuneTags) > 0 {
		err := autotune.Apply(options, autotune.Params{
			ManagedTags:  tuneTags,
			Config:       CheckConfig(),
			NetworkSince: NetworkSince(),
			Now:          time.Now(),
		})
		if err != nil {
			return E.Cause(err, "auto-selector tuning")
		}
	}
	tuned := s.managedTags
	if s.overlay != nil {
		p := *s.overlay
		p.InitialMode = InitialMode()
		p.AutoSelector = s.autoTag
		if err := overlay.Apply(options, p); err != nil {
			return err
		}
		s.mode = p.InitialMode
		if s.whitelistSelector = overlay.WhitelistSelectorOf(options, p); s.whitelistSelector != "" {
			tuned = append(slices.Clone(tuned), s.whitelistSelector)
		}
	}
	if len(tuned) > 0 {
		logTuned(options, tuned)
	}
	// Last: the overlay copies «Авто» as an auto-selector, and the copy moves too.
	if s.crownSelector {
		own := append(slices.Clone(tuned), s.countryTags...)
		if moved := crownauto.Convert(options, own); len(moved) > 0 {
			log.Printf("crown auto-select: %q run on %s", moved, crownauto.Type)
		}
	}
	return nil
}

// logTuned writes the check settings of each tuned selector to the core's log: the one place the tuned config shows.
func logTuned(options *option.Options, tags []string) {
	for _, outbound := range options.Outbounds {
		selector, ok := outbound.Options.(*option.AutoSelectorOutboundOptions)
		if !ok || !slices.Contains(tags, outbound.Tag) {
			continue
		}
		passive := selector.Passive != nil && selector.Passive.Enabled
		log.Printf("crown autotune: %q timeout %s, watch_interval %s, connectivity_url %s, passive %t, warm %d",
			outbound.Tag, time.Duration(selector.Timeout), time.Duration(selector.WatchInterval), selector.ConnectivityURL, passive,
			len(selector.Warm))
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
