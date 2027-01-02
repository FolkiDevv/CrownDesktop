package desktop

import (
	"context"
	"crypto/sha256"

	"ThroneCore/crown/api"
	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/keywords"
	"ThroneCore/crown/overlay"
	"ThroneCore/gen"
	"google.golang.org/protobuf/proto"
)

func trafficOverlay(mode routing.Mode) bool {
	return mode == routing.ModeAuto || mode == routing.ModeSmart
}

type trafficKey struct{}

// One binding per connection. Only the single child RPC writer touches
// mode and revision. The window uses identity and the switch channel.
type trafficSession struct {
	done            <-chan struct{}
	changes         chan trafficChange
	routes          *routeSettings
	choice          routing.Choice
	mode            routing.Mode
	revision        int64
	whitelistServer bool
	config          [sha256.Size]byte
}

type trafficSnapshot struct {
	session     *trafficSession
	mode        routing.Mode
	finding     string
	unavailable []string
}

func (w *profileWindow) trafficSession(ctx context.Context) context.Context {
	w.traffic = nil
	r := w.list.routes
	if r == nil || !trafficOverlay(r.Mode) || !w.source.supportsSelectors() || w.source.library.options.allowPlan != nil ||
		r.vm || r.group || r.dns || w.list.protection.custom() || !r.valid() {
		return ctx
	}
	s := &trafficSession{done: ctx.Done(), changes: make(chan trafficChange), routes: r,
		choice: w.list.view.Selection.Effective, mode: r.Mode, revision: 1}
	w.traffic = s
	return context.WithValue(ctx, trafficKey{}, s)
}

type trafficStartKey struct{}

// Called after verifiedRequest and the stand policy. A detached connector
// cannot silently start Intelligence as a static Standard profile.
func (c *ProfileConnector) trafficContext(ctx context.Context, v catalog.View, r connection.Request) (context.Context, error) {
	s, _ := ctx.Value(trafficKey{}).(*trafficSession)
	if c.routes == nil || !trafficOverlay(c.routes.Mode) {
		if s != nil {
			return ctx, catalog.ErrChanged
		}
		return ctx, ctx.Err()
	}
	if s == nil || s.routes != c.routes || s.choice != v.Selection.Effective || s.mode != c.routes.Mode ||
		c.allowPlan != nil || c.routes.vm || c.routes.dns || c.routes.group || c.protected || c.protection.custom() ||
		r.KillSwitch || r.Mode != connection.ModeProxyOnly && r.Mode != connection.ModeSystemProxy || ctx.Err() != nil {
		return ctx, catalog.ErrUnsupported
	}
	switch s.choice.Kind {
	case routing.ChoiceServer:
		server, ok := v.Servers.Find(s.choice.Server)
		if !ok || r.ProfileID != server.ID {
			return ctx, catalog.ErrChanged
		}
		s.whitelistServer = keywords.IsWhitelistServer(server.Name, checkconfig.Bundled().WLKeywords)
	case routing.ChoiceAuto:
		if r.ProfileID != catalog.AutoID || c.selectorURL != profileCheckURL {
			return ctx, catalog.ErrChanged
		}
	case routing.ChoiceCountry:
		if r.ProfileID != catalog.CountryID || c.selectorURL != profileCheckURL {
			return ctx, catalog.ErrChanged
		}
	default:
		return ctx, catalog.ErrUnsupported
	}
	s.config = sha256.Sum256(r.Config)
	return context.WithValue(ctx, trafficStartKey{}, s), nil
}

type trafficRPC interface {
	request(string, proto.Message, proto.Message) error
}

func loadProfileTraffic(ctx context.Context, ctrl *control, config []byte) error {
	s, _ := ctx.Value(trafficKey{}).(*trafficSession)
	if s == nil {
		return loadExperience(ctx, ctrl, config)
	}
	if ctx.Value(trafficStartKey{}) != s || s.config != sha256.Sum256(config) {
		return catalog.ErrChanged
	}
	return s.start(ctx, ctrl, config)
}

// The overlay precedes the first profile rule (private networks direct).
// The pinned proxy probe and DNS interception are generator head rules.
// This library's untouched local DNS has no profile rules or remote DNS.
// The core preserves it, inserting only its non-matching mode marker.
func (s *trafficSession) prepare() *api.PrepareStartRequest {
	p := &api.PrepareStartRequest{Overlay: true, OverlayRouteIndex: trafficRouteIndex, OverlayDnsIndex: 0,
		OverlayTags: &api.OverlayTags{Direct: "direct", Proxy: "proxy", DnsLocal: "dns-local", DnsRemote: "dns-remote", DnsDirect: "dns-direct"}}
	if s.choice.Kind == routing.ChoiceAuto {
		p.AutoSelectorTag = "proxy"
	}
	return p
}

func (s *trafficSession) start(ctx context.Context, ctrl trafficRPC, config []byte) error {
	req := &gen.LoadConfigReq{CoreConfig: proto.String(string(config)), NeedXray: proto.Bool(false),
		NeedExtraProcess: proto.Bool(false), DisableStats: proto.Bool(false)}
	if ctx.Err() != nil || ctrl.request("CheckConfig", req, &gen.ErrorResp{}) != nil {
		return ErrProfileStart
	}
	if err := s.setMode(ctx, ctrl, s.mode); err != nil {
		return err
	}
	if ctx.Err() != nil || ctrl.request("CrownPrepareStart", prepareExperience(ctx, s.prepare(), config), &api.PrepareStartResponse{}) != nil ||
		ctx.Err() != nil || ctrl.request("Start", req, &gen.ErrorResp{}) != nil {
		return ErrProfileStart
	}
	// The child ends the session on Stop and failed Start. A failed
	// preparation/verification or cancelled RPC reaps this exact child.
	_, err := s.snapshot(ctx, ctrl)
	return err
}

func (s *trafficSession) setMode(ctx context.Context, ctrl trafficRPC, mode routing.Mode) error {
	// Send the choice before a session can take its first ticket. Starting
	// the session already requests a check of the current physical network.
	if !trafficOverlay(mode) || ctx.Err() != nil {
		return ErrProfileStart
	}
	s.revision++
	req := &api.SetTrafficModeRequest{Mode: string(mode), Revision: s.revision, WhitelistServerSelected: s.whitelistServer}
	if ctrl.request("CrownSetTrafficMode", req, &api.SetTrafficModeResponse{}) != nil || ctx.Err() != nil ||
		ctrl.request("CrownSetSession", &api.SetSessionRequest{Active: mode == routing.ModeAuto}, &api.SetSessionResponse{}) != nil {
		return ErrProfileStart
	}
	s.mode = mode
	return ctx.Err()
}

func (s *trafficSession) snapshot(ctx context.Context, ctrl trafficRPC) (trafficSnapshot, error) {
	var state api.AutoState
	var services api.RoutingState
	if ctx.Err() != nil || ctrl.request("CrownQueryAutoState", &api.QueryAutoStateRequest{}, &state) != nil ||
		state.Session != (s.mode == routing.ModeAuto) || state.WantedMode != overlay.ModeDefault && state.WantedMode != overlay.ModeWhitelist ||
		s.mode == routing.ModeSmart && (state.WhitelistRules || state.WantedMode != overlay.ModeDefault) ||
		ctx.Err() != nil || ctrl.request("CrownQueryRoutingState", &api.QueryRoutingStateRequest{}, &services) != nil || ctx.Err() != nil {
		return trafficSnapshot{}, ErrProfilePath
	}
	v := trafficSnapshot{session: s, mode: s.mode, unavailable: services.UnavailableServices}
	if s.mode == routing.ModeAuto {
		switch {
		case state.WhitelistRules || state.WantedMode == overlay.ModeWhitelist:
			v.finding = "whitelist"
		case !state.Checking && (state.Verdict == "normal" || state.Verdict == "no_internet"):
			v.finding = state.Verdict
		default:
			v.finding = "checking"
		}
	}
	return v, nil
}

func pollProfileTraffic(ctx context.Context, ctrl trafficRPC) (trafficSnapshot, error) {
	s, _ := ctx.Value(trafficKey{}).(*trafficSession)
	if s == nil {
		return trafficSnapshot{}, nil
	}
	select {
	case <-ctx.Done():
		return trafficSnapshot{}, ctx.Err()
	case change := <-s.changes:
		return s.switchMode(ctx, ctrl, change)
	default:
		return s.snapshot(ctx, ctrl)
	}
}
