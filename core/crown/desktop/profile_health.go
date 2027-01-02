package desktop

import (
	"context"
	"time"

	"ThroneCore/gen"
	"google.golang.org/protobuf/proto"
)

const profileCheckURL = "https://www.gstatic.com/generate_204"

type profileCheck struct {
	url         string
	idle, retry time.Duration
}

type profileHealth struct {
	profileCheck
	next   time.Time
	misses int
}

const missedChecks = 3

// A response through the outbound or actual downstream traffic is evidence
// of reachability. Upload alone can continue during a black hole.
// One destination cannot prove an outage. Keep the listener, counters and
// disconnect action alive even while displaying the warning.
func (h *profileHealth) observed(now time.Time, received bool) bool {
	if h.url == "" {
		return false
	}
	if received || h.next.IsZero() {
		h.next, h.misses = now.Add(h.idle), 0
	}
	return !now.Before(h.next)
}

func (h *profileHealth) result(now time.Time, reply *gen.TestResp) {
	r := reply.GetResults()
	if len(r) == 1 && r[0].GetOutboundTag() == "proxy" && r[0].LatencyMs != nil &&
		r[0].GetLatencyMs() >= 0 && !r[0].GetInconclusive() && r[0].GetError() == "" {
		h.next, h.misses = now.Add(h.idle), 0
		return
	}
	h.misses = min(h.misses+1, missedChecks)
	h.next = now.Add(h.retry)
}

// TestCurrent dials launchplan's selected outbound on the live box. It
// bypasses inbound accounting, has no direct fallback and doesn't follow
// redirects. Only initial verification checks the exact end-to-end response.
func (h *profileHealth) request() *gen.TestReq {
	return &gen.TestReq{
		TestCurrent: proto.Bool(true), OutboundTags: []string{"proxy"},
		Url: proto.String(h.url), MaxConcurrency: proto.Int32(1), TestTimeoutMs: proto.Int32(2000),
	}
}

type profileSample struct {
	traffic                       trafficSnapshot
	cardPing, cardMillis          uint64
	cardMeasured, cardNoAnswer    bool
	protectionError               string
	downloaded, uploaded, latency uint64
	member                        string
	memberID                      int64
	seconds, rx, tx               uint64
	unconfirmed                   bool
}

func profileBytes(values map[string]int64) uint64 {
	var bytes uint64
	for _, n := range values {
		if n > 0 {
			bytes += uint64(n)
		}
	}
	return bytes
}

func profileRate(values map[string]int64, elapsed time.Duration) uint64 {
	if elapsed <= 0 {
		return 0
	}
	return uint64(float64(profileBytes(values)) / elapsed.Seconds())
}

// The same goroutine issues all RPCs on this channel. Cancellation during a
// slow Test/QueryStats retires the channel before Stop can read a late reply.
// Stop always reaps this generation's child, including on a closed channel.
func (s *proxySession) streamProfile(ctx context.Context, check profileCheck, updates chan<- profileSample) error {
	return s.streamSelection(ctx, check, updates, nil)
}

func (s *proxySession) streamSelection(ctx context.Context, check profileCheck, updates chan<- profileSample, members map[string]string) error {
	return s.streamMeasured(ctx, check, updates, members, 0)
}

func (s *proxySession) streamMeasured(ctx context.Context, check profileCheck, updates chan<- profileSample, members map[string]string, latency uint64) error {
	h := profileHealth{profileCheck: check}
	start := time.Now()
	h.observed(start, false)
	previous := start
	value := profileSample{latency: latency}
	firstMember := len(members) > 0
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case updates <- value:
		case <-ctx.Done():
			finishExperience(ctx, s.control)
			return ctx.Err()
		case <-s.done:
			return ErrProfilePath
		}
		// The data path and OS settings have already been verified. Make
		// that state available before asking the child for the display
		// name. A slow status reply must not delay the connected state.
		if firstMember {
			firstMember = false
			stop := context.AfterFunc(ctx, func() { _ = s.conn.Close() })
			member, id, err := s.selectedMember(members)
			if !stop() || ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				_ = s.conn.Close()
				return ErrProfilePath
			}
			if member != "" {
				value.member, value.memberID = member, id
				value.seconds = uint64(time.Since(start) / time.Second)
				continue
			}
		}
		select {
		case <-ctx.Done():
			finishExperience(ctx, s.control)
			return ctx.Err()
		case <-s.done:
			return ErrProfilePath
		case <-tick.C:
		}
		var stats gen.QueryStatsResp
		stop := context.AfterFunc(ctx, func() { _ = s.conn.Close() })
		err := s.request("QueryStats", &gen.EmptyReq{}, &stats)
		if err == nil && ctx.Err() == nil && len(members) > 0 {
			value.member, value.memberID, err = s.selectedMember(members)
		}
		if err == nil && ctx.Err() == nil {
			value.traffic, err = pollProfileTraffic(ctx, s.control)
		}
		if err == nil && ctx.Err() == nil {
			err = pollExperience(ctx, s.control, time.Now())
		}
		now := time.Now()
		elapsed := now.Sub(previous)
		previous = now
		value.seconds = uint64(now.Sub(start) / time.Second)
		// QueryStats consumes the counters. Accumulate the raw byte deltas,
		// independently of rate rounding or time spent waiting for IPC.
		value.downloaded += profileBytes(stats.GetDowns())
		value.uploaded += profileBytes(stats.GetUps())
		value.rx, value.tx = profileRate(stats.GetDowns(), elapsed), profileRate(stats.GetUps(), elapsed)
		// Schedule on the same one-second grid as the counters. Measuring
		// from a completed RPC would add an extra tick on every retry.
		slot := start.Add(time.Duration(value.seconds) * time.Second)
		scheduled := h.observed(slot, stats.GetDowns()["proxy"] > 0)
		ping := cardPingRequested(ctx, h.url)
		req := pendingRepairProbe(ctx, h.url)
		if err == nil && ctx.Err() == nil && h.url != "" && (scheduled || ping != 0 || req != nil) {
			var reply gen.TestResp
			err = s.request("Test", h.request(), &reply)
			req.complete(&reply, err)
			// An explicit check does not advance the automatic outage counter.
			measured := h
			measured.result(slot, &reply)
			if scheduled {
				h = measured
			}
			if ping != 0 {
				value.cardPing, value.cardMillis, value.cardMeasured = ping, 0, err == nil && measured.misses == 0
				results := reply.GetResults()
				value.cardNoAnswer = err == nil && len(results) == 1 && results[0].GetOutboundTag() == "proxy" &&
					!results[0].GetInconclusive() && results[0].GetError() != ""
				if value.cardMeasured {
					value.cardMillis = uint64(reply.GetResults()[0].GetLatencyMs())
				}
			}
			if scheduled || ping != 0 {
				value.latency = 0
				if measured.misses == 0 {
					value.latency = uint64(max(1, reply.GetResults()[0].GetLatencyMs()))
				}
			}
		}
		if !stop() || ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			_ = s.conn.Close()
			return ErrProfilePath
		}
		value.unconfirmed = h.misses == missedChecks
	}
}
