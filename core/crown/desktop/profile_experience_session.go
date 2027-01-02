package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/selector/experience"
	"ThroneCore/gen"
	"google.golang.org/protobuf/proto"
)

const experienceInterval = 15 * time.Second

type experienceKey struct{}

// One connection worker owns this keeper, from verification until the
// last idle RPC before Stop. Neither network identity nor selector events
// are reconstructed here. netwatch and the core's selector own both.
type experienceSession struct {
	dir              string
	kept             *atomic.Bool
	choice           routing.Choice
	settings, config [sha256.Size]byte
	keeper           *routing.MemoryKeeper
	whitelist        bool
	next             time.Time
}

func (w *profileWindow) experienceSession(ctx context.Context) context.Context {
	v := w.experienceView()
	choice := w.list.view.Selection.Effective
	if v == nil || !v.Enabled || choice.Kind != routing.ChoiceAuto && choice.Kind != routing.ChoiceCountry {
		return ctx
	}
	s := &experienceSession{dir: w.source.systemDir, kept: w.list.kept, choice: choice, settings: w.list.settings}
	return context.WithValue(ctx, experienceKey{}, s)
}

func sessionExperience(ctx context.Context) *experienceSession {
	s, _ := ctx.Value(experienceKey{}).(*experienceSession)
	return s
}

// Called after SelectorRequest has re-read the full catalog, group routes,
// member identities, listener and choice in the owner's transaction. The
// stand requires a native crown-auto-selector, so it never takes this path.
func (c *ProfileConnector) bindExperience(ctx context.Context, v catalog.View, r *connection.Request, prefs []byte) error {
	s := sessionExperience(ctx)
	if s == nil {
		return nil
	}
	enabled, err := learningEnabled(prefs)
	if err != nil || !enabled || s.settings != sha256.Sum256(prefs) || s.choice != v.Selection.Effective ||
		c.allowPlan != nil || c.selectorURL != profileCheckURL || c.protected || r.KillSwitch ||
		r.Mode != connection.ModeProxyOnly && r.Mode != connection.ModeSystemProxy {
		return catalog.ErrChanged
	}
	sel, err := v.Selector()
	if err != nil || sel.ID != r.ProfileID {
		return catalog.ErrChanged
	}
	overlayAuto := s.choice.Kind == routing.ChoiceAuto && c.routes != nil && trafficOverlay(c.routes.Mode)
	config, err := experienceConfig(r.Config, sel.Spec.Members(), c.members, overlayAuto)
	if err != nil {
		return err
	}
	s.whitelist = s.choice.Kind == routing.ChoiceAuto && c.routes != nil && c.routes.Mode == routing.ModeWhitelist
	r.Config = config
	s.config = sha256.Sum256(config)
	return ctx.Err()
}

// api.Start.apply calls Learn only on selectors converted by crownauto.Convert.
// Adapt just the generated proxy header to the Qt input format. The core
// converts it back before launch. The private plan has no cache file
// from which the converted selector could restore a previous selection.
// Reject any option that would be lost in conversion, including a hop,
// a pinned selection or a non-standard probe. Never rewrite member JSON.
func experienceConfig(raw []byte, ids []int64, members map[string]string, overlayAuto bool) ([]byte, error) {
	var top map[string]json.RawMessage
	var experimental map[string]json.RawMessage
	var out []json.RawMessage
	var h struct {
		Type      string     `json:"type"`
		Tag       string     `json:"tag"`
		URL       string     `json:"url"`
		Strategy  string     `json:"strategy"`
		Outbounds []string   `json:"outbounds"`
		Tiers     [][]string `json:"tiers,omitempty"`
		Restore   *bool      `json:"restore_selected,omitempty"`
	}
	if jsonv2.Unmarshal(raw, &top) != nil || jsonv2.Unmarshal(top["experimental"], &experimental) != nil || experimental["cache_file"] != nil ||
		jsonv2.Unmarshal(top["outbounds"], &out) != nil || len(out) == 0 ||
		jsonv2.Unmarshal(out[0], &h, jsonv2.RejectUnknownMembers(true)) != nil ||
		h.Type != routing.SelectorType || h.Tag != "proxy" || h.URL != profileCheckURL || h.Restore == nil || *h.Restore ||
		len(ids) == 0 || len(ids) != len(members) || len(h.Outbounds) != len(ids) {
		return nil, catalog.ErrChanged
	}
	if h.Strategy == "priority" {
		// PreferWhitelists relies on the implicit final tier, exclusively
		// for Auto with a switchable traffic overlay. Preserve that suffix.
		if len(h.Tiers) == 0 || len(h.Tiers[0]) == 0 || len(h.Tiers[0]) >= len(h.Outbounds) ||
			!slices.Equal(h.Outbounds[:len(h.Tiers[0])], h.Tiers[0]) {
			return nil, catalog.ErrChanged
		}
		if len(h.Tiers) == 1 && !overlayAuto || len(h.Tiers) > 1 &&
			(len(h.Tiers) != 2 || !slices.Equal(h.Outbounds[len(h.Tiers[0]):], h.Tiers[1])) {
			return nil, catalog.ErrChanged
		}
	} else if h.Strategy != "latency" || len(h.Tiers) != 0 {
		return nil, catalog.ErrChanged
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		tag := "member-" + strconv.FormatInt(id, 10)
		if _, ok := members[tag]; !ok || id <= 0 || wanted[tag] {
			return nil, catalog.ErrChanged
		}
		wanted[tag] = true
	}
	for _, tag := range h.Outbounds {
		if !wanted[tag] {
			return nil, catalog.ErrChanged
		}
		delete(wanted, tag)
	}
	h.Type, h.Restore = "auto-selector", nil
	out[0], _ = json.Marshal(h)
	top["outbounds"], _ = json.Marshal(out)
	data, err := json.Marshal(top)
	if err != nil || len(data) > (4<<20)-64 {
		return nil, catalog.ErrUnsupported
	}
	return data, nil
}

// Use the same PrepareStart as the traffic overlay. Sending another would
// silently discard the previous preparation. Each retry has a fresh child.
func prepareExperience(ctx context.Context, p *api.PrepareStartRequest, config []byte) *api.PrepareStartRequest {
	s := sessionExperience(ctx)
	if s == nil {
		return p
	}
	s.keeper = nil
	if s.config != sha256.Sum256(config) || ctx.Err() != nil {
		return p
	}
	switch {
	case s.choice.Kind == routing.ChoiceCountry:
		p.CountrySelectorTags = []string{"proxy"}
	case s.whitelist:
		p.ManagedSelectorTags = []string{"proxy"}
		p.AutoWhitelistSelectorTag = "proxy"
	default:
		p.ManagedSelectorTags = []string{"proxy"}
		p.AutoSelectorTag = "proxy"
	}
	if _, _, safe := experiencePath(s.dir); !safe {
		return p
	}
	s.keeper = routing.NewMemoryKeeper(s.dir, true)
	_, data := s.keeper.ForStart()
	p.AutoLearning = true
	p.AutoMemory = privateExperience(data)
	s.next = time.Now().Add(experienceInterval)
	return p
}

// Import and re-export through the core's bounded digest-only schema.
// Corrupt copies and arbitrary extra fields must never reach RPCs or disk.
func privateExperience(raw []byte) []byte {
	if len(raw) == 0 {
		return nil
	}
	m := experience.New()
	now := time.Now()
	if m.Import(raw, now) != nil {
		return nil
	}
	data, _ := m.Export(now)
	return data
}

func loadExperience(ctx context.Context, ctrl *control, config []byte) error {
	s := sessionExperience(ctx)
	if s == nil {
		return ctrl.load(ctx, config)
	}
	if s.config != sha256.Sum256(config) {
		return catalog.ErrChanged
	}
	return startExperience(ctx, ctrl, config)
}

func startExperience(ctx context.Context, ctrl trafficRPC, config []byte) error {
	req := &gen.LoadConfigReq{CoreConfig: proto.String(string(config)), NeedXray: proto.Bool(false), NeedExtraProcess: proto.Bool(false), DisableStats: proto.Bool(false)}
	if ctx.Err() != nil || ctrl.request("CheckConfig", req, &gen.ErrorResp{}) != nil || ctx.Err() != nil ||
		ctrl.request("CrownPrepareStart", prepareExperience(ctx, &api.PrepareStartRequest{}, config), &api.PrepareStartResponse{}) != nil ||
		ctx.Err() != nil || ctrl.request("Start", req, &gen.ErrorResp{}) != nil {
		return ErrProfileStart
	}
	return ctx.Err()
}

func pollExperience(ctx context.Context, ctrl trafficRPC, now time.Time) error {
	s := sessionExperience(ctx)
	if s == nil || s.keeper == nil || now.Before(s.next) || ctx.Err() != nil {
		return nil
	}
	s.next = now.Add(experienceInterval)
	return s.keep(ctrl)
}

// Only at an idle cancellation point, before Disconnect, with no pending
// requests or close callbacks. control.request imposes its usual deadline.
func finishExperience(ctx context.Context, ctrl trafficRPC) {
	if s := sessionExperience(ctx); s != nil && s.keeper != nil {
		_ = s.keep(ctrl)
		s.keeper = nil
	}
}

func (s *experienceSession) keep(ctrl trafficRPC) error {
	var reply api.AutoMemory
	if ctrl.request("CrownQueryAutoMemory", &api.QueryAutoMemoryRequest{KnownRevision: s.keeper.Revision()}, &reply) != nil {
		return ErrProfilePath // the sequential channel may be out of sync
	}
	if reply.Revision <= s.keeper.Revision() || len(reply.Memory) == 0 {
		return nil
	}
	if _, _, safe := experiencePath(s.dir); safe {
		// A disk failure costs only the latest observations. Keep will
		// ask for the same revision again on the next scheduled tick.
		if written, _ := s.keeper.Keep(privateExperience(reply.Memory), reply.Revision); written {
			s.kept.Store(true)
		}
	}
	return nil
}
