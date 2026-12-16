package auto

import (
	"context"
	"strings"

	"ThroneCore/crown/netwatch"
	"ThroneCore/crown/overlay"
	"ThroneCore/crown/regime"
	"ThroneCore/crown/selector/crownauto"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/experimental/clashmode"
	"github.com/sagernet/sing/service"
)

// Core is the running core as the watcher uses it.
type Core interface {
	// Modes are the clash modes of its config: ModeWhitelist among them when it carries the overlay.
	Modes() []string
	// Mode is its clash mode now.
	Mode() string
	// SetMode switches it to mode and closes every connection, so the apps reconnect by the new rules (overlay.SetMode);
	// without a change nothing is closed.
	SetMode(mode string) (changed bool, err error)
	// Listen calls f with the events of its crown-auto-selectors until stop (crownauto.Listen).
	Listen(f func(crownauto.Event)) (stop func())
	// PreferWhitelists puts the servers for whitelists of the crown-auto-selector tag first, or back last
	// (crownauto.Outbound.PreferWhitelists); nothing for a tag of another outbound.
	PreferWhitelists(tag string, on bool)
}

// Running is the core that runs after Start.
type Running struct {
	Core Core
	// Mark is the TUN's output mark under auto_redirect on Linux, 0 for none: the probes need it to get past the TUN.
	Mark uint32
	// AutoTag and AutoWhitelistTag are the managed «Авто» and «Авто · белые списки» selectors, "" when the config has
	// none.
	AutoTag          string
	AutoWhitelistTag string
}

// BoxCore is the core whose box context is ctx.
func BoxCore(ctx context.Context) Core { return boxCore{ctx} }

type boxCore struct{ ctx context.Context }

func (c boxCore) manager() *clashmode.Manager {
	return service.PtrFromContext[clashmode.Manager](c.ctx)
}

func (c boxCore) Modes() []string {
	if manager := c.manager(); manager != nil {
		return manager.ModeList()
	}
	return nil
}

func (c boxCore) Mode() string {
	if manager := c.manager(); manager != nil {
		return manager.Mode()
	}
	return ""
}

func (c boxCore) SetMode(mode string) (bool, error) { return overlay.SetMode(c.ctx, mode) }

func (c boxCore) Listen(f func(crownauto.Event)) (stop func()) { return crownauto.Listen(c.ctx, f) }

func (c boxCore) PreferWhitelists(tag string, on bool) {
	outbounds := service.FromContext[adapter.OutboundManager](c.ctx)
	if outbounds == nil || tag == "" {
		return
	}
	if outbound, ok := outbounds.Outbound(tag); ok {
		if selector, ok := outbound.(interface{ PreferWhitelists(on bool) bool }); ok {
			selector.PreferWhitelists(on)
		}
	}
}

// Attach takes the core that started: it switches to the clash mode WantedMode asks for now (overlay.Sync), since the
// mode manager took the mode its cache file kept. Hints (from the events of its auto-selectors) and the TUN's mark
// come from it until Detach.
func (w *Watcher) Attach(r Running) {
	running := &r
	w.access.Lock()
	w.core = running
	w.selectors = map[string]*selectorState{}
	stopBefore := w.stopSelectors
	w.stopSelectors = nil
	w.access.Unlock()
	if stopBefore != nil {
		stopBefore()
	}
	stop := w.listenSelectors(running)
	w.access.Lock()
	if w.core == running {
		w.stopSelectors = stop
	} else {
		defer stop()
	}
	w.access.Unlock()
	w.log("core started (managed selectors %q, %q, mark %#x)", r.AutoTag, r.AutoWhitelistTag, r.Mark)
	w.sync("core started")
}

// Detach forgets the core: it stopped. It waits for a switch of the clash mode in flight, which closes the core's
// connections, so the caller must not hold a lock that the core needs to close them.
func (w *Watcher) Detach() {
	// After a switch in flight: none reaches the stopped core after Detach.
	w.syncAccess.Lock()
	defer w.syncAccess.Unlock()
	w.access.Lock()
	had := w.core != nil
	w.core, w.whitelistRules, w.selectors = nil, false, nil
	stop := w.stopSelectors
	w.stopSelectors = nil
	w.access.Unlock()
	if stop != nil {
		stop()
	}
	if had {
		w.log("core stopped")
	}
}

// WantedMode is the clash mode the state asks for: the whitelist rules while «Авто» found whitelists in the physical
// network now (a result of another network does not count, except during the hold after a change), the routing
// profile's own otherwise. A core being built takes it as overlay.Params.InitialMode.
func (w *Watcher) WantedMode() string {
	w.access.Lock()
	defer w.access.Unlock()
	return w.wantedLocked()
}

func (w *Watcher) wantedLocked() string {
	if w.mode == nil || *w.mode != regime.ModeAuto {
		// Asks netwatch nothing: outside «Авто» the network does not matter.
		return overlay.ModeDefault
	}
	// The network the session's results are taken for. Without a session there is none: netwatch is not asked (and
	// not started) for a state no check follows.
	held := w.session != nil && w.session.held != nil
	var network *netwatch.Handle
	if !held && w.session != nil && w.session.network != 0 {
		h := w.session.network
		network = &h
	}
	if regime.HoldWhitelistRules(w.record, held, network) {
		return overlay.ModeWhitelist
	}
	return overlay.ModeDefault
}

// sync makes the running core, if one runs, take the clash mode WantedMode asks for now. A core whose config does not
// carry the overlay routes by its profile and is left as it is.
func (w *Watcher) sync(reason string) {
	w.syncAccess.Lock()
	defer w.syncAccess.Unlock()
	w.access.Lock()
	running, target := w.core, w.wantedLocked()
	w.access.Unlock()
	if running == nil {
		return
	}
	carries := hasMode(running.Core.Modes(), overlay.ModeWhitelist)
	if !carries {
		target = overlay.ModeDefault
	} else {
		current := running.Core.Mode()
		changed, err := running.Core.SetMode(target)
		if err != nil {
			w.log("clash mode not set (%s): %v", reason, err)
			return
		}
		if changed {
			w.log("rules of «Авто» %s -> %s (%s)", current, target, reason)
		}
		// The whitelist rules go through «Авто» itself: its servers for whitelists go first while they run.
		running.Core.PreferWhitelists(running.AutoTag, target == overlay.ModeWhitelist)
	}
	w.access.Lock()
	if w.core == running {
		w.whitelistRules = target == overlay.ModeWhitelist
	}
	w.access.Unlock()
}

func hasMode(modes []string, mode string) bool {
	for _, it := range modes {
		if strings.EqualFold(it, mode) {
			return true
		}
	}
	return false
}
