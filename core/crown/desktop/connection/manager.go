package connection

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"
)

const timeout = 5 * time.Second

// Session is one running core process. Each start owns a fresh one.
type Session interface {
	// Done is closed or receives once the process is gone.
	Done() <-chan error
	Stop(ctx context.Context) error
}

// Core starts the network core for one generation. ErrNeedsAuth asks the user instead of retrying.
type Core interface {
	Start(ctx context.Context, generation uint64, r *Request) (Session, error)
}

// PortProbe tells whether the listener can bind. The default tries a listen and closes it at once.
type PortProbe func(host string, port uint16) error

func listenProbe(host string, port uint16) error {
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))))
	if err != nil {
		return ErrPortBusy
	}
	return ln.Close()
}

// Phase is the actual state.
type Phase string

const (
	PhaseIdle      Phase = "idle"
	PhaseStarting  Phase = "starting"
	PhaseConnected Phase = "connected"
	PhaseStopping  Phase = "stopping"
	PhaseAuth      Phase = "needs_auth"
	PhaseFailed    Phase = "failed"
	// PhaseBlocked: the core is gone and the kill switch holds traffic, as the user asked.
	PhaseBlocked Phase = "blocked"
)

// Status is a snapshot the UI renders. Desired and actual differ while an operation runs.
type Status struct {
	Generation uint64
	Desired    *Request
	Phase      Phase
	Mode       Mode
	ProfileID  int64
	GuardArmed bool
	// GuardLost: the guard failed while connected. The tunnel keeps running; protection is gone.
	GuardLost bool
	Err       error
}

// Config wires the manager. Every OS-facing part is an interface.
type Config struct {
	Core    Core
	Proxy   ProxyBackend
	Grant   TunGrant
	Guard   GuardLauncher
	Journal Journal
	Probe   PortProbe
	// APIPort is passed to the guard so replies on the local API pass.
	APIPort uint16
	// Retries is how many extra attempts a failed start gets; at most 3.
	Retries int
	Backoff time.Duration
	// OnChange is called with every new status, outside the lock.
	OnChange func(Status)
	// Cleanup removes what a dead core may leave behind (a Wintun adapter, routes); optional.
	Cleanup func(ctx context.Context) error
}

// Manager runs one connection at a time. Operations are serialized; a newer request supersedes an older one by
// generation, and anything an older generation reports afterwards is ignored.
type Manager struct {
	cfg Config

	op sync.Mutex // serializes Connect, Disconnect and Recover

	mu      sync.Mutex
	status  Status
	gen     uint64
	session Session
	guard   *guardSession
	record  *Record
	cancel  context.CancelFunc
}

func New(cfg Config) *Manager {
	if cfg.Probe == nil {
		cfg.Probe = listenProbe
	}
	if cfg.Proxy == nil {
		cfg.Proxy = unsupportedProxy{}
	}
	if cfg.Journal == nil {
		cfg.Journal = &MemoryJournal{}
	}
	if cfg.Retries > 3 {
		cfg.Retries = 3
	}
	if cfg.Retries < 0 {
		cfg.Retries = 0
	}
	return &Manager{cfg: cfg, status: Status{Phase: PhaseIdle}}
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status.snapshot()
}

func (s Status) snapshot() Status {
	if s.Desired != nil {
		r := *s.Desired
		r.Config, r.TunCIDRs = nil, nil
		r.Listener.Username, r.Listener.Password = "", ""
		s.Desired = &r
	}
	return s
}

func (m *Manager) publish(update func(*Status)) {
	m.mu.Lock()
	update(&m.status)
	m.status.Generation = m.gen
	s := m.status.snapshot()
	m.mu.Unlock()
	if m.cfg.OnChange != nil {
		m.cfg.OnChange(s)
	}
}

// current reports whether generation is still the newest one.
func (m *Manager) current(generation uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.gen == generation
}

// Supersede bumps the generation and cancels the running operation, so a Connect or Disconnect issued next does not
// wait for a slow start. It is the only call that does not take the operation lock.
func (m *Manager) Supersede() {
	m.mu.Lock()
	m.gen++
	cancel := m.cancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Recover undoes what a previous process left in the journal. Call it once at start, before any Connect.
func (m *Manager) Recover(ctx context.Context) (ProxyResult, error) {
	m.op.Lock()
	defer m.op.Unlock()
	record, err := m.cfg.Journal.Load()
	if err != nil || record == nil {
		return ProxyResult{}, err
	}
	var result ProxyResult
	if record.Proxy != nil {
		if result, err = restoreProxy(ctx, m.cfg.Proxy, m.cfg.Journal, record); err != nil {
			return result, err
		}
		if err := m.cfg.Journal.Save(record); err != nil {
			return result, err
		}
	}
	if record.CoreStarted && m.cfg.Cleanup != nil {
		if err := m.cfg.Cleanup(ctx); err != nil {
			return result, err
		}
	}
	m.mu.Lock()
	if record.Generation > m.gen {
		m.gen = record.Generation
	}
	m.mu.Unlock()
	return result, m.cfg.Journal.Clear()
}

// Connect brings the request up: kill switch first, then the core, then the system proxy. A running connection is
// replaced (a server switch): its guard stays armed when the new request needs one, so no packet escapes between.
func (m *Manager) Connect(ctx context.Context, r Request) error {
	if err := r.Validate(); err != nil {
		return err
	}
	m.Supersede()
	m.op.Lock()
	defer m.op.Unlock()

	m.mu.Lock()
	m.gen++
	generation := m.gen
	ctx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.mu.Unlock()
	defer cancel()

	desired := r
	m.publish(func(s *Status) {
		s.Desired, s.Phase, s.Mode, s.ProfileID, s.Err, s.GuardLost = &desired, PhaseStarting, r.Mode, r.ProfileID, nil, false
	})

	// TUN is checked before anything changes. Unavailable TUN is the user's decision, never a silent proxy.
	if r.Mode == ModeTun {
		if m.cfg.Grant == nil {
			return m.fail(ctx, generation, fmt.Errorf("%w: %s", ErrTunUnavailable, GrantUnsupported))
		}
		status, err := m.cfg.Grant.Check(ctx)
		if err != nil || status != GrantGranted {
			if err == nil {
				err = fmt.Errorf("%w: %s", ErrTunUnavailable, status)
			} else {
				err = fmt.Errorf("%w: %v", ErrTunUnavailable, err)
			}
			return m.fail(ctx, generation, err)
		}
	}
	if r.Mode == ModeSystemProxy {
		if _, ok := m.cfg.Proxy.(unsupportedProxy); ok {
			return m.fail(ctx, generation, ErrUnsupported)
		}
	}

	// The previous core goes first: its listener holds the port, and a late reply of it must not reach this one.
	if err := m.stopSession(ctx); err != nil {
		m.publish(func(s *Status) { s.Phase, s.Err = PhaseFailed, err })
		return err
	}
	if err := m.cfg.Probe(r.Listener.Host, r.Listener.Port); err != nil {
		return m.fail(ctx, generation, err)
	}

	record := m.loadRecord(generation, r.Mode)
	if err := m.prepareGuard(ctx, generation, &r, record); err != nil {
		return m.fail(ctx, generation, err)
	}
	// A previous connection's proxy pointing elsewhere (or a mode that needs none) goes back to the user now.
	if record.Proxy != nil && (r.Mode != ModeSystemProxy || !m.proxyMatches(record, &r)) {
		if _, err := restoreProxy(ctx, m.cfg.Proxy, m.cfg.Journal, record); err != nil {
			return m.fail(ctx, generation, err)
		}
	}

	record.CoreStarted = true
	if err := m.cfg.Journal.Save(record); err != nil {
		return m.fail(ctx, generation, err)
	}
	session, err := m.startCore(ctx, generation, &r)
	if err != nil {
		return m.fail(ctx, generation, err)
	}
	m.mu.Lock()
	// Even a late start owns the listener until Stop confirms the process is gone.
	m.session = session
	superseded := m.gen != generation
	m.mu.Unlock()
	if superseded {
		if err := m.stopSession(ctx); err != nil {
			return errors.Join(ErrSuperseded, err)
		}
		return ErrSuperseded
	}

	if r.KillSwitch && !m.protected() {
		return m.fail(ctx, generation, ErrKillSwitch)
	}
	if r.Mode == ModeSystemProxy && !m.proxyMatches(record, &r) {
		if err := applyProxy(ctx, m.cfg.Proxy, m.cfg.Journal, record, r.Listener.proxyHost(), r.Listener.Port); err != nil {
			return m.fail(ctx, generation, err)
		}
	}
	if !m.current(generation) {
		return ErrSuperseded
	}
	m.publish(func(s *Status) { s.Phase, s.Err = PhaseConnected, nil })
	go m.watch(generation, session)
	return nil
}

func (m *Manager) loadRecord(generation uint64, mode Mode) *Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.record == nil {
		m.record = &Record{}
	}
	m.record.Generation = generation
	m.record.Mode = mode
	return m.record
}

func (m *Manager) proxyMatches(record *Record, r *Request) bool {
	if record.Proxy == nil {
		return false
	}
	want := m.cfg.Proxy.Desired(record.Proxy.Applied, r.Listener.proxyHost(), r.Listener.Port)
	for k, v := range want {
		if record.Proxy.Applied[k] != v {
			return false
		}
	}
	return true
}

// prepareGuard arms, keeps or disarms the guard for r. With a guard to replace, the new one arms first.
func (m *Manager) prepareGuard(ctx context.Context, generation uint64, r *Request, record *Record) error {
	m.mu.Lock()
	old := m.guard
	m.mu.Unlock()
	if !r.KillSwitch {
		if old != nil {
			// The kill switch was turned off by the user: the old core is stopped already.
			if !old.disarm(timeout) {
				return fmt.Errorf("%w: the guard did not exit", ErrKillSwitch)
			}
			m.setGuard(nil, record)
		}
		return nil
	}
	if m.cfg.Guard == nil {
		return fmt.Errorf("%w: %s", ErrKillSwitch, ErrUnsupported)
	}
	cfg := guardConfig(r, m.cfg.APIPort)
	if old != nil && guardConfigEqual(old.config, cfg) && !old.lost() {
		return nil
	}
	if old != nil {
		// The armed guard's rules stay loaded until the new one is READY.
		cfg.KeepStates = true
	}
	next, err := armGuard(ctx, m.cfg.Guard, cfg)
	if err != nil {
		// Fail closed: the old guard, if any, keeps blocking; nothing starts.
		return fmt.Errorf("%w: %v", ErrKillSwitch, err)
	}
	if !m.current(generation) {
		next.disarm(timeout)
		return ErrSuperseded
	}
	if old != nil {
		old.disarm(timeout)
	}
	m.setGuard(next, record)
	return m.cfg.Journal.Save(record)
}

func (m *Manager) setGuard(g *guardSession, record *Record) {
	m.mu.Lock()
	m.guard = g
	record.GuardArmed = g != nil
	m.mu.Unlock()
	m.publish(func(s *Status) { s.GuardArmed = g != nil })
	if g != nil {
		go m.watchGuard(g)
	}
}

func (m *Manager) watchGuard(g *guardSession) {
	select {
	case <-g.failed:
	case <-g.exited:
	}
	// Disarming an old generation also closes its pipes. Only the guard
	// still installed after the operation can invalidate the new status.
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	still := m.guard == g
	m.mu.Unlock()
	if still {
		m.publish(func(s *Status) {
			s.GuardLost, s.GuardArmed = true, false
			if s.Phase == PhaseBlocked {
				s.Phase, s.Err = PhaseFailed, ErrKillSwitch
			}
		})
	}
}

func (m *Manager) protected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.guard != nil && !m.guard.lost()
}

func (m *Manager) startCore(ctx context.Context, generation uint64, r *Request) (Session, error) {
	var last error
	for attempt := 0; attempt <= m.cfg.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(m.cfg.Backoff * time.Duration(attempt)):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if !m.current(generation) {
			return nil, ErrSuperseded
		}
		if r.KillSwitch && !m.protected() {
			return nil, ErrKillSwitch
		}
		session, err := m.cfg.Core.Start(ctx, generation, r)
		if err == nil {
			return session, nil
		}
		last = err
		if errors.Is(err, ErrNeedsAuth) || errors.Is(err, ErrTunUnavailable) || ctx.Err() != nil {
			return nil, err
		}
	}
	return nil, last
}

// fail rolls back what this generation changed: proxy, core, and the guard unless the user wants a block.
func (m *Manager) fail(ctx context.Context, generation uint64, cause error) error {
	if errors.Is(cause, ErrSuperseded) || !m.current(generation) {
		return ErrSuperseded
	}
	if errors.Is(cause, context.Canceled) && !m.current(generation) {
		return ErrSuperseded
	}
	rollback, cancel := context.WithTimeout(context.Background(), 3*timeout)
	defer cancel()
	cleanupErr := m.teardown(rollback, false)
	if cleanupErr != nil {
		cause = errors.Join(cause, cleanupErr)
	}
	phase := PhaseFailed
	switch {
	case errors.Is(cause, ErrNeedsAuth):
		phase = PhaseAuth
	case cleanupErr == nil && m.protected():
		// The user asked for the kill switch: a failed start keeps blocking until Disconnect.
		phase = PhaseBlocked
	}
	m.publish(func(s *Status) { s.Phase, s.Err = phase, cause })
	return cause
}

// Disconnect stops in the reverse order: the system proxy goes back first, the core stops, the guard disarms last.
func (m *Manager) Disconnect(ctx context.Context) error {
	m.Supersede()
	m.op.Lock()
	defer m.op.Unlock()
	m.publish(func(s *Status) { s.Desired, s.Phase = nil, PhaseStopping })
	err := m.teardown(ctx, true)
	m.publish(func(s *Status) {
		s.Phase, s.Err = PhaseIdle, err
		if err != nil {
			s.Phase = PhaseFailed
		} else {
			s.GuardLost = false
		}
	})
	return err
}

func (m *Manager) stopSession(ctx context.Context) error {
	m.mu.Lock()
	session := m.session
	m.mu.Unlock()
	if session != nil {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer cancel()
		if err := session.Stop(stopCtx); err != nil {
			return err
		}
		m.mu.Lock()
		m.session = nil
		m.mu.Unlock()
	}
	return nil
}

// teardown undoes everything. withGuard false keeps a requested kill switch blocking after a failure.
func (m *Manager) teardown(ctx context.Context, withGuard bool) error {
	m.mu.Lock()
	record := m.record
	m.mu.Unlock()
	var errs []error
	if record != nil && record.Proxy != nil {
		if _, err := restoreProxy(ctx, m.cfg.Proxy, m.cfg.Journal, record); err != nil {
			errs = append(errs, err)
		}
	}
	if err := m.stopSession(ctx); err != nil {
		// Still live or unconfirmed. Keep the guard and recovery record.
		return errors.Join(append(errs, err)...)
	}
	if record != nil {
		record.CoreStarted = false
	}
	m.mu.Lock()
	g := m.guard
	m.mu.Unlock()
	if g != nil && withGuard {
		if !g.disarm(timeout) {
			errs = append(errs, fmt.Errorf("%w: the guard did not exit", ErrKillSwitch))
		} else {
			m.setGuard(nil, record)
		}
	}
	if record != nil {
		if record.Proxy == nil && !record.GuardArmed && !record.CoreStarted {
			if err := m.cfg.Journal.Clear(); err != nil {
				errs = append(errs, err)
			}
			m.mu.Lock()
			m.record = nil
			m.mu.Unlock()
		} else if err := m.cfg.Journal.Save(record); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// watch handles the loss of this generation's core. A later generation owns the state; its old core is ignored.
func (m *Manager) watch(generation uint64, session Session) {
	err := <-session.Done()
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	if m.gen != generation || m.session != session {
		m.mu.Unlock()
		return
	}
	m.session = nil
	m.mu.Unlock()
	if err == nil {
		err = errors.New("core exited")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*timeout)
	defer cancel()
	// The proxy goes back so apps do not point at a closed port; with the kill switch the guard keeps blocking.
	_ = m.teardown(ctx, false)
	phase := PhaseFailed
	if m.protected() {
		phase = PhaseBlocked
	}
	m.publish(func(s *Status) { s.Phase, s.Err = phase, err })
}
