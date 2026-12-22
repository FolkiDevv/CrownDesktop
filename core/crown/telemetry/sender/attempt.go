package sender

import (
	"context"
	"log"
	"slices"
	"strconv"
	"time"

	"ThroneCore/crown/telemetry"
)

// next is what the schedule does after an attempt.
type next int

const (
	// done: nothing to retry (sent, nothing to do, or waiting for Retry-After).
	done next = iota
	// retry: again with the ladder of pauses.
	retry
)

// report is what one attempt did, for the log and the tests.
type report struct {
	next    next
	outcome string
	path    string
	sync    int
	packets int
	events  int
	note    string
}

func (r report) String() string {
	nextName := "done"
	if r.next == retry {
		nextName = "retry"
	}
	return "next=" + nextName + " outcome=" + r.outcome + " route=" + r.path + " sync=" + strconv.Itoa(r.sync) +
		" packets=" + strconv.Itoa(r.packets) + " events=" + strconv.Itoa(r.events) + " " + r.note
}

// attempt runs one attempt now, after the one running ends, unless ctx ends first.
func (s *Sender) attempt(ctx context.Context, trigger string) report {
	select {
	case s.attempting <- struct{}{}:
	case <-ctx.Done():
		return report{next: done, note: "no slot: " + trigger}
	}
	defer func() { <-s.attempting }()
	started := s.now()
	r := (&attemptRun{s: s, ctx: ctx}).run()
	// A log bundle this attempt could have sent but did not reach (an early stop): «later» for its button.
	s.logs.AttemptEnded(started, s.now())
	s.changed()
	log.Printf("telemetry: attempt (%s): %s", trigger, r)
	return r
}

// attemptRun is one attempt: its route, once one answered, and what it did.
type attemptRun struct {
	s       *Sender
	ctx     context.Context
	routes  Routes
	paths   []Path
	current *route
	r       report
}

func idle(note string) report { return report{next: done, note: note} }

func (a *attemptRun) run() report {
	s := a.s
	if !s.t.Config().Configured() {
		return idle("no telemetry in this build")
	}
	now := s.now()
	enabled := s.t.Enabled()
	farewell := s.farewellPending()
	s.t.TrimAge()
	if farewell && s.farewellExpired(now) {
		s.endFarewell()
		return idle("farewell over 7 days: cleared")
	}
	if !enabled && !farewell {
		return idle("telemetry off")
	}
	if farewell && s.queueFarewell() {
		log.Println("telemetry: the farewell event was missing: queued now")
	}
	if s.mustWait(now) {
		return idle("waiting for Retry-After")
	}
	identities := s.t.Pairs()
	if len(identities) == 0 {
		if farewell {
			s.endFarewell()
			return idle("farewell without pairs: cleared")
		}
		return idle("no identity pair the contract takes")
	}
	a.routes = s.currentRoutes()
	a.paths = plan(a.routes)
	defer func() {
		if a.current != nil {
			a.current.close()
		}
	}()

	// Step 1: /v1/sync on the first path that gives an HTTP answer; that path serves the whole attempt.
	if enabled {
		if stop, r := a.sync(identities); stop {
			return r
		}
		// Step 2: the dropped counters as one queue_dropped event. The settings snapshot is the client's (#104): it
		// records a new one with CrownTelemetryRecord and it goes with the packets.
		s.queueDropped()
	}

	// Step 3: packets until the queue is empty.
	sent, refused := false, false
	limit := MaxPacketEvents
	// The packets of one event each that were blocked, with nothing delivered since.
	var suspects []*packet
	// The suspects after a delivery: each goes once more, as its 403 may have been a passing one.
	var again []*packet
	reject := func(p *packet) {
		// A refused queue_dropped gives its counts back: they go out again with the next one.
		counts := p.droppedIn()
		s.t.Reject(p.ids)
		if counts.Any() {
			s.t.AddDropped(counts)
		}
		refused = true
	}
	for a.r.packets < MaxPackets && len(suspects) < MaxSuspects {
		var pkt *packet
		repeated := len(again) > 0
		if repeated {
			pkt, again = again[0], again[1:]
		} else {
			var skip []string
			for _, p := range suspects {
				skip = append(skip, p.ids...)
			}
			events := s.t.Pending(limit, MaxPacketBytes, skip...)
			if len(events) == 0 {
				break
			}
			header := s.t.Header(events[0].VC)
			header.Route = a.paths[0].Wire()
			if a.current != nil {
				header.Route = a.current.path.Wire()
			}
			pkt = buildPacket(header, events)
			if pkt == nil {
				// One event over a packet alone can never go.
				s.t.Reject([]string{events[0].ID})
				continue
			}
		}
		if a.current != nil && a.current.path == PathDirect && !slices.Contains(plan(s.currentRoutes()), PathDirect) {
			// Another VPN took over (or Crown's went down) during the attempt: no more packets around it.
			log.Println("telemetry: the direct route is no longer allowed: the attempt stops")
			return a.failed(sent)
		}
		answer, err := a.post(func(path Path) request {
			return request{endpoint: "/v1/events", body: pkt.on(path.Wire()).gzip, gzipped: true, maxBody: MaxErrorBytes}
		})
		if err != nil {
			return a.failed(sent)
		}
		a.r.packets++
		reaction := eventsReaction(answer)
		switch reaction.kind {
		case delivered:
			s.t.Delete(pkt.ids)
			sent = true
			a.r.events += len(pkt.ids)
			if len(suspects) > 0 {
				again, suspects, limit = suspects, nil, MaxPacketEvents
			}
		case rejected:
			reject(pkt)
			log.Printf("telemetry: a packet of %d events refused: %d %s", len(pkt.ids), reaction.code, reaction.error)
		case wait:
			return a.waitFor(reaction.wait, sent, "events "+strconv.Itoa(reaction.code))
		case blocked:
			log.Printf("telemetry: a packet of %d events blocked before the backend: %d", len(pkt.ids), reaction.code)
			switch {
			case repeated:
				// Refused before and after a delivery: the proxy refuses this event itself, it would never go.
				reject(pkt)
			case len(pkt.ids) > 1:
				limit = len(pkt.ids) / 2
			default:
				suspects = append(suspects, pkt)
			}
		case keep:
			log.Printf("telemetry: a packet kept: %d %s", reaction.code, reaction.error)
			outcome := OutcomeUnreachable
			if reaction.code == 403 {
				// The backend itself answered (an error of the contract): a refusal, not a server out of reach.
				outcome = OutcomeRejected
			}
			a.r.next, a.r.outcome, a.r.note = retry, outcome, "events "+strconv.Itoa(reaction.code)
			return a.finish(outcome, sent)
		}
	}

	// Step 4: the pending log bundle, on the attempt's route (a farewell without events chooses it here).
	step := s.logs.Send(a.ctx, a.postLog, s.now)
	if step.Note != "" {
		log.Printf("telemetry: %s", step.Note)
	}
	more := s.t.Status().PendingEvents
	if farewell && more == 0 && !step.Waiting {
		s.endFarewell()
		a.r.next, a.r.outcome, a.r.note = done, OutcomeDelivered, "farewell done"
		return a.report()
	}
	outcome := OutcomeDelivered
	switch {
	case refused || len(suspects) > 0:
		outcome = OutcomeRejected
	case a.current == nil && step.Waiting:
		// Nothing answered this attempt (a farewell with only a waiting log bundle).
		outcome = OutcomeUnreachable
		if a.routes.NoNetwork {
			outcome = OutcomeNoNetwork
		}
	}
	a.r.next = done
	if more > 0 || step.Waiting {
		// Over MaxPackets with more waiting, or a log bundle kept (507, no answer): the next run goes on soon.
		a.r.next = retry
		a.r.note = "more waiting " + strconv.Itoa(more)
	}
	a.r.outcome = outcome
	return a.finish(outcome, sent)
}

// sync is step 1; stop ends the attempt with r.
func (a *attemptRun) sync(identities []telemetry.Identity) (bool, report) {
	s := a.s
	vc := telemetry.VersionCode(s.t.Device().AppVersion)
	lastN := s.remote.LastNFor(hwids(identities))
	answer, err := a.post(func(path Path) request {
		return request{endpoint: "/v1/sync", body: syncRequest(identities, vc, lastN, path.Wire()), gzipped: true, maxBody: MaxSyncBytes}
	})
	if err != nil {
		return true, a.failed(false)
	}
	a.r.sync = answer.Code
	reaction := syncReactionOf(answer)
	switch reaction.kind {
	case syncChanges:
		s.received(reaction.changes)
	case syncSkip:
		log.Printf("telemetry: sync answered %d %s: step skipped", reaction.code, reaction.error)
	case syncStop:
		return true, a.waitFor(reaction.wait, false, "sync "+strconv.Itoa(reaction.code))
	}
	return false, report{}
}

// post sends on the attempt's route, or, before one answered, on the first path of the plan that answers, which
// becomes the attempt's route.
func (a *attemptRun) post(build func(Path) request) (Answer, error) {
	if a.current != nil {
		return a.current.post(a.ctx, build(a.current.path))
	}
	for _, path := range a.paths {
		if err := a.ctx.Err(); err != nil {
			return Answer{}, err
		}
		// The routes of now: another VPN may have come up while the paths before this one failed.
		opened := open(path, a.s.currentRoutes(), a.s.base(), a.s.rootCAs, a.s.now)
		if opened == nil {
			continue
		}
		answer, err := opened.post(a.ctx, build(path))
		if err != nil {
			log.Printf("telemetry: a request via %s got no answer", path.Key())
			opened.close()
			continue
		}
		a.current = opened
		a.r.path = path.Key()
		return answer, nil
	}
	return Answer{}, errNoAnswer
}

// postLog is logs.PostFunc on the attempt's route.
func (a *attemptRun) postLog(ctx context.Context, headers map[string]string, body []byte) (int, []byte, error) {
	answer, err := a.post(func(Path) request {
		return request{endpoint: "/v1/logs", body: body, contentType: "application/zip", headers: headers,
			maxBody: MaxErrorBytes, timeout: LogTimeout}
	})
	if err != nil {
		return 0, nil, err
	}
	return answer.Code, answer.Body, nil
}

// failed: no whole answer on any path.
func (a *attemptRun) failed(delivered bool) report {
	outcome := OutcomeUnreachable
	if a.s.currentRoutes().NoNetwork {
		outcome = OutcomeNoNetwork
	}
	a.r.next, a.r.outcome, a.r.note = retry, outcome, "no answer"
	return a.finish(outcome, delivered)
}

// waitFor: 429 or 503. With Retry-After nothing goes before it, whatever the cause, and the schedule wakes then;
// without it, the normal pause.
func (a *attemptRun) waitFor(d time.Duration, delivered bool, note string) report {
	a.r.next = retry
	if d > 0 {
		a.s.access.Lock()
		a.s.st.NotBefore = a.s.now().Add(d).UnixMilli()
		a.s.access.Unlock()
		a.r.next = done
	}
	a.r.outcome, a.r.note = OutcomeWaiting, note+" wait "+d.String()
	return a.finish(OutcomeWaiting, delivered)
}

// finish records how the attempt ended: delivered, at least one packet went out.
func (a *attemptRun) finish(outcome string, delivered bool) report {
	s := a.s
	now := s.now().UnixMilli()
	s.access.Lock()
	s.st.LastAttemptT, s.st.LastOutcome = now, outcome
	if delivered || outcome == OutcomeDelivered {
		s.st.LastDeliveryT = now
	}
	if outcome != OutcomeDelivered {
		s.st.LastFailureT, s.st.LastFailureKind = now, outcome
	}
	s.access.Unlock()
	return a.report()
}

func (a *attemptRun) report() report {
	if a.current != nil {
		a.r.path = a.current.path.Key()
	}
	return a.r
}

// queueDropped: the dropped counters go out as one queue_dropped event; what it reports is taken off the counters only
// when it is queued. Drops its own insert causes stay counted for the next one.
func (s *Sender) queueDropped() {
	counts := s.t.Dropped()
	if !counts.Any() {
		return
	}
	queued, err := s.t.EmitID(telemetry.NewID(), typeQueueDropped, counts)
	if err == nil && queued {
		s.t.SubtractDropped(counts)
	}
}

func hwids(identities []telemetry.Identity) []string {
	out := make([]string, len(identities))
	for i, identity := range identities {
		out[i] = identity.HWID
	}
	return out
}
