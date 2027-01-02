package desktop

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
	services "ThroneCore/crown/routing"
)

const routePageSize = 8

type routeView struct {
	Saved       *savedView         `json:"saved,omitempty"`
	Finding     string             `json:"finding,omitempty"`
	Mode        routing.Mode       `json:"mode"`
	Modes       []routing.Mode     `json:"modes"`
	Editable    bool               `json:"editable"`
	Reconnect   bool               `json:"reconnect"`
	Revision    string             `json:"revision"`
	Overrides   bool               `json:"overrides"`
	Group       bool               `json:"group"`
	DNS         bool               `json:"dns"`
	Services    []routeServiceView `json:"services"`
	Rules       []routeRuleView    `json:"rules"`
	Offset      int                `json:"offset"`
	Total       int                `json:"total"`
	VPNCount    int                `json:"vpn_count"`
	DirectCount int                `json:"direct_count"`
	Error       string             `json:"error"`
}

type routeServiceView struct {
	ID        string             `json:"id"`
	Title     string             `json:"title"`
	Direction services.Direction `json:"direction"`
	Available bool               `json:"available"`
}

type routeRuleView struct {
	ID        int                `json:"id"`
	Kind      routing.OwnKind    `json:"kind"`
	Title     string             `json:"title"`
	Direction services.Direction `json:"direction"`
}

type routeClient struct {
	savedBlocked *routeSettings
	traffic      *trafficSession
	routeOffset  int
	routeEpoch   uint64
	routeError   string
	routeJob     *routeEdit
}

type routeEdit struct {
	owner                    *routeSettings
	key                      string
	live                     *trafficSession
	saved                    profileList
	next                     routePolicy
	offset                   int
	dry, reconnect, stopping bool
}

func (w *profileWindow) routePages(pages *pagesView) {
	r := w.list.routes
	if r == nil {
		return
	}
	if !r.plain() {
		pages.Route = "unavailable"
	}
	live := w.cancel != nil && w.state.Phase == "connected"
	supported := !r.vm && !r.group && !r.dns && r.Mode != routing.ModeCustom && !w.list.protection.custom() &&
		w.source.supportsSelectors() && w.source.library.options.allowPlan == nil
	status := trafficSnapshot{}
	if live && trafficOverlay(r.Mode) && w.traffic != nil {
		status = w.totals.traffic
		if status.session != w.traffic || status.mode != r.Mode {
			status = trafficSnapshot{}
			if r.Mode == routing.ModeAuto {
				status.finding = "checking"
			}
		}
	}
	editable := supported && w.state.Visible && w.source.supportsSelectors() && w.list.port > 0 &&
		w.choiceDone == nil && w.routeJob == nil && w.repaired == nil && w.pending == nil && w.importDone == nil &&
		(w.cancel == nil || live) && w.state.Error != "restore_required"
	v := &routeView{Mode: r.Mode, Editable: editable, Reconnect: live, Group: r.group, DNS: r.dns,
		Revision: strconv.FormatInt(w.list.generation, 10) + "-" + strconv.FormatUint(w.routeEpoch, 10),
		Finding:  status.finding, Overrides: supported && routing.OverridesApply(r.Mode, status.finding == "whitelist"), Error: w.routeError,
		Modes: []routing.Mode{}, Services: []routeServiceView{}, Rules: []routeRuleView{}, Total: len(r.Own)}
	if r.saved != nil || r.Mode == routing.ModeCustom {
		v.Total = 0
		v.Saved = w.savedView()
		if raw, err := json.Marshal(v); err != nil || len(raw) > 6<<10 {
			v.Saved = &savedView{Reason: "unsupported", Items: []savedItemView{}}
		}
		pages.Routing = v
		return
	}
	if supported {
		v.Modes = []routing.Mode{routeProxy, routing.ModeAuto, routing.ModeSmart, routing.ModeWhitelist}
	} else if r.plain() {
		v.Modes = []routing.Mode{routeProxy}
	}
	for _, s := range services.Bundled().ForOS(runtime.GOOS).Services {
		d := s.Default
		if choice, ok := r.Choices[s.ID]; ok {
			d = choice
		}
		v.Services = append(v.Services, routeServiceView{ID: s.ID, Title: s.Title, Direction: d, Available: supported && !slices.Contains(status.unavailable, s.ID)})
	}
	v.Offset = min(w.routeOffset, max(0, v.Total-1)/routePageSize*routePageSize)
	for i, rule := range r.Own {
		if rule.Direction == services.Direct {
			v.DirectCount++
		} else {
			v.VPNCount++
		}
		if i < v.Offset || i >= v.Offset+routePageSize {
			continue
		}
		title := rule.Value
		if rule.Kind == routing.OwnProgram {
			title = displayName(filepath.Base(title))
		}
		v.Rules = append(v.Rules, routeRuleView{ID: i + 1, Kind: rule.Kind, Title: title, Direction: rule.Direction})
	}
	// A future service catalog may exceed the frame budget. Omit the
	// optional editor wholesale rather than publish a partial set of rules.
	if encoded, err := json.Marshal(v); err == nil && len(encoded) <= 6<<10 {
		pages.Routing = v
	}
}

type routeCommand struct {
	Saved     string       `json:"saved"`
	Revision  string       `json:"revision"`
	Reconnect *bool        `json:"reconnect"`
	Mode      routing.Mode `json:"mode"`
	Offset    *int         `json:"offset"`
	Service   *struct {
		ID        string             `json:"id"`
		Direction services.Direction `json:"direction"`
	} `json:"service"`
	Add    *routing.OwnRule `json:"add"`
	Change *struct {
		ID        int                `json:"id"`
		Direction services.Direction `json:"direction"`
	} `json:"change"`
	Remove int `json:"remove"`
}

func (w *profileWindow) routeCommand(ctx context.Context, raw json.RawMessage) {
	if !w.state.Visible || !w.source.supportsSelectors() || w.routeJob != nil || ctx.Err() != nil {
		return
	}
	var pages pagesView
	w.routePages(&pages)
	v := pages.Routing
	var cmd routeCommand
	var fields map[string]json.RawMessage
	if len(raw) >= jsonLimit || jsonv2.Unmarshal(raw, &fields) != nil || len(fields) != 3 ||
		jsonv2.Unmarshal(raw, &cmd, jsonv2.RejectUnknownMembers(true)) != nil || cmd.Reconnect == nil {
		w.routeError = "invalid"
		return
	}
	if v == nil || cmd.Revision != v.Revision || *cmd.Reconnect != v.Reconnect {
		w.routeError = "changed"
		return
	}
	w.routeError = ""
	if _, selecting := fields["saved"]; selecting {
		if !v.Saved.offered(cmd.Saved) || *cmd.Reconnect {
			w.routeError = "unsupported"
			return
		}
		w.routeJob = &routeEdit{key: cmd.Saved, owner: w.list.routes}
		w.startRouteWrite(ctx)
		return
	}
	if cmd.Offset != nil {
		n := *cmd.Offset
		if n < 0 || n >= v.Total || n%routePageSize != 0 {
			w.routeError = "invalid"
			return
		}
		w.routeOffset = n
		return
	}
	if !v.Editable || cmd.Mode == "" && !v.Overrides {
		w.routeError = "unsupported"
		return
	}
	next := w.list.routes.routePolicy
	next.Own = slices.Clone(next.Own)
	next.Choices = maps.Clone(next.Choices)
	offset := v.Offset
	switch {
	case cmd.Mode != "":
		if !slices.Contains(v.Modes, cmd.Mode) {
			w.routeError = "unsupported"
			return
		}
		next.Mode = cmd.Mode
		next.Detect = next.Mode == routing.ModeAuto
	case cmd.Service != nil:
		s := cmd.Service
		if !routeDirection(s.Direction) || !routeService(s.ID) {
			w.routeError = "invalid"
			return
		}
		for _, row := range v.Services {
			if row.ID == s.ID && !row.Available {
				w.routeError = "unsupported"
				return
			}
			if row.ID == s.ID && row.Direction == s.Direction {
				return
			}
		}
		if next.Choices == nil {
			next.Choices = make(map[string]services.Direction)
		}
		next.Choices[s.ID] = s.Direction
	case cmd.Add != nil:
		r := *cmd.Add
		r.Value = routeValue(r.Kind, r.Value)
		if r.Value == "" || !routeDirection(r.Direction) {
			w.routeError = "invalid"
			return
		}
		i := slices.IndexFunc(next.Own, func(old routing.OwnRule) bool { return old.Kind == r.Kind && old.Value == r.Value })
		if i < 0 {
			if len(next.Own) >= routing.MaxOwnRules {
				w.routeError = "invalid"
				return
			}
			i = len(next.Own)
			next.Own = append(next.Own, r)
		} else {
			next.Own[i] = r
		}
		offset = i / routePageSize * routePageSize
	default:
		id := cmd.Remove
		if cmd.Change != nil {
			id = cmd.Change.ID
		}
		if id <= v.Offset || id > v.Offset+len(v.Rules) {
			w.routeError = "invalid"
			return
		}
		if cmd.Change != nil {
			if !routeDirection(cmd.Change.Direction) {
				w.routeError = "invalid"
				return
			}
			next.Own[id-1].Direction = cmd.Change.Direction
		} else {
			next.Own = slices.Delete(next.Own, id-1, id)
		}
	}
	if next.same(w.list.routes.routePolicy) {
		return
	}
	w.routeJob = &routeEdit{next: next, offset: offset, dry: v.Reconnect, reconnect: v.Reconnect}
	if v.Reconnect && trafficOverlay(cmd.Mode) && trafficOverlay(v.Mode) {
		if w.traffic == nil {
			w.routeJob = nil
			w.routeError = "changed"
			return
		}
		w.routeJob.live = w.traffic
	}
	w.startRouteWrite(ctx)
}

func (w *profileWindow) startRouteWrite(ctx context.Context) {
	op, cancel := context.WithCancel(ctx)
	done := make(chan choiceResult, 1)
	w.choiceDone, w.cancelChoice = done, cancel
	src, prior, job := w.source, w.list, w.routeJob
	go func() {
		if job.key != "" {
			list, err := src.selectSaved(op, prior, job.key)
			// selectSaved has already released its pinned connection. Never issue
			// a second write. Re-read the catalog, DNS, protection and verified plan.
			if _, ok := err.(savedRollback); ok && op.Err() == nil {
				if fresh, e := src.load(op, nil); e == nil && op.Err() == nil {
					list = fresh
				}
			}
			done <- choiceResult{list: list, err: err}
			return
		}
		list, err := src.writeRoute(op, prior, job.next, job.dry && job.live == nil, job.live)
		if job.live != nil {
			job.saved = list
		}
		done <- choiceResult{list: list, err: err}
	}()
}

func routeFailure(err error) string {
	switch {
	case errors.Is(err, catalog.ErrChanged):
		return "changed"
	case errors.Is(err, catalog.ErrUnsupported):
		return "unsupported"
	default:
		return "save"
	}
}

// A dry run never publishes a different list or moves the window to idle.
// It also cannot stop a later connection if this one died during preflight.
func (w *profileWindow) routePreflight(ctx context.Context, err error) bool {
	job := w.routeJob
	if job == nil || !job.dry {
		return false
	}
	w.cancelChoice()
	w.choiceDone, w.cancelChoice = nil, nil
	if job.live != nil {
		w.routeJob = nil
		if err != nil {
			w.routeError = routeFailure(err)
		} else {
			// The completion channel synchronizes the worker's saved list.
			// Keep the current phase and counters, even after a racing stop.
			w.list = job.saved
			w.routeOffset = job.offset
		}
		return true
	}
	if err != nil || !job.reconnect || ctx.Err() != nil || w.cancel == nil || w.state.Phase != "connected" {
		w.routeJob = nil
		if err != nil {
			w.routeError = routeFailure(err)
		}
		return true
	}
	job.dry, job.stopping = false, true
	w.state.Phase, w.state.Error = "stopping", ""
	w.cancel()
	return true
}

func (w *profileWindow) routeCancelled() {
	if job := w.routeJob; job != nil {
		job.reconnect = false
		if job.live != nil && w.cancelChoice != nil {
			w.cancelChoice()
		}
	}
}

func (w *profileWindow) routeStopped(ctx context.Context) {
	w.traffic = nil
	w.routeEpoch++
	job := w.routeJob
	if job == nil {
		return
	}
	if job.dry {
		job.reconnect = false
		return
	}
	if !job.stopping || !job.reconnect || ctx.Err() != nil || w.state.Phase != "ready" || w.choiceDone != nil {
		w.routeJob = nil
		return
	}
	job.stopping = false
	w.startRouteWrite(ctx)
}

func (w *profileWindow) routeSaved(ctx context.Context, err error) {
	job := w.routeJob
	if job == nil {
		return
	}
	w.routeJob = nil
	if err != nil {
		w.routeError = routeFailure(err)
		return
	}
	w.routeError = ""
	w.routeOffset = job.offset
	if job.reconnect && ctx.Err() == nil && w.state.Phase == "ready" && !w.lockedRows() && w.choiceDone == nil {
		w.handle(ctx, command{Action: "connect"})
	}
}
