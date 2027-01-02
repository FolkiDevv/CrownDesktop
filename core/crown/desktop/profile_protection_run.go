package desktop

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
)

// An independent owner must hold the snapshot before guard READY and
// restore it on coordinator EOF. Verify checks routes, DNS, interface and
// actual tunnel traffic. Restore returns only after verified rollback.
// This preview has no qualified provider. A privileged binary alone is
// insufficient, and no preference or environment variable enables one.
type protectionRecovery interface {
	Recover(context.Context) error
	Prepare(context.Context, protectionSettings) (protectionWatch, error)
}
type protectionWatch interface {
	Done() <-chan struct{}
	Verify(context.Context) error
	Restore(context.Context) error
}

type protectionPlatform struct {
	diagnose func(context.Context) connection.GrantStatus
	canGuard func() bool
	grant    connection.TunGrant
	guard    connection.GuardLauncher
	recovery protectionRecovery
	journal  connection.Journal
	probe    connection.PortProbe
	launch   func(context.Context, *connection.Request) (protectedSession, error)
	checked  atomic.Value
	failed   atomic.Bool
	// Only the serialized connection worker can leave a retryable watch.
	// The owner receives its completion before starting a recovery worker.
	retry *pendingRestore
}

type pendingRestore struct {
	watch  protectionWatch
	record connection.Record
}

// A protected retry runs rollback alone, using the existing cancellation
// and exit path. Only system proxy may continue into Connect. Its independent
// watcher must restore the old record before READY.
func (w *profileWindow) handleRestoreRetry(ctx context.Context) bool {
	b := w.source.protection
	if b == nil || !b.failed.Load() {
		return !w.list.system || w.list.protection.Tun
	}
	if b.retry != nil && w.list.protection.Tun && w.source.supportsSelectors() && w.source.library.options.allowPlan == nil {
		op, cancel := context.WithTimeout(ctx, 4*timeout)
		done := make(chan error, 1)
		w.restoring, w.state.Phase = true, "connecting"
		w.cancel, w.finished = cancel, done
		go func() { done <- b.retryRestore(op) }()
	}
	return true
}

// Disconnect includes stopping the child and waiting for guard exit. If
// either is uncertain, leave the record for independent recovery on restart.
func (b *protectionPlatform) finishRestore(ctx context.Context, watch protectionWatch, disconnectErr error) error {
	if disconnectErr == nil {
		if watch.Restore(ctx) != nil {
			if record, err := b.journal.Load(); err == nil && record != nil &&
				record.Mode == connection.ModeTun && record.Generation != 0 && record.Proxy == nil {
				b.retry = &pendingRestore{watch: watch, record: *record}
			}
		} else if ctx.Err() == nil && b.journal.Clear() == nil {
			return nil
		}
	}
	b.failed.Store(true)
	return errProxyRestore
}

// Only the original watch can attest to rollback of this transaction.
// A closed watch, missing intent or uncertain child/guard exit requires
// independent recovery on restart. Never treat a generic Recover as proof.
func (b *protectionPlatform) retryRestore(ctx context.Context) error {
	r := b.retry
	if r == nil || !b.failed.Load() || ctx.Err() != nil {
		return errProxyRestore
	}
	select {
	case <-r.watch.Done():
		return errProxyRestore
	default:
	}
	current := func() bool {
		record, err := b.journal.Load()
		return err == nil && record != nil && *record == r.record
	}
	if !current() || r.watch.Restore(ctx) != nil || ctx.Err() != nil || !current() || b.journal.Clear() != nil {
		return errProxyRestore
	}
	b.retry = nil
	b.failed.Store(false)
	return nil
}

func (b *protectionPlatform) guardReady() bool {
	return b.guard != nil && b.canGuard != nil && b.canGuard()
}
func (b *protectionPlatform) ready() bool {
	return b != nil && !b.failed.Load() && b.grant != nil && b.journal != nil && b.launch != nil && b.recovery != nil
}
func (b *protectionPlatform) status() connection.GrantStatus {
	if s, ok := b.checked.Load().(connection.GrantStatus); ok {
		return s
	}
	return "unknown"
}
func (b *protectionPlatform) check(ctx context.Context) connection.GrantStatus {
	s, err := b.grant.Check(ctx)
	if err != nil {
		s = connection.GrantUnsupported
	}
	b.checked.Store(s)
	return s
}
func (b *protectionPlatform) request(ctx context.Context) error {
	switch b.check(ctx) {
	case connection.GrantGranted:
		return nil
	case connection.GrantMissing, connection.GrantStale:
	default:
		return connection.ErrTunUnavailable
	}
	s, err := connection.RequestGrant(ctx, b.grant)
	if err != nil {
		b.check(ctx)
		return err
	}
	b.checked.Store(s)
	return nil
}

const protectionRecord = "protection.json"

func (src ProfileSource) openProtection(ctx context.Context) error {
	if !src.supportsSelectors() || src.library.options.allowPlan != nil {
		return nil
	}
	b := src.protection
	if !b.ready() {
		// A downgraded or moved installation cannot discard a pending
		// recovery or allow a proxy session to run over its state.
		if _, err := os.Lstat(filepath.Join(src.systemDir, protectionRecord)); !os.IsNotExist(err) {
			return errProxyRestore
		}
		if b != nil && b.diagnose != nil {
			b.checked.Store(b.diagnose(ctx))
		}
		return nil
	}
	op, cancel := context.WithTimeout(ctx, 4*timeout)
	defer cancel()
	if err := b.recover(op); err != nil {
		return err
	}
	b.check(op)
	return nil
}

func (b *protectionPlatform) recover(ctx context.Context) error {
	// Startup recovery cannot vouch for a failed session still owned by
	// this process. In particular it must not clear an unconfirmed stop.
	if b.failed.Load() {
		return errProxyRestore
	}
	record, err := b.journal.Load()
	if err != nil || record != nil && (record.Mode != connection.ModeTun || record.Generation == 0 || record.Proxy != nil) {
		return errProxyRestore
	}
	// An interrupted Prepare can leave a snapshot even before the
	// manager's first journal save. Never rely on CoreStarted alone.
	if b.recovery.Recover(ctx) != nil || ctx.Err() != nil || record != nil && b.journal.Clear() != nil {
		return errProxyRestore
	}
	return nil
}

type protectedSession interface {
	connection.Session
	streamMeasured(context.Context, profileCheck, chan<- profileSample, map[string]string, uint64) error
}

type protectedCore struct {
	platform *protectionPlatform
	watch    protectionWatch
	active   protectedSession
	probe    ProfileProbe
	latency  uint64
	stopped  bool
}

func (p *protectedCore) Start(ctx context.Context, _ uint64, r *connection.Request) (connection.Session, error) {
	if r.Mode != connection.ModeTun || r.Validate() != nil || r.ProfileID <= 0 || r.Listener != (connection.Listener{Host: listenAddr, Port: r.Listener.Port}) || len(r.Config) == 0 || p.probe == nil || p.watch == nil {
		return nil, connection.ErrUnsupported
	}
	s, err := p.platform.launch(ctx, r)
	if err != nil {
		return nil, err
	}
	// Return the session to the manager before doing any post-start
	// verification. It must own Stop and all late child death events.
	p.active = s
	return p, nil
}

func (p *protectedCore) Done() <-chan error { return p.active.Done() }

// The owner stops a failed live child before waiting for a user to disarm
// the guard. Manager.Disconnect can then finish teardown without a second RPC.
func (p *protectedCore) Stop(ctx context.Context) error {
	if p.stopped {
		return nil
	}
	if err := p.active.Stop(ctx); err != nil {
		return err
	}
	p.stopped = true
	return nil
}

func (p *protectedCore) verify(ctx context.Context, l connection.Listener) error {
	op, cancel := context.WithTimeout(ctx, 2*timeout)
	defer cancel()
	if p.watch.Verify(op) != nil || op.Err() != nil {
		return ErrProfilePath
	}
	start := time.Now()
	if err := (profileCore{check: p.probe}).verify(op, l, timeout); err != nil {
		return err
	}
	p.latency = uint64(max(1, time.Since(start).Milliseconds()))
	return nil
}

// Manager teardown clears its record once the child/guard have exited.
// Keep the disk record until the independent readback has also succeeded.
type protectedJournal struct{ connection.Journal }

func (protectedJournal) Clear() error { return nil }

func (src ProfileSource) runProtected(ctx context.Context, list profileList, updates chan<- profileSample) (err error) {
	b := src.protection
	if !src.supportsSelectors() || src.library.options.allowPlan != nil || !b.ready() || !list.protection.Tun ||
		list.system || !list.routes.plain() || src.Probe == nil || list.protection.KillSwitch && !b.guardReady() {
		return connection.ErrTunUnavailable
	}
	c := ProfileConnector{protected: true, routes: list.routes, protection: list.protection}
	if list.view.Selection.Effective.Kind != routing.ChoiceServer {
		c.selectorURL = profileCheckURL
	}
	tx, e := src.DB.BeginTx(ctx, nil)
	if e != nil {
		return errProfileData
	}
	defer tx.Rollback()
	var rev int64
	var raw []byte
	if tx.QueryRowContext(ctx, readLibrarySettings).Scan(&rev, &raw) != nil || rev != list.generation || sha256.Sum256(raw) != list.settings {
		return catalog.ErrChanged
	}
	req, e := c.verifiedRequest(ctx, tx, list.view, raw)
	if e != nil {
		return e
	}
	if tx.Rollback() != nil || req.Listener.Port != list.port || req.Mode != connection.ModeTun || req.KillSwitch != list.protection.KillSwitch {
		return catalog.ErrChanged
	}
	if b.check(ctx) != connection.GrantGranted {
		return connection.ErrTunUnavailable
	}
	return b.run(ctx, req, list.protection, src.Probe, src.library.options.check, updates, c.members)
}

func (b *protectionPlatform) run(ctx context.Context, req connection.Request, s protectionSettings, probe ProfileProbe, check profileCheck, updates chan<- profileSample, members map[string]string) (err error) {
	if !b.ready() || !s.Tun || req.Mode != connection.ModeTun || req.KillSwitch != s.KillSwitch || req.KillSwitch && !b.guardReady() {
		return connection.ErrTunUnavailable
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if b.recover(ctx) != nil {
		b.failed.Store(true)
		return errProxyRestore
	}
	// Save intent before even starting the independent rollback worker.
	if b.journal.Save(&connection.Record{Generation: 1, Mode: connection.ModeTun}) != nil {
		return errProxyRestore
	}
	watch, e := b.recovery.Prepare(ctx, s)
	if e != nil || watch == nil || watch.Done() == nil {
		end, cancel := context.WithTimeout(context.Background(), 3*timeout)
		defer cancel()
		if b.recover(end) != nil {
			b.failed.Store(true)
			return errProxyRestore
		}
		return connection.ErrTunUnavailable
	}
	op, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-watch.Done():
			cancel()
		case <-op.Done():
		}
	}()
	lost := make(chan struct{}, 1)
	core := &protectedCore{platform: b, watch: watch, probe: probe}
	m := connection.New(connection.Config{Core: core, Grant: b.grant, Guard: b.guard, Probe: b.probe, Journal: protectedJournal{b.journal},
		OnChange: func(st connection.Status) {
			if st.GuardLost {
				select {
				case lost <- struct{}{}:
				default:
				}
			}
		}})
	defer func() {
		end, stop := context.WithTimeout(context.Background(), 4*timeout)
		defer stop()
		if e := b.finishRestore(end, watch, m.Disconnect(end)); e != nil {
			err = errors.Join(err, e)
		}
	}()
	err = m.Connect(op, req)
	if err == nil {
		err = core.verify(op, req.Listener)
		if err == nil && m.Status().Phase == connection.PhaseConnected {
			err = core.stream(op, check, updates, members, lost)
		}
	}
	// A failed start or a dead core must not turn a requested Kill Switch
	// off. Keep the owner cancellable until an explicit disconnect or quit.
	if req.KillSwitch && m.Status().GuardArmed && ctx.Err() == nil {
		if core.active != nil {
			stopCtx, stop := context.WithTimeout(context.Background(), timeout)
			stopErr := core.Stop(stopCtx)
			stop()
			if stopErr != nil {
				return errProxyRestore
			}
		}
		select {
		case updates <- profileSample{protectionError: "blocked"}:
		case <-ctx.Done():
		}
		select {
		case <-ctx.Done():
		case <-lost:
			return connection.ErrKillSwitch
		}
	}
	if err == nil {
		return ErrProfilePath
	}
	return err
}

func (p *protectedCore) stream(ctx context.Context, check profileCheck, updates chan<- profileSample, members map[string]string, lost <-chan struct{}) error {
	done := make(chan error, 1)
	go func() { done <- p.active.streamMeasured(ctx, check, updates, members, p.latency) }()
	for {
		select {
		case err := <-done:
			return err
		case <-lost:
			// Tearing the tunnel down on guard loss would expose traffic.
			select {
			case updates <- profileSample{protectionError: "guard_lost"}:
			case <-ctx.Done():
			}
		}
	}
}

func (w *profileWindow) protectionProgress(s profileSample) bool {
	if s.protectionError == "" {
		return false
	}
	if w.cancel != nil && w.state.Phase != "stopping" {
		w.protectionIssue = s.protectionError
		if s.protectionError == "blocked" {
			w.state.Phase = "connecting"
		}
	}
	return true
}
