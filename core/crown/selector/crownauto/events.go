package crownauto

import (
	"context"
	"slices"
	"sync"
	"time"

	"ThroneCore/crown/selector"

	"github.com/sagernet/sing/service"
)

// EventKind is what happened to a crown-auto-selector (ADR 0013, «Входы и выходы»).
type EventKind string

const (
	// EventSelected: the selection of Policy moved from From to Server, for Reason (selector.Reason). Tier and
	// FromTier are their tiers, numbered as the priorities of the status (Options.tiers): «выбор сменился», and
	// «уровень сменился» when they differ.
	EventSelected EventKind = "selected"
	// EventNoAnswer: no server of Policy answers (selector.NoAnswer).
	EventNoAnswer EventKind = "no_answer"
	// EventAnswersAgain: a server of Policy answers again after EventNoAnswer (selector.AnswersAgain).
	EventAnswersAgain EventKind = "answers_again"
	// EventTierAnswers: while a later tier goes first (PreferWhitelists), a server of Tier works again after none of
	// it did (selector.TierAnswers): in «Авто», the ordinary servers answer again.
	EventTierAnswers EventKind = "tier_answers"
	// EventTierSilent: while a later tier goes first, no server of Tier works any more after one did
	// (selector.TierSilent): in «Авто», the ordinary servers stopped answering again.
	EventTierSilent EventKind = "tier_silent"
	// EventChecked: a check of Server, a member of Policy, came back: OK with Latency, or not, with Error. Selected:
	// Server is the selection of Policy after the result.
	EventChecked EventKind = "checked"
)

// Event is one output of a crown-auto-selector for the Crown core: the «Авто» watcher and telemetry hear them
// instead of reading the status over and over.
type Event struct {
	Policy string
	Kind   EventKind
	// Pinned: the user pinned a server of Policy by hand; its connections go there, whatever the selection.
	Pinned bool

	Server   string
	From     string
	Reason   string
	Tier     int
	FromTier int
	// FromLatency, FromFailures and FromDialFail are the last latency, the failed checks and the failed dials of From
	// when the selection left it (EventSelected).
	FromLatency  time.Duration
	FromFailures int
	FromDialFail int

	OK       bool
	Latency  time.Duration
	Error    string
	Selected bool
}

// Listen calls f with every event of the crown-auto-selectors of the box whose context is ctx, in their order, until
// stop is called; a batch on its way when stop returns may still reach f. f hears first the state of every policy now
// (the selection, nobody answers, the tiers that answer while a later one goes first), then what happens. f runs on a
// goroutine of its own, one event at a time, and must not block for long; it may read the status. A box without a
// crown-auto-selector has no events: stop then does nothing.
func Listen(ctx context.Context, f func(Event)) (stop func()) {
	h := service.FromContext[*hub](ctx)
	if h == nil {
		return func() {}
	}
	return h.listen(f)
}

// events is the event queue of a hub: emit keeps the order the runners give, a goroutine of its own calls the
// listeners outside every lock of the runners.
type events struct {
	access    sync.Mutex
	listeners map[int]func(Event)
	next      int
	queue     []queued
	draining  bool
}

// queued is an event for every listener (to < 0) or for the listener to only.
type queued struct {
	ev Event
	to int
}

func (e *events) listen(f func(Event)) (id int, stop func()) {
	e.access.Lock()
	defer e.access.Unlock()
	if e.listeners == nil {
		e.listeners = map[int]func(Event){}
	}
	id = e.next
	e.next++
	e.listeners[id] = f
	return id, func() {
		e.access.Lock()
		delete(e.listeners, id)
		e.access.Unlock()
	}
}

// emit queues list for every listener; nothing is kept while nobody listens.
func (e *events) emit(list []Event) { e.emitTo(-1, list) }

// emitTo queues list for the listener to, or for every one when to < 0.
func (e *events) emitTo(to int, list []Event) {
	if len(list) == 0 {
		return
	}
	e.access.Lock()
	defer e.access.Unlock()
	if len(e.listeners) == 0 {
		return
	}
	for _, ev := range list {
		e.queue = append(e.queue, queued{ev, to})
	}
	if !e.draining {
		e.draining = true
		go e.drain()
	}
}

func (e *events) drain() {
	for {
		e.access.Lock()
		batch := e.queue
		e.queue = nil
		if len(batch) == 0 {
			e.draining = false
			e.access.Unlock()
			return
		}
		ids := make([]int, 0, len(e.listeners))
		listeners := make(map[int]func(Event), len(e.listeners))
		for id := 0; id < e.next; id++ {
			if f, ok := e.listeners[id]; ok {
				ids = append(ids, id)
				listeners[id] = f
			}
		}
		e.access.Unlock()
		for _, q := range batch {
			for _, id := range ids {
				if q.to < 0 || q.to == id {
					listeners[id](q.ev)
				}
			}
		}
	}
}

// notifyKinds are the events of the model's Notify; TierChanged goes with EventSelected.
var notifyKinds = map[selector.NotifyKind]EventKind{
	selector.NoAnswer:     EventNoAnswer,
	selector.AnswersAgain: EventAnswersAgain,
	selector.TierAnswers:  EventTierAnswers,
	selector.TierSilent:   EventTierSilent,
}

// stateLocked is the state of the policies of r as events, under runner.access: the selection (From empty), nobody
// answers, and the tiers that answer while a later one goes first. It is the state, not the transitions that led to
// it, and a listener may hear an event live and again in it. Nothing before the machine runs: its first events come
// then.
func (r *runner) stateLocked() []Event {
	if r.machine == nil {
		return nil
	}
	snap := r.machine.Snapshot()
	var list []Event
	for _, o := range r.outbounds {
		for _, p := range snap.Policies {
			if p.Tag != o.Tag() {
				continue
			}
			pinned := o.pinned != ""
			if p.Selected != "" {
				list = append(list, Event{Policy: p.Tag, Kind: EventSelected, Pinned: pinned, Server: p.Selected,
					Tier: o.priority[p.Selected]})
			}
			if p.Silent {
				list = append(list, Event{Policy: p.Tag, Kind: EventNoAnswer, Pinned: pinned})
			}
			for _, tier := range p.Answering {
				list = append(list, Event{Policy: p.Tag, Kind: EventTierAnswers, Pinned: pinned, Tier: tier})
			}
		}
	}
	return list
}

// selectedEvent is the EventSelected of a, a Select of o, under runner.access.
func (r *runner) selectedEvent(o *Outbound, a selector.Select) Event {
	ev := Event{
		Policy: o.Tag(), Kind: EventSelected, Pinned: o.pinned != "",
		Server: a.Server, From: a.From, Reason: string(a.Reason), Tier: o.priority[a.Server], FromTier: o.priority[a.From],
	}
	if status, ok := r.machine.Snapshot().Server(a.From); ok {
		ev.FromLatency = status.Latency
	}
	if stats := r.stats[a.From]; stats != nil {
		ev.FromFailures, ev.FromDialFail = stats.failures, stats.dialFail
	}
	return ev
}

// checkedLocked tells every policy with server among its members that a check of it came back, under runner.access.
func (r *runner) checkedLocked(server string, latency time.Duration, err error) {
	for _, o := range r.outbounds {
		if !slices.Contains(o.options.Outbounds, server) {
			continue
		}
		ev := Event{
			Policy: o.Tag(), Kind: EventChecked, Pinned: o.pinned != "", Server: server, OK: err == nil,
			Selected: r.machine != nil && r.machine.Selected(o.Tag()) == server, Tier: o.priority[server],
		}
		if err == nil {
			ev.Latency = latency
		} else {
			ev.Error = err.Error()
		}
		r.pending = append(r.pending, ev)
	}
	r.flushEventsLocked()
}

// flushEventsLocked hands the pending events to the hub, in their order, under runner.access.
func (r *runner) flushEventsLocked() {
	if r.hub != nil {
		r.hub.events.emit(r.pending)
	}
	r.pending = nil
}

// prefer puts tier first in the policy of o, now or, before the machine runs, when it starts.
func (r *runner) prefer(o *Outbound, tier int) {
	r.access.Lock()
	if o.preferred == tier {
		r.access.Unlock()
		return
	}
	o.preferred = tier
	var after []func()
	if r.machine != nil && r.running {
		after = r.handleLocked(selector.PreferTier{Policy: o.Tag(), Tier: tier})
	}
	// The stand's measurements and the live checks read the switch in the log.
	after = append(after, func() { o.logger.Info("crown-auto-selector: tier ", tier, " goes first") })
	r.access.Unlock()
	for _, f := range after {
		f()
	}
}
