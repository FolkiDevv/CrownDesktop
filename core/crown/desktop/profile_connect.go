package desktop

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
)

// ProfileProbe must verify the data path through the supplied local listener.
// The caller chooses the intended destination. A successful bind or core RPC
// does not prove that the configured server is reachable.
type ProfileProbe func(context.Context, connection.Listener) error

var (
	ErrProfileStart    = errors.New("desktop: cannot start the selected profile")
	ErrProfilePath     = errors.New("desktop: selected server did not pass the connection check")
	errProfileDeadline = errors.New("desktop: traffic check timed out")
)

// ProfileConnector is owned by the coordinator, independent of any window.
// It accepts a typed choice and snapshot, never a config supplied by the UI.
type ProfileConnector struct {
	protection  protectionSettings
	protected   bool
	routes      *routeSettings
	selectorURL string
	members     map[string]string
	allowPlan   func(context.Context, []byte) bool
	manager     *connection.Manager
	system      bool
	mu          sync.Mutex
	cancel      context.CancelFunc
	done        chan struct{}
	stopping    bool
}

// NewProfileConnector uses only the bundled core and the private desktop
// transport. The check is required, and must respect cancellation.
// The status callback runs synchronously. It must not reenter Connect or
// Disconnect. Queue commands back to the owner instead.
func NewProfileConnector(check ProfileProbe, changed func(connection.Status)) (*ProfileConnector, error) {
	return newProfileConnector(check, changed, nil, nil)
}

func newProfileConnector(check ProfileProbe, changed func(connection.Status), started func(*proxySession), system *profileSystem) (*ProfileConnector, error) {
	if check == nil {
		return nil, ErrProfilePath
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, ErrProfileStart
	}
	private, err := privateDirFor("crown-profile-ipc")
	if err != nil {
		return nil, ErrProfileStart
	}
	core := profileCore{bin: filepath.Dir(exe), private: private, check: check, started: started}
	cfg := connection.Config{Core: core, OnChange: changed}
	if system != nil {
		cfg.Proxy = system.backend
		cfg.Journal = system.journal
	}
	return &ProfileConnector{manager: connection.New(cfg), system: system != nil}, nil
}

// Connect revalidates the choice before a switch can stop an existing
// connection. Keep the snapshot transaction open for the duration of this call.
// A second click while preparing or starting cannot launch a second core.
func (c *ProfileConnector) Connect(ctx context.Context, view catalog.View, tx *sql.Tx, crown []byte) error {
	c.mu.Lock()
	if c.done != nil || c.stopping {
		c.mu.Unlock()
		return connection.ErrBusy
	}
	ctx, cancel := context.WithCancel(ctx)
	c.done = make(chan struct{})
	c.cancel = cancel
	c.mu.Unlock()
	defer func() {
		cancel()
		c.mu.Lock()
		close(c.done)
		c.done, c.cancel = nil, nil
		c.mu.Unlock()
	}()
	request, err := c.verifiedRequest(ctx, tx, view, crown)
	if err != nil {
		return err
	}
	ctx, err = c.trafficContext(ctx, view, request)
	if err != nil {
		return err
	}
	return c.manager.Connect(ctx, request)
}

// Build and verify the exact request before the manager can touch ports,
// launch a process or change OS settings. Connect serializes access to c.
func (c *ProfileConnector) verifiedRequest(ctx context.Context, tx *sql.Tx, view catalog.View, crown []byte) (connection.Request, error) {
	var request connection.Request
	listenerPrefs, err := c.protection.listener(crown, c.protected)
	if err != nil {
		return connection.Request{}, err
	}
	saved := c.routes != nil && c.routes.saved != nil
	if saved {
		request, err = c.savedRequest(ctx, tx, view, crown)
	} else if c.selectorURL != "" {
		request, c.members, err = view.SelectorRequest(ctx, tx, listenerPrefs, c.system, c.selectorURL)
	} else {
		request, err = view.ListenerRequest(ctx, tx, listenerPrefs, c.system)
	}
	if err != nil {
		return connection.Request{}, err
	}
	if c.system != (request.Mode == connection.ModeSystemProxy) {
		return connection.Request{}, catalog.ErrChanged
	}
	// Compose only with the generation revalidated above. The stand
	// policy must inspect the final config, including any route changes.
	if !saved {
		if err = c.routes.apply(ctx, tx, view, crown, &request); err != nil {
			return connection.Request{}, err
		}
	}
	if err = c.applyProtection(&request); err != nil {
		return connection.Request{}, err
	}
	// Both transformations must preserve the method the owner selected.
	// A TUN request cannot fall back to the mixed listener on its own.
	if c.protected != (request.Mode == connection.ModeTun) || c.system != (request.Mode == connection.ModeSystemProxy) ||
		!c.protected && request.KillSwitch {
		return connection.Request{}, connection.ErrUnsupported
	}
	if err = c.bindExperience(ctx, view, &request, crown); err != nil {
		return connection.Request{}, err
	}
	if c.allowPlan != nil && !c.allowPlan(ctx, request.Config) {
		return connection.Request{}, connection.ErrUnsupported
	}
	if err = ctx.Err(); err != nil {
		return connection.Request{}, err
	}
	return request, nil
}

// Disconnect also cancels work before the manager owns a start. Releasing
// the previous child must finish before accepting another connection.
func (c *ProfileConnector) Disconnect(ctx context.Context) error {
	c.mu.Lock()
	if c.stopping {
		c.mu.Unlock()
		return connection.ErrBusy
	}
	c.stopping = true
	done := c.done
	if c.cancel != nil {
		c.cancel()
	}
	c.mu.Unlock()
	defer func() { c.mu.Lock(); c.stopping = false; c.mu.Unlock() }()
	if done != nil {
		<-done
	}
	return c.manager.Disconnect(ctx)
}

func (c *ProfileConnector) Status() connection.Status { return c.manager.Status() }

type profileCore struct {
	bin, private string
	check        ProfileProbe
	started      func(*proxySession)
}

// Never report a successful connection when a late reply races the deadline.
// The probe error may include a URL or credentials. Only the failure class
// and elapsed time are suitable for diagnostics.
func (p profileCore) verify(ctx context.Context, listener connection.Listener, limit time.Duration) error {
	probe, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	deadline, _ := probe.Deadline()
	err := p.check(probe, listener)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !time.Now().Before(deadline) || errors.Is(probe.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return errors.Join(ErrProfilePath, errProfileDeadline)
	}
	if err != nil || probe.Err() != nil {
		return ErrProfilePath
	}
	return nil
}

func (p profileCore) Start(ctx context.Context, generation uint64, r *connection.Request) (connection.Session, error) {
	if (r.Mode != connection.ModeProxyOnly && r.Mode != connection.ModeSystemProxy) || r.KillSwitch || r.ProfileID <= 0 || r.Listener.Port == 0 ||
		r.Listener != (connection.Listener{Host: "127.0.0.1", Port: r.Listener.Port}) || len(r.Config) == 0 || p.check == nil {
		return nil, connection.ErrUnsupported
	}
	began := time.Now()
	var watch *coreCrashWatch
	if r.Mode == connection.ModeProxyOnly && ctx.Err() == nil {
		watch = profileCrashWatch(ctx, generation)
	}
	ch, err := startCoreWithWatch(ctx, p.bin, p.private, false, watch)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		log.Printf("profile start failed step=ipc elapsed_ms=%d", time.Since(began).Milliseconds())
		return nil, ErrProfileStart
	}
	// Every generation owns a fresh process. Interrupted CheckConfig or
	// PrepareStart cannot be consumed by the next connection.
	stop := context.AfterFunc(ctx, func() { ch.watch.stop(); _ = ch.conn.Close() })
	ctrl := &control{ch.conn, 1}
	step := "config"
	began = time.Now()
	err = loadProfileTraffic(ctx, ctrl, r.Config)
	if err == nil {
		step = "traffic"
		began = time.Now()
		err = p.verify(ctx, r.Listener, timeout)
	} else {
		err = ErrProfileStart
	}
	if !stop() || ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("profile start failed step=%s deadline=%t elapsed_ms=%d", step, errors.Is(err, errProfileDeadline), time.Since(began).Milliseconds())
		}
		ch.close()
		return nil, err
	}
	ch.watch.arm()
	session := &proxySession{control: ctrl, child: ch, done: make(chan error)}
	if p.started != nil {
		p.started(session)
	}
	go func() {
		<-ch.done
		_ = ch.conn.Close()
		close(session.done)
	}()
	return session, nil
}
