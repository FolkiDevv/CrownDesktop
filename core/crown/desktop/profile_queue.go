package desktop

import (
	"context"
	"strconv"

	"ThroneCore/crown/desktop/importplan"
	"ThroneCore/crown/subscription"
)

// Only the owner loop touches these values. The queue lives across window
// replacements, never across owner exits. Neither the queue nor any URL
// is part of a snapshot.
type profileInbox struct {
	welcome            welcomeOffer
	pendingUnavailable int
	queue              *subscription.Queue
	question           int64
	fetching           string
	rejected           string
}

// The normal state already includes the display host. Distinguish two
// questions about that same host without sending provider credentials or group names.
type inboxView struct {
	Welcome  *welcomeView `json:"welcome,omitempty"`
	Question int64        `json:"question"`
	Count    int          `json:"count"`
	Rejected string       `json:"rejected,omitempty"`
}

func (w *profileWindow) inboxView() *inboxView {
	n := 0
	if w.queue != nil {
		n = w.queue.Len()
	}
	if n == 0 && w.rejected == "" && w.welcome.view == nil {
		return nil
	}
	return &inboxView{Welcome: w.welcome.view, Question: w.question, Count: n, Rejected: w.rejected}
}

func (w *profileWindow) enqueue(raw string, source subscription.Source) {
	if w.source.library == nil {
		return
	}
	w.dismissWelcome()
	p := importplan.Classify(raw, source)
	switch {
	case p.Kind == subscription.PlanSubscription && sourceHost(p.Host) != "" && w.source.library.options.AllowURL(p.URL):
		if w.fetching != "" && subscription.Normalize(p.URL) == w.fetching {
			return
		}
	case p.Kind == subscription.PlanServers && (source == subscription.SourceText || source == subscription.SourceQR ||
		source == subscription.SourceFile || source == subscription.SourceDrop):
	default:
		if w.lockedRows() || w.choiceDone != nil {
			if w.rejected == "" {
				w.rejected = "invalid"
			}
		} else {
			w.idle()
			w.state.Phase, w.state.Error = "failed", "Не удалось проверить источник подписки."
			if p.Kind == subscription.PlanRoute {
				w.state.Error = ErrRouteRetired.Error()
			}
		}
		return
	}
	w.queuePlan(p)
}

func (w *profileWindow) queuePlan(p subscription.Plan) {
	if w.queue == nil {
		w.queue = new(subscription.Queue)
	}
	if _, err := w.queue.Push(p); err != nil {
		w.rejected = "full"
		return
	}
	w.presentNext()
}

// Selection, refresh and connection workers own their respective snapshots.
// The next prompt may appear only after the worker has relinquished them.
func (w *profileWindow) presentNext() {
	if w.queue == nil || w.lockedRows() || w.choiceDone != nil {
		return
	}
	item, ok := w.queue.Current()
	if !ok {
		return
	}
	w.question = item.ID
	w.pending = &item.Plan
	w.pendingUnavailable = 0
	// Preview supplies an ASCII hostname with no credentials. Keep its
	// domain suffix visible when the full name exceeds the label limit.
	host := item.Plan.Host
	if len(host) > maxNameSize {
		host = "…" + host[len(host)-(maxNameSize-len("…")):]
	}
	w.state.Pending = host
	if item.Plan.Kind == subscription.PlanServers {
		w.state.Pending = subscription.OwnGroupName
		w.pendingUnavailable = importplan.Unavailable(item.Plan)
		if w.pendingUnavailable > 0 {
			w.state.Pending += " · Только хранение, без подключения — " + strconv.Itoa(w.pendingUnavailable)
		}
	}
	w.state.Visible = true
}

func (w *profileWindow) answer(ctx context.Context, id int64, confirm bool) {
	// A plain answer cannot authorize a clipboard question.
	if w.welcome.question != 0 {
		return
	}
	// Resolve accepts any ID in the queue. Only the displayed head is eligible,
	// including for cancel. A late cancel must not stop a new download.
	if id <= 0 || id != w.question || w.pending == nil || w.importDone != nil || w.cancel != nil || w.choiceDone != nil || confirm && w.restoreRequired() {
		return
	}
	plan, ok := w.queue.Resolve(id)
	if !ok {
		return
	}
	w.question, w.pending, w.state.Pending, w.rejected = 0, nil, "", ""
	if confirm {
		if plan.Kind == subscription.PlanSubscription {
			w.fetching = subscription.Normalize(plan.URL)
		}
		w.beginImport(ctx, plan, 0)
	} else {
		w.presentNext()
	}
}
