package desktop

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"maps"
	"net"
	"net/url"

	"ThroneCore/crown/subscription"
)

// Only the isolated owner supplies the dial function. It never becomes a
// library option and cannot authorize a manual, automatic or batch refresh.
type standRefresh struct {
	request    *standRequest
	dial       func(context.Context, string, string) (net.Conn, error)
	generation int64
	records    [sha256.Size]byte // worker publishes the committed digest with importResult
}

func (w *profileWindow) startStandRefresh(ctx context.Context, r *standRequest) {
	op, cancel := context.WithCancel(r.ctx)
	stopOwner := context.AfterFunc(ctx, cancel)
	stopConsent := context.AfterFunc(r.binding.consent, cancel)
	stopPipe := context.AfterFunc(r.binding.pipe.ctx, cancel)
	w.importCancel = func() {
		cancel()
		stopOwner()
		stopConsent()
		stopPipe()
	}
	// Use the ordinary import worker lock without consuming a confirmation
	// or displaying a manual refresh. Cancellation and shutdown use that lock.
	u := &standRefresh{request: r, dial: w.stand.refreshDial, generation: w.list.generation}
	run := requestRun{origin: remoteRefresh, roster: w.batch.roster, refresh: u}
	w.launchImport(op, subscription.Plan{}, r.binding.group, nil, run)
}

func (u *standRefresh) current() bool {
	r := u.request
	a := r.binding
	return r.ctx.Err() == nil && a.pipe.ctx.Err() == nil && a.consent.Err() == nil && a.client.RemoteConsent() == a.consent
}

func (u *standRefresh) permits(ctx context.Context, src ProfileSource, id int64, g *subscription.Group) bool {
	r := u.request
	l := src.library
	return ctx.Err() == nil && r != nil && r.update && !r.reconnect && r.edit == nil && r.binding != nil &&
		r.binding.canUpdate && u.dial != nil && src.supportsSelectors() && l.options.allowPlan != nil && l.peer == nil && l.identity == nil &&
		l.options.Fetcher.Proxy == nil && !l.options.Fetcher.RequireProxy && l.options.AllowURL != nil &&
		id > 0 && id == r.binding.group && g != nil && !g.Own && g.ID == id && g.URL == standSubscription && u.current()
}

// Construct a fresh transport policy. Do not copy a provider's dialer,
// redirect callback, proxy, identity or any launcher capability.
func (u *standRefresh) fetcher(op context.Context, f subscription.Fetcher) subscription.Fetcher {
	limit := f.Timeout
	if limit <= 0 || limit > timeout {
		limit = timeout
	}
	return subscription.Fetcher{
		Timeout: limit, MaxBytes: f.MaxBytes, RestrictUserAgent: true,
		OnIntervalComment: f.OnIntervalComment, OnUserInfoComment: f.OnUserInfoComment,
		AllowRedirect: func(*url.URL, *url.URL) bool { return false },
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if network != "tcp" || addr != "127.0.0.1:18080" || op.Err() != nil || ctx.Err() != nil || !u.current() {
				return nil, errSubscription
			}
			// net/http can detach a dial from the request's lifetime.
			dial, cancel := context.WithTimeout(op, limit)
			defer cancel()
			stop := context.AfterFunc(ctx, cancel)
			defer stop()
			return u.dial(dial, network, addr)
		},
	}
}

// Keep the read transaction short. Check the same effective agent used
// by importBound, then release the sole SQLite handle before the GET.
func (u *standRefresh) preflight(ctx context.Context, src ProfileSource, prior *profileList, g *subscription.Group, settings requestSettings) bool {
	tx, err := src.DB.BeginTx(ctx, nil)
	if err != nil {
		return false
	}
	defer tx.Rollback()
	if !u.verify(ctx, src, tx, prior) {
		return false
	}
	actual, ok := effectiveRequest(ctx, tx, g, true)
	return ok && actual == settings && tx.Rollback() == nil && ctx.Err() == nil && u.current()
}

// Reuse the disconnected owner's exact roster, route and schema checks
// before the attempt and in the transaction that can replace the source.
func (u *standRefresh) verify(ctx context.Context, src ProfileSource, tx *sql.Tx, prior *profileList) bool {
	var clean bool
	if !u.current() || prior.generation != u.generation ||
		tx.QueryRowContext(ctx, "SELECT NOT EXISTS(SELECT 1 FROM sqlite_temp_schema WHERE type IN ('table','view','trigger'))").Scan(&clean) != nil || !clean {
		return false
	}
	_, write, err := u.request.resolve(ctx, src, tx, prior)
	return err == nil && !write && ctx.Err() == nil && u.current()
}

// Qt acknowledges starting a refresh, including a rejected HTTP reply.
// Serialize subsequent actions until scheduling has read this exact commit.
// Never adopt a roster installed by a different owner or consent.
func (u *standRefresh) finish(ctx context.Context, w *profileWindow, cancelled bool) {
	r := u.request
	a := r.binding
	ok := !cancelled && ctx.Err() == nil && u.current() && w.remoteReady() &&
		a.client == w.telemetry && a.pipe == w.stand.pipe && a.requests == w.stand.requests && w.stand.refreshDial != nil &&
		a.group == w.stand.group && w.list.generation == u.generation+1 &&
		w.batch.roster.records == u.records && maps.Equal(r.disabled, w.browser.disabled)
	if ok {
		a.records = u.records
	}
	r.done <- ok
}
