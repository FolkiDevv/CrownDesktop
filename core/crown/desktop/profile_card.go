package desktop

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"strconv"
	"strings"

	"ThroneCore/crown/desktop/paritypages"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/subscription"
)

// A source card has its own handle so a whitelist-only subscription needs
// neither a representative server nor a name/position lookup.
func sourceCard(group int64) string {
	return serverID("subscription:"+strconv.FormatInt(group, 10), 0)
}

type cardChange struct {
	Action   string `json:"action"`
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Name     string `json:"name,omitempty"`
}

func (c *cardChange) decode(raw json.RawMessage) bool {
	var fields map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &fields) != nil || jsonv2.Unmarshal(raw, c, jsonv2.RejectUnknownMembers(true)) != nil {
		return false
	}
	n, err := strconv.ParseInt(c.Revision, 10, 64)
	if err != nil || n <= 0 || strconv.FormatInt(n, 10) != c.Revision || len(c.ID) != 16 || strings.Trim(c.ID, "0123456789abcdef") != "" {
		return false
	}
	switch c.Action {
	case "refresh_all", "cancel_all", "show", "refresh", "ping", "account", "support", "prepare", "connect", "remove", "undo":
		return len(fields) == 3
	case "rename":
		return len(fields) == 4 && cardName(c.Name)
	}
	return false
}

type cardClient struct {
	removal    cardRemoval
	session    int64
	builtinOwn int64
	links      map[int64]cardLinks
	ping       chan uint64
	requested  uint64
	linkFailed string
}

type cardView struct {
	Batch          *batchView `json:"batch,omitempty"`
	Prepare        bool       `json:"prepare,omitempty"`
	RemoveSelected bool       `json:"remove_selected,omitempty"`
	Connect        string     `json:"connect,omitempty"`
	Remove         bool       `json:"remove,omitempty"`
	Undo           string     `json:"undo,omitempty"`
	HasSources     bool       `json:"has_sources"`
	Personal       []string   `json:"personal,omitempty"`
	Revision       string     `json:"revision"`
	Browse         bool       `json:"browse"`
	Refresh        bool       `json:"refresh"`
	Edit           bool       `json:"edit"`
	Source         string     `json:"source,omitempty"`
	Label          string     `json:"label,omitempty"`
	Account        bool       `json:"account,omitempty"`
	Support        bool       `json:"support,omitempty"`
	LinkFailed     bool       `json:"link_failed,omitempty"`
	Current        string     `json:"current,omitempty"`
	Ping           string     `json:"ping,omitempty"`
	Millis         uint64     `json:"millis,omitempty"`
}

const maxPersonalHandles = 1024

func (w *profileWindow) cardView() *cardView {
	if !w.source.supportsSelectors() || w.list.generation <= 0 {
		return nil
	}
	b := &w.browser
	ready := w.state.Visible && w.pending == nil && w.choiceDone == nil && w.importDone == nil && w.repaired == nil && b.running == 0
	v := &cardView{Revision: strconv.FormatInt(w.list.generation+w.cards.session, 10), Browse: ready && !b.open && !b.unavailable, Edit: ready && !w.lockedRows()}
	v.Refresh = v.Browse && v.Edit
	v.Batch = w.batchView(v.Refresh)
	v.HasSources = len(b.items) > 0 || b.unavailable
	// A large subscription may share a whitelist with a few personal servers.
	// Keep the handle list bounded and never send a partial ownership map.
	if len(w.list.ids) <= maxPersonalHandles || len(w.list.rows) <= paritypages.MaxRows {
		for _, s := range w.list.view.Servers.Own {
			if s.Whitelist {
				if len(v.Personal) == maxPersonalHandles {
					v.Personal = nil
					break
				}
				v.Personal = append(v.Personal, serverID("profile:"+strconv.FormatInt(s.ID, 10), 0))
			}
		}
	}
	if o := b.offer; ready && b.open && o != nil && o.group > 0 && o.Action == w.sourceAction() {
		if b.disabled[o.group] {
			v.Label = w.list.archivedLabels[o.group]
		} else {
			// Unlike the section handle, a detail action expires on paging or close.
			v.Source = serverID("offer:"+strconv.FormatInt(o.ID, 10), 0)
			if name := w.list.groups[o.group]; cardName(name) {
				v.Label = name
			}
			links := w.cards.links[o.group]
			v.Account = links.account != ""
			v.Support = links.support != ""
			v.LinkFailed = w.cards.linkFailed == v.Source
		}
	}
	choice := w.list.view.Selection
	if v.Edit && !b.open {
		w.removalView(v)
		v.RemoveSelected = v.Remove && !w.startupState.Connect && w.startupDone == nil
		// The confirmation applies to the actual committed fixed choice. Never
		// offer a selector member, a restored fallback or a failed selection.
		v.Prepare = (w.state.Phase == "ready" || w.state.Phase == "failed") && w.state.Error != "restore_required" &&
			w.routeJob == nil && !w.startupPending && w.startupDone == nil
		if v.Prepare && w.list.port != 0 &&
			choice.Lost == "" && choice.Stored == choice.Effective && choice.Stored.Kind == routing.ChoiceServer {
			key := serverID("profile:"+strconv.FormatInt(choice.Stored.Server, 10), 0)
			if w.connectCard(key) {
				v.Connect = key
			}
		}
	}
	if ready && !b.open && w.state.Phase == "connected" && w.cancel != nil && w.cards.ping != nil &&
		choice.Lost == "" && choice.Stored == choice.Effective && choice.Stored.Kind == routing.ChoiceServer {
		id := choice.Stored.Server
		key := serverID("profile:"+strconv.FormatInt(id, 10), 0)
		if id > 0 && w.list.ids[key] == id {
			v.Current = key
			switch {
			case w.cards.requested != w.totals.cardPing:
				v.Ping = "checking"
			case w.cards.requested == 0:
				v.Ping = "ready"
			case w.totals.cardNoAnswer:
				v.Ping = "no_answer"
			case !w.totals.cardMeasured:
				v.Ping = "unknown"
			default:
				v.Ping = "measured"
				v.Millis = w.totals.cardMillis
			}
		}
	}
	return v
}

// A subscription grants only the two connection actions. Renaming and
// deletion still require personal ownership. Catalog IDs exclude managed
// selectors, archived profiles and records with no usable launch plan.
func (w *profileWindow) connectCard(key string) bool {
	if w.personalCard(key) {
		return true
	}
	id := w.list.ids[key]
	if id <= 0 || key != personalHandle(id) || w.browser.unavailable || w.browser.disabled == nil {
		return false
	}
	for _, s := range w.list.view.Servers.Subscriptions {
		if s.ID == id {
			return s.Group > 0 && !w.browser.disabled[s.Group] && s.Key != "" && s.Reason == ""
		}
	}
	return false
}

func (w *profileWindow) personalCard(key string) bool {
	id := w.list.ids[key]
	if id > 0 {
		for _, s := range w.list.view.Servers.Own {
			if s.ID == id {
				return true
			}
		}
	}
	return false
}

func (w *profileWindow) cardCommand(ctx context.Context, c cardChange) {
	v := w.cardView()
	if v == nil || c.Revision != v.Revision || c.ID == "" || ctx.Err() != nil {
		return
	}
	b := &w.browser
	switch c.Action {
	case "refresh_all", "cancel_all":
		w.batchCommand(ctx, c, v.Batch)
	case "prepare":
		// Selection only. A successful write can never start a connection.
		if v.Prepare && w.connectCard(c.ID) {
			w.handle(ctx, command{Action: "select", Server: c.ID})
		}
	case "connect":
		// A second explicit action, bound to this exact selected row and
		// revision, uses the same connector and policy gates as Home.
		if c.ID == v.Connect {
			w.handle(ctx, command{Action: "connect"})
		}
	case "remove", "undo":
		if v.Edit && !b.open && (c.Action == "remove" && v.Remove && w.personalCard(c.ID) ||
			c.Action == "undo" && c.ID == v.Undo) {
			w.removeCard(ctx, c)
		}
	case "show", "refresh":
		if !v.Browse || c.Action == "refresh" && !v.Refresh {
			return
		}
		for i, s := range b.items {
			if b.disabled[s.group] || sourceCard(s.group) != c.ID {
				continue
			}
			b.index, b.open, b.offer, b.outcome = i, true, nil, ""
			if offer := w.sourceView(); c.Action == "refresh" && offer != nil && offer.Action == "refresh" {
				w.browse(ctx, "refreshsource", offer.ID)
			}
			return
		}
	case "rename":
		if !v.Edit || !cardName(c.Name) {
			return
		}
		if c.ID == v.Source {
			w.saveCardName(ctx, sourceCard(b.offer.group), c.Name)
		} else if !b.open && w.personalCard(c.ID) {
			w.saveCardName(ctx, c.ID, c.Name)
		}
	case "ping":
		if c.ID == v.Current && v.Ping != "checking" {
			select {
			case w.cards.ping <- w.cards.requested + 1:
				w.cards.requested++
			default:
			}
		}
	case "account", "support":
		if c.ID != v.Source || w.source.library.options.allowPlan != nil {
			return
		}
		links := w.cards.links[b.offer.group]
		target := links.account
		if c.Action == "support" {
			target = links.support
		}
		w.cards.linkFailed = ""
		if target == "" || !openCardLink(target) {
			w.cards.linkFailed = c.ID
		}
	}
}

// Capture approved public pages only when replacing the committed provider
// cache. Neither this map nor raw provider metadata enters the renderer.
func (w *profileWindow) cardProviders(groups []subscription.Group) {
	w.cards.builtinOwn = 0
	for _, g := range groups {
		if g.Own && g.Name == subscription.OwnGroupName {
			w.cards.builtinOwn = g.ID
		}
	}
	w.cards.links = nil
	if !w.source.supportsSelectors() || w.source.library.options.allowPlan != nil {
		return
	}
	w.cards.links = make(map[int64]cardLinks)
	for _, g := range groups {
		if g.Own || w.browser.disabled[g.ID] || !w.source.library.options.AllowURL(g.URL) {
			continue
		}
		w.cards.links[g.ID] = cardLinks{publicPage(g.URL, g.Info.WebPageURL), publicPage(g.URL, g.Info.SupportURL)}
	}
}

func (w *profileWindow) ownGroup() bool {
	c := w.list.view.Selection.Stored
	if w.cards.builtinOwn == 0 || w.state.Group != subscription.OwnGroupName || c.Kind != routing.ChoiceServer {
		return false
	}
	for _, s := range w.list.view.Servers.Own {
		if s.ID == c.Server && s.Group == w.cards.builtinOwn {
			return true
		}
	}
	return false
}
