package desktop

import (
	"context"
	"time"

	"ThroneCore/crown/repair"
	"ThroneCore/gen"
)

// Only streamMeasured may touch the session's sequential RPC connection.
// Each run lends it a one-use reply channel, never a URL, tag or config.
// Cancelling a check drops that reply without closing the live transport.
type repairProbe struct {
	ctx    context.Context
	result chan repair.StepResult
}

type repairSessionKey struct{}
type repairSession struct {
	url      string
	requests chan *repairProbe
}

func (w *profileWindow) repairSession(ctx context.Context) context.Context {
	w.probes = nil
	if w.source.library == nil {
		return ctx
	}
	options := w.source.library.options
	want := profileCheckURL
	if options.allowPlan != nil {
		want = relayHealthURL
	}
	if options.check.url != want {
		return ctx
	}
	w.probes = &repairSession{url: want, requests: make(chan *repairProbe)}
	return context.WithValue(ctx, repairSessionKey{}, w.probes)
}

func pendingRepairProbe(ctx context.Context, url string) *repairProbe {
	s, _ := ctx.Value(repairSessionKey{}).(*repairSession)
	if s == nil || url != s.url || ctx.Err() != nil {
		return nil
	}
	select {
	case req := <-s.requests:
		if req.ctx.Err() == nil {
			return req
		}
	default:
	}
	return nil
}

func (p *repairProbe) complete(reply *gen.TestResp, err error) {
	if p == nil || p.ctx.Err() != nil {
		return
	}
	// A single destination cannot establish that all servers are down.
	// Keep malformed responses, transport errors and inconclusive tests
	// distinct from the selected path failing to answer this one check.
	r := repair.NotChecked(repair.SkipError)
	if results := reply.GetResults(); err == nil && len(results) == 1 {
		test := results[0]
		if test.GetOutboundTag() == "proxy" && !test.GetInconclusive() {
			if test.GetError() != "" || test.GetLatencyMs() < 0 {
				r = repair.Failed()
			} else if test.LatencyMs != nil {
				r = repair.Ok()
				r.Values = map[string]int64{repair.ValueLatencyMs: int64(test.GetLatencyMs())}
			}
		}
	}
	p.result <- r
}

func (s *repairSession) check(ctx context.Context) repair.StepResult {
	if s == nil {
		return repair.NotChecked(repair.SkipNotApplicable)
	}
	op, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req := &repairProbe{ctx: op, result: make(chan repair.StepResult, 1)}
	select {
	case s.requests <- req:
		select {
		case result := <-req.result:
			if op.Err() == nil {
				return result
			}
		case <-op.Done():
		}
	case <-op.Done():
	}
	if op.Err() == context.Canceled {
		return repair.NotChecked(repair.SkipStopped)
	}
	return repair.NotChecked(repair.SkipTimedOut)
}
