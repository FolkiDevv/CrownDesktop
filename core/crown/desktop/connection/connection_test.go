package connection

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ThroneCore/internal/capcheck"
)

type events struct {
	mu  sync.Mutex
	log []string
}

func (e *events) add(s string) {
	e.mu.Lock()
	e.log = append(e.log, s)
	e.mu.Unlock()
}

func (e *events) list() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.log...)
}

// fakeProxy is a synthetic OS proxy store.
type fakeProxy struct {
	ev     *events
	mu     sync.Mutex
	values Settings
}

func (p *fakeProxy) Read(context.Context) (Settings, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.values.clone(), nil
}
func (p *fakeProxy) Desired(_ Settings, host string, port uint16) Settings {
	return Settings{"enable": "1", "server": host + ":" + itoa(port)}
}
func (p *fakeProxy) Write(_ context.Context, values Settings, remove []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, v := range values {
		p.values[k] = v
	}
	for _, k := range remove {
		delete(p.values, k)
	}
	if p.ev != nil {
		if values["enable"] == "1" {
			p.ev.add("proxy:apply")
		} else {
			p.ev.add("proxy:restore")
		}
	}
	return nil
}

func itoa(p uint16) string { return fmt.Sprintf("%04d", p) }

func writeFile(path, text string) error { return os.WriteFile(path, []byte(text), 0o600) }

type fakeSession struct {
	ev      *events
	name    string
	done    chan error
	once    sync.Once
	stopErr error
}

func (s *fakeSession) Done() <-chan error { return s.done }
func (s *fakeSession) Stop(context.Context) error {
	s.ev.add("core:stop:" + s.name)
	if s.stopErr != nil {
		return s.stopErr
	}
	s.once.Do(func() { close(s.done) })
	return nil
}

type fakeCore struct {
	ev       *events
	fail     []error
	starts   int
	sessions []*fakeSession
}

func (c *fakeCore) Start(_ context.Context, generation uint64, r *Request) (Session, error) {
	c.starts++
	if len(c.fail) > 0 {
		err := c.fail[0]
		c.fail = c.fail[1:]
		if err != nil {
			c.ev.add("core:fail")
			return nil, err
		}
	}
	s := &fakeSession{ev: c.ev, name: itoa(uint16(c.starts)), done: make(chan error, 1)}
	c.sessions = append(c.sessions, s)
	c.ev.add("core:start:" + s.name)
	return s, nil
}

// fakeGuard speaks the guard's stdin/stdout protocol over pipes.
type fakeGuard struct {
	ev     *events
	answer string // READY or "ERROR privilege no rights"
	lines  []string
	mu     sync.Mutex
}

type fakeGuardProc struct {
	stdinR  *io.PipeReader
	stdinW  *io.PipeWriter
	stdoutR *io.PipeReader
	stdoutW *io.PipeWriter
	exited  chan struct{}
}

func (p *fakeGuardProc) Stdin() io.WriteCloser { return p.stdinW }
func (p *fakeGuardProc) Stdout() io.Reader     { return p.stdoutR }
func (p *fakeGuardProc) Wait() error           { <-p.exited; return nil }

func (g *fakeGuard) Launch(context.Context) (GuardProcess, error) {
	p := &fakeGuardProc{exited: make(chan struct{})}
	p.stdinR, p.stdinW = io.Pipe()
	p.stdoutR, p.stdoutW = io.Pipe()
	go func() {
		reader := bufio.NewReader(p.stdinR)
		line, err := reader.ReadString('\n')
		if err != nil {
			close(p.exited)
			return
		}
		g.mu.Lock()
		g.lines = append(g.lines, strings.TrimSpace(line))
		g.mu.Unlock()
		// guard.Run arms before emitting READY. A pipe reader can already
		// start the core by the time Write returns to this goroutine.
		if g.answer == "READY" {
			g.ev.add("guard:armed")
		}
		_, _ = io.WriteString(p.stdoutW, g.answer+"\n")
		if g.answer != "READY" {
			_ = p.stdoutW.Close()
			close(p.exited)
			return
		}
		_, _ = io.Copy(io.Discard, reader) // EOF: disarm
		g.ev.add("guard:disarmed")
		_ = p.stdoutW.Close()
		close(p.exited)
	}()
	return p, nil
}

type fakeGrant struct {
	status    GrantStatus
	requested int
}

func (g *fakeGrant) Check(context.Context) (GrantStatus, error) { return g.status, nil }
func (g *fakeGrant) Request(context.Context) error {
	g.requested++
	return nil
}

func freePort(string, uint16) error { return nil }

func newTest(t *testing.T) (*Manager, *events, *fakeCore, *fakeProxy, *fakeGuard, *MemoryJournal) {
	t.Helper()
	ev := &events{}
	core := &fakeCore{ev: ev}
	proxy := &fakeProxy{ev: ev, values: Settings{"enable": "0", "server": "user:3128"}}
	g := &fakeGuard{ev: ev, answer: "READY"}
	j := &MemoryJournal{}
	m := New(Config{Core: core, Proxy: proxy, Guard: g, Grant: &fakeGrant{status: GrantGranted}, Journal: j, Probe: freePort})
	return m, ev, core, proxy, g, j
}

func proxyRequest() Request {
	return Request{ProfileID: 1, Mode: ModeSystemProxy, Listener: Listener{Host: "127.0.0.1", Port: 2080}}
}

func TestValidateListenerConstraints(t *testing.T) {
	cases := []struct {
		r    Request
		want error
	}{
		{Request{Mode: ModeProxyOnly, Listener: Listener{Host: "0.0.0.0", Port: 2080}}, ErrInvalidRequest},
		{Request{Mode: ModeProxyOnly, Listener: Listener{Host: "0.0.0.0", Port: 2080, AllowLAN: true}}, ErrLANWithoutAuth},
		{Request{Mode: ModeProxyOnly, Listener: Listener{Host: "0.0.0.0", Port: 2080, AllowLAN: true, Username: "u", Password: "p"}}, nil},
		{Request{Mode: ModeSystemProxy, Listener: Listener{Host: "127.0.0.1", Port: 2080, Username: "u", Password: "p"}}, ErrProxyNeedsNoAuth},
		{Request{Mode: ModeTun, Listener: Listener{Host: "127.0.0.1", Port: 2080}}, ErrInvalidRequest},
		{Request{Mode: "vpn", Listener: Listener{Host: "127.0.0.1", Port: 2080}}, ErrInvalidRequest},
		{Request{Mode: ModeProxyOnly, Listener: Listener{Host: "127.0.0.1"}}, ErrInvalidRequest},
	}
	for i, c := range cases {
		err := c.r.Validate()
		if (c.want == nil) != (err == nil) || (c.want != nil && !errors.Is(err, c.want)) {
			t.Errorf("case %d: got %v, want %v", i, err, c.want)
		}
	}
}

func TestRestoreKeepsInterveningChange(t *testing.T) {
	proxy := &fakeProxy{values: Settings{"enable": "0", "server": "user:3128"}}
	j := &MemoryJournal{}
	record := &Record{}
	ctx := context.Background()
	if err := applyProxy(ctx, proxy, j, record, "127.0.0.1", 2080); err != nil {
		t.Fatal(err)
	}
	saved, _ := j.Load()
	if saved.Proxy == nil || saved.Proxy.Before["server"] != "user:3128" {
		t.Fatalf("journal must hold the user's values before the write: %+v", saved)
	}
	// Another program changes the server meanwhile.
	proxy.values["server"] = "other:8080"
	result, err := restoreProxy(ctx, proxy, j, record)
	if err != nil {
		t.Fatal(err)
	}
	if proxy.values["enable"] != "0" || proxy.values["server"] != "other:8080" {
		t.Fatalf("got %v", proxy.values)
	}
	if len(result.Kept) != 1 || result.Kept[0] != "server" {
		t.Fatalf("kept %v", result.Kept)
	}
}

func TestSecondApplyKeepsUserValues(t *testing.T) {
	proxy := &fakeProxy{values: Settings{"enable": "0"}}
	j := &MemoryJournal{}
	record := &Record{}
	ctx := context.Background()
	_ = applyProxy(ctx, proxy, j, record, "127.0.0.1", 2080)
	_ = applyProxy(ctx, proxy, j, record, "127.0.0.1", 2090)
	if _, err := restoreProxy(ctx, proxy, j, record); err != nil {
		t.Fatal(err)
	}
	if _, has := proxy.values["server"]; has || proxy.values["enable"] != "0" {
		t.Fatalf("got %v", proxy.values)
	}
}

func TestRecoverAfterProcessDeath(t *testing.T) {
	ctx := context.Background()
	journal := &FileJournal{Path: filepath.Join(t.TempDir(), "state", "connection.json")}
	proxy := &fakeProxy{values: Settings{"enable": "0", "server": "user:3128"}}
	record := &Record{Generation: 7, CoreStarted: true}
	if err := applyProxy(ctx, proxy, journal, record, "127.0.0.1", 2080); err != nil {
		t.Fatal(err)
	}
	// The process dies here. A new one starts with the same journal.
	cleaned := false
	m := New(Config{Proxy: proxy, Journal: journal, Cleanup: func(context.Context) error { cleaned = true; return nil }})
	if _, err := m.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if proxy.values["enable"] != "0" || proxy.values["server"] != "user:3128" || !cleaned {
		t.Fatalf("not recovered: %v cleaned=%v", proxy.values, cleaned)
	}
	if r, err := journal.Load(); err != nil || r != nil {
		t.Fatalf("journal left: %v %v", r, err)
	}
	if m.gen < 7 {
		t.Fatal("generation must not go back")
	}
}

func TestDamagedJournalIsAnError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	if err := writeFile(path, "{"); err != nil {
		t.Fatal(err)
	}
	if _, err := (&FileJournal{Path: path}).Load(); err == nil {
		t.Fatal("a damaged journal must not read as empty")
	}
}

func TestKillSwitchOrdering(t *testing.T) {
	m, ev, _, proxy, g, j := newTest(t)
	r := proxyRequest()
	r.KillSwitch = true
	if err := m.Connect(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if err := m.Disconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{"guard:armed", "core:start:0001", "proxy:apply", "proxy:restore", "core:stop:0001", "guard:disarmed"}
	if got := ev.list(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order\n got %v\nwant %v", got, want)
	}
	if !strings.Contains(g.lines[0], `"allow_lan":false`) {
		t.Fatalf("guard config %s", g.lines[0])
	}
	if proxy.values["server"] != "user:3128" {
		t.Fatal("proxy not restored")
	}
	if r, _ := j.Load(); r != nil {
		t.Fatal("journal must be empty after a clean stop")
	}
}

func TestStopFailureKeepsGuardAndRecoveryRecord(t *testing.T) {
	m, _, core, _, _, j := newTest(t)
	r := proxyRequest()
	r.KillSwitch = true
	if err := m.Connect(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	session := core.sessions[0]
	failure := errors.New("stop not confirmed")
	session.stopErr = failure
	if err := m.Disconnect(t.Context()); !errors.Is(err, failure) {
		t.Fatalf("stop: %v", err)
	}
	if s := m.Status(); s.Phase != PhaseFailed || !s.GuardArmed {
		t.Fatalf("wrong status: %+v", s)
	}
	if record, err := j.Load(); err != nil || record == nil || !record.CoreStarted || !record.GuardArmed {
		t.Fatalf("lost journal: %v", err)
	}
	if err := m.Connect(t.Context(), r); !errors.Is(err, failure) || core.starts != 1 {
		t.Fatal("second core started while first owned the port")
	}
	session.stopErr = nil
	if err := m.Disconnect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s := m.Status(); s.Phase != PhaseIdle || s.GuardArmed || s.GuardLost {
		t.Fatalf("wrong final status: %+v", s)
	}
}

func TestLostGuardCannotClaimBlockedState(t *testing.T) {
	m, _, core, _, _, _ := newTest(t)
	r := proxyRequest()
	r.KillSwitch = true
	changes := make(chan Status, 24)
	m.cfg.OnChange = func(s Status) { changes <- s }
	if err := m.Connect(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	defer m.Disconnect(t.Context())
	g := m.guard
	core.sessions[0].done <- errors.New("lost core")
	wait := func(phase Phase) Status {
		t.Helper()
		stop := time.After(2 * time.Second)
		for {
			select {
			case s := <-changes:
				if s.Phase == phase {
					return s
				}
			case <-stop:
				t.Fatalf("expected %s, have %s", phase, m.Status().Phase)
			}
		}
	}
	wait(PhaseBlocked)
	if !g.disarm(time.Second) {
		t.Fatal("simulated guard did not exit")
	}
	if s := wait(PhaseFailed); s.GuardArmed || !s.GuardLost || !errors.Is(s.Err, ErrKillSwitch) {
		t.Fatalf("false protection: %+v", s)
	}
}

func TestStatusDoesNotExposeConfigOrCredentials(t *testing.T) {
	m, _, _, _, _, _ := newTest(t)
	r := proxyRequest()
	r.Mode = ModeProxyOnly
	r.Config = []byte("secret")
	r.Listener.Username, r.Listener.Password = "user", "pass"
	if err := m.Connect(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	defer m.Disconnect(t.Context())
	d := m.Status().Desired
	if d == nil || d.Listener.Username != "" || d.Listener.Password != "" || d.Config != nil {
		t.Fatal("connection credentials in status")
	}
	d.ProfileID = 99
	if m.Status().Desired.ProfileID != r.ProfileID {
		t.Fatal("snapshot mutated manager")
	}
}

func TestGuardErrorFailsClosed(t *testing.T) {
	m, ev, core, proxy, g, _ := newTest(t)
	g.answer = "ERROR privilege the guard needs administrator rights"
	r := proxyRequest()
	r.KillSwitch = true
	err := m.Connect(context.Background(), r)
	var guardErr *GuardError
	if !errors.Is(err, ErrKillSwitch) || core.starts != 0 || proxy.values["enable"] != "0" {
		t.Fatalf("err=%v starts=%d events=%v", err, core.starts, ev.list())
	}
	_ = guardErr
}

func TestTunUnavailableNeedsUserDecision(t *testing.T) {
	m, _, core, proxy, _, _ := newTest(t)
	grant := &fakeGrant{status: GrantStale}
	m.cfg.Grant = grant
	r := Request{Mode: ModeTun, TunName: "crown-tun", Listener: Listener{Host: "127.0.0.1", Port: 2080}}
	err := m.Connect(context.Background(), r)
	if !errors.Is(err, ErrTunUnavailable) || core.starts != 0 || grant.requested != 0 {
		t.Fatalf("err=%v starts=%d requested=%d", err, core.starts, grant.requested)
	}
	if proxy.values["enable"] != "0" {
		t.Fatal("no fallback to the system proxy")
	}
	if s := m.Status(); s.Phase != PhaseFailed || s.Mode != ModeTun {
		t.Fatalf("status %+v", s)
	}
}

func TestRequestGrantRechecks(t *testing.T) {
	grant := &fakeGrant{status: GrantStale}
	if _, err := RequestGrant(context.Background(), grant); !errors.Is(err, ErrTunUnavailable) || grant.requested != 1 {
		t.Fatalf("a request that granted nothing must fail: %v", err)
	}
}

func TestCoreLossWithKillSwitchBlocks(t *testing.T) {
	m, ev, core, proxy, _, _ := newTest(t)
	r := proxyRequest()
	r.KillSwitch = true
	changes := make(chan Status, 16)
	m.cfg.OnChange = func(s Status) { changes <- s }
	if err := m.Connect(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	core.sessions[0].done <- errors.New("crash")
	deadline := time.After(2 * time.Second)
	for {
		select {
		case s := <-changes:
			if s.Phase == PhaseBlocked {
				if proxy.values["enable"] != "0" || !s.GuardArmed {
					t.Fatalf("status %+v proxy %v", s, proxy.values)
				}
				for _, e := range ev.list() {
					if e == "guard:disarmed" {
						t.Fatal("the guard must keep blocking after the core is lost")
					}
				}
				_ = m.Disconnect(context.Background())
				return
			}
		case <-deadline:
			t.Fatalf("no blocked state: %v", ev.list())
		}
	}
}

func TestLateDeathOfOldCoreIsIgnored(t *testing.T) {
	m, _, core, _, _, _ := newTest(t)
	r := proxyRequest()
	if err := m.Connect(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	r.ProfileID = 2
	if err := m.Connect(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	old := core.sessions[0]
	select {
	case <-old.done:
	default:
		t.Fatal("the old core must be stopped before the new one starts")
	}
	time.Sleep(50 * time.Millisecond)
	if s := m.Status(); s.Phase != PhaseConnected || s.ProfileID != 2 {
		t.Fatalf("status %+v", s)
	}
	_ = m.Disconnect(context.Background())
}

func TestBoundedRetriesAndAuth(t *testing.T) {
	m, _, core, _, _, _ := newTest(t)
	m.cfg.Retries = 2
	boom := errors.New("boom")
	core.fail = []error{boom, boom, boom, boom}
	if err := m.Connect(context.Background(), proxyRequest()); !errors.Is(err, boom) || core.starts != 3 {
		t.Fatalf("err=%v starts=%d", err, core.starts)
	}
	core.starts, core.fail = 0, []error{ErrNeedsAuth}
	if err := m.Connect(context.Background(), proxyRequest()); !errors.Is(err, ErrNeedsAuth) || core.starts != 1 {
		t.Fatalf("err=%v starts=%d", err, core.starts)
	}
	if s := m.Status(); s.Phase != PhaseAuth {
		t.Fatalf("phase %s", s.Phase)
	}
}

func TestBusyPortFails(t *testing.T) {
	m, _, core, _, _, _ := newTest(t)
	m.cfg.Probe = func(string, uint16) error { return ErrPortBusy }
	if err := m.Connect(context.Background(), proxyRequest()); !errors.Is(err, ErrPortBusy) || core.starts != 0 {
		t.Fatalf("err=%v", err)
	}
}

func TestSupersededStartIsDropped(t *testing.T) {
	m, _, _, _, _, _ := newTest(t)
	blocking := &blockingCore{release: make(chan struct{}), started: make(chan struct{})}
	m.cfg.Core = blocking
	errs := make(chan error, 1)
	go func() { errs <- m.Connect(context.Background(), proxyRequest()) }()
	<-blocking.started
	go func() { _ = m.Disconnect(context.Background()) }()
	if err := <-errs; !errors.Is(err, ErrSuperseded) && !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	time.Sleep(20 * time.Millisecond)
	if s := m.Status(); s.Phase != PhaseIdle {
		t.Fatalf("status %+v", s)
	}
}

func TestSupersededStartKeepsSessionUntilStopConfirmed(t *testing.T) {
	m, ev, core, _, _, j := newTest(t)
	failure := errors.New("stop not confirmed")
	late := &fakeSession{ev: ev, done: make(chan error), stopErr: failure}
	blocking := &blockingCore{started: make(chan struct{}), late: late}
	m.cfg.Core = blocking
	r := proxyRequest()
	r.KillSwitch = true
	errs := make(chan error, 1)
	go func() { errs <- m.Connect(t.Context(), r) }()
	<-blocking.started
	m.Supersede()
	if err := <-errs; !errors.Is(err, ErrSuperseded) || !errors.Is(err, failure) {
		t.Fatalf("late start did not report both supersession and stop failure: %v", err)
	}
	m.cfg.Core = core
	if err := m.Connect(t.Context(), r); !errors.Is(err, failure) || core.starts != 0 {
		t.Fatalf("replacement while late core still running: %v, starts %d", err, core.starts)
	}
	if err := m.Disconnect(t.Context()); !errors.Is(err, failure) {
		t.Fatalf("disconnect: %v", err)
	}
	if rec, err := j.Load(); err != nil || rec == nil || !rec.CoreStarted || !rec.GuardArmed || !m.protected() {
		t.Fatalf("lost guard or recovery record: %+v, %v", rec, err)
	}
	late.stopErr = nil
	if err := m.Disconnect(t.Context()); err != nil || m.protected() {
		t.Fatalf("retry: %v", err)
	}
	if rec, err := j.Load(); err != nil || rec != nil {
		t.Fatalf("journal after stop: %+v, %v", rec, err)
	}
}

type blockingCore struct {
	release, started chan struct{}
	late             Session
}

func (b *blockingCore) Start(ctx context.Context, _ uint64, _ *Request) (Session, error) {
	close(b.started)
	<-ctx.Done()
	if b.late != nil {
		return b.late, nil
	}
	return nil, ctx.Err()
}

type fakeWindows struct {
	task    bool
	taskErr error
	readErr error
	files   map[string][]byte
	stamp   map[string]FileStamp
}

func (f *fakeWindows) TaskExists(string) (bool, error) { return f.task, f.taskErr }
func (f *fakeWindows) ReadFile(p string) ([]byte, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	if b, ok := f.files[p]; ok {
		return b, nil
	}
	return nil, fs.ErrNotExist
}
func (f *fakeWindows) Stamp(p string) (FileStamp, bool) { s, ok := f.stamp[p]; return s, ok }
func (f *fakeWindows) verifyGrant(context.Context, WindowsInstall) (GrantStatus, error) {
	return GrantGranted, nil
}
func (f *fakeWindows) Elevate(context.Context, string, ...string) error {
	return ErrGrantDenied
}

func TestWindowsGrant(t *testing.T) {
	install := WindowsInstall{GUI: `C:\Apps\Crown\Crown.exe`, Core: `C:\Apps\Crown\ThroneCore.exe`, SID: "S-1-5-21-1", Base: `C:\Program Files\Throne Core`}
	dir := install.GrantDir()
	sys := &fakeWindows{files: map[string][]byte{}, stamp: map[string]FileStamp{install.Core: {100, 5}}}
	g := &WindowsGrant{Install: install, System: sys}
	ctx := context.Background()
	if s, err := g.Check(ctx); s != GrantMissing || err != nil {
		t.Fatalf("no task, no record: %s %v", s, err)
	}
	sys.taskErr = fs.ErrPermission
	if s, err := g.Check(ctx); s != GrantUnsupported || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("task unreadable: %s %v", s, err)
	}
	sys.taskErr, sys.readErr = nil, fs.ErrPermission
	if s, err := g.Check(ctx); s != GrantUnsupported || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("record unreadable: %s %v", s, err)
	}
	sys.readErr = nil
	sys.task = true
	if s, _ := g.Check(ctx); s != GrantStale {
		t.Fatalf("task without record: %s", s)
	}
	path := filepath.Join(dir, "grant.json")
	const record = `{"gui":"C:\\Apps\\Crown\\Crown.exe","sid":"S-1-5-21-1","core":"C:\\Apps\\Crown\\ThroneCore.exe","size":100,"mtime":5}`
	sys.files[path] = []byte(record)
	sys.task = false
	if s, err := g.Check(ctx); s != GrantStale || err != nil {
		t.Fatalf("record without task: %s %v", s, err)
	}
	sys.task = true
	if s, err := g.Check(ctx); s != GrantStale || err != nil {
		t.Fatalf("missing copy: %s %v", s, err)
	}
	sys.stamp[filepath.Join(dir, "ThroneCore.exe")] = FileStamp{100, 5}
	g.System = struct{ WindowsSystem }{sys} // expose only the name and stamps
	if s, err := g.Check(ctx); s != GrantUnsupported || !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unverified task: %s %v", s, err)
	}
	g.System = sys
	if s, _ := g.Check(ctx); s != GrantGranted {
		t.Fatalf("current grant: %s", s)
	}
	for _, invalid := range []string{
		"{", record + strings.Repeat(" ", grantRecordLimit),
		strings.Replace(record, "S-1-5-21-1", "S-1-5-21-2", 1),
		strings.Replace(record, "Crown.exe", "CrownUI.exe", 1),
		strings.Replace(record, "ThroneCore.exe", "other.exe", 1),
		strings.Replace(record, `"mtime":5`, `"mtime":6`, 1),
	} {
		sys.files[path] = []byte(invalid)
		if s, err := g.Check(ctx); s != GrantStale || err != nil {
			t.Fatalf("invalid record: %s %v", s, err)
		}
	}
	dll := filepath.Join(filepath.Dir(install.Core), "libcronet.dll")
	copyDLL := filepath.Join(dir, "libcronet.dll")
	sys.files[path] = []byte(strings.TrimSuffix(record, "}") + `,"cronet_size":40,"cronet_mtime":7}`)
	sys.stamp[dll] = FileStamp{40, 7}
	if s, _ := g.Check(ctx); s != GrantStale {
		t.Fatalf("missing DLL copy: %s", s)
	}
	sys.stamp[copyDLL] = FileStamp{40, 10}
	if s, err := g.Check(ctx); s != GrantGranted || err != nil {
		t.Fatalf("current DLL with independent copy timestamp: %s %v", s, err)
	}
	sys.stamp[dll] = FileStamp{40, 8}
	if s, _ := g.Check(ctx); s != GrantStale {
		t.Fatalf("updated DLL: %s", s)
	}
	delete(sys.stamp, dll)
	sys.files[path] = []byte(record)
	if s, _ := g.Check(ctx); s != GrantStale {
		t.Fatalf("orphaned DLL copy: %s", s)
	}
	delete(sys.stamp, copyDLL)
	sys.stamp[install.Core] = FileStamp{101, 6} // an update replaced the core
	if s, _ := g.Check(ctx); s != GrantStale {
		t.Fatalf("updated core: %s", s)
	}
	if _, err := RequestGrant(ctx, g); !errors.Is(err, ErrGrantDenied) {
		t.Fatalf("UAC refusal: %v", err)
	}
	if !strings.HasPrefix(install.TaskName(), "Throne Core ") || len(install.TaskName()) != len("Throne Core ")+8 {
		t.Fatalf("task name %q", install.TaskName())
	}
}

func TestUnixGrant(t *testing.T) {
	yes, no := true, false
	report := func(c capcheck.Check) CoreCheck {
		return func(context.Context) (capcheck.Check, error) { return c, nil }
	}
	ctx := context.Background()
	cases := []struct {
		goos  string
		check capcheck.Check
		want  GrantStatus
	}{
		{"linux", capcheck.Check{Result: capcheck.Result{TunDevice: &yes, NetAdmin: &yes, TunPrivilege: &yes}}, GrantGranted},
		{"linux", capcheck.Check{Result: capcheck.Result{TunDevice: &yes, NetAdmin: &no, TunPrivilege: &no}, Euid: 1000}, GrantMissing},
		{"linux", capcheck.Check{Result: capcheck.Result{TunDevice: &no, NetAdmin: &yes, TunPrivilege: &yes}, Euid: 0, Setuid: true}, GrantUnsupported},
		{"darwin", capcheck.Check{Euid: 0}, GrantGranted},
		{"darwin", capcheck.Check{Euid: 501}, GrantMissing},
		{"windows", capcheck.Check{}, GrantUnsupported},
	}
	for i, c := range cases {
		got, _ := (&UnixGrant{GOOS: c.goos, Report: report(c.check)}).Check(ctx)
		if got != c.want {
			t.Errorf("case %d: %s, want %s", i, got, c.want)
		}
	}
	denied := &fakeRunner{err: &ExitError{Name: "pkexec", Code: 126}}
	if err := (&UnixGrant{GOOS: "linux", Core: "/opt/crown/ThroneCore", Runner: denied}).Request(ctx); !errors.Is(err, ErrGrantDenied) {
		t.Fatalf("pkexec dismissed: %v", err)
	}
	if err := (&UnixGrant{GOOS: "linux", Core: "relative/ThroneCore", Runner: denied}).Request(ctx); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("relative core path: %v", err)
	}
}

func TestLinuxTunGrantReport(t *testing.T) {
	for _, tc := range []struct {
		name string
		line string
		want GrantStatus
	}{
		{"legacy", `{"euid":1000,"tun_device":true,"net_admin":true}`, GrantUnsupported},
		{"legacy root", `{"euid":0,"tun_device":true,"net_admin":true}`, GrantUnsupported},
		{"unknown", `{"euid":1000,"tun_device":true,"net_admin":true,"tun_privilege":null}`, GrantUnsupported},
		{"partial", `{"euid":1000,"tun_device":true,"net_admin":true,"tun_privilege":false}`, GrantMissing},
		{"full", `{"euid":1000,"tun_device":true,"net_admin":true,"tun_privilege":true,"kill_switch_privilege":false}`, GrantGranted},
		{"no device", `{"euid":1000,"tun_device":false,"net_admin":true,"tun_privilege":true}`, GrantUnsupported},
		{"no admin", `{"euid":0,"tun_device":true,"net_admin":false,"tun_privilege":true}`, GrantUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := &fakeRunner{out: map[string]string{"ThroneCore --check": tc.line}}
			grant := UnixGrant{GOOS: "linux", Report: RunCoreCheck(runner, "ThroneCore")}
			if got, err := grant.Check(t.Context()); err != nil || got != tc.want {
				t.Fatalf("got %s, %v, want %s", got, err, tc.want)
			}
		})
	}
}

type fakeRunner struct {
	err   error
	out   map[string]string
	calls []string
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if f.err != nil {
		return "", f.err
	}
	return f.out[call], nil
}

func TestGnomeWriteOrder(t *testing.T) {
	r := &fakeRunner{}
	g := &GnomeProxy{Runner: r}
	ctx := context.Background()
	if err := g.Write(ctx, g.Desired(nil, "127.0.0.1", 2080), nil); err != nil {
		t.Fatal(err)
	}
	if last := r.calls[len(r.calls)-1]; last != "gsettings set org.gnome.system.proxy mode 'manual'" {
		t.Fatalf("mode must go last when switching on: %s", last)
	}
	r.calls = nil
	_ = g.Write(ctx, Settings{"org.gnome.system.proxy mode": "'none'", "org.gnome.system.proxy.http port": "0"}, nil)
	if r.calls[0] != "gsettings set org.gnome.system.proxy mode 'none'" {
		t.Fatalf("mode must go first when switching off: %v", r.calls)
	}
}

func TestMacProxyParse(t *testing.T) {
	r := &fakeRunner{out: map[string]string{
		"/usr/sbin/networksetup -listallnetworkservices":      "An asterisk (*) denotes that a network service is disabled.\nWi-Fi\n*Bluetooth PAN\n",
		"/usr/sbin/networksetup -getwebproxy Wi-Fi":           "Enabled: No\nServer: \nPort: 0\nAuthenticated Proxy Enabled: 0\n",
		"/usr/sbin/networksetup -getsecurewebproxy Wi-Fi":     "Enabled: Yes\nServer: corp\nPort: 3128\n",
		"/usr/sbin/networksetup -getsocksfirewallproxy Wi-Fi": "Enabled: No\nServer: \nPort: 0\n",
	}}
	m := &MacProxy{Runner: r}
	got, err := m.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got["Wi-Fi\x00secureweb"] != "on corp 3128" || got["Wi-Fi\x00web"] != "off - 0" {
		t.Fatalf("got %q", got)
	}
}

type fakeInternet struct {
	values map[string]string
	order  []string
}

func (f *fakeInternet) Get(n string) (string, bool, error) { v, ok := f.values[n]; return v, ok, nil }
func (f *fakeInternet) Set(n, v string) error {
	f.values[n] = v
	f.order = append(f.order, n+"="+v)
	return nil
}
func (f *fakeInternet) Delete(n string) error {
	delete(f.values, n)
	f.order = append(f.order, "-"+n)
	return nil
}
func (f *fakeInternet) Notify() error { f.order = append(f.order, "notify"); return nil }

func TestWindowsProxyRoundTrip(t *testing.T) {
	inet := &fakeInternet{values: map[string]string{"ProxyEnable": "0", "ProxyOverride": "*.corp"}}
	w := &WindowsProxy{Settings: inet}
	j := &MemoryJournal{}
	record := &Record{}
	ctx := context.Background()
	if err := applyProxy(ctx, w, j, record, "127.0.0.1", 2080); err != nil {
		t.Fatal(err)
	}
	if inet.values["ProxyServer"] != "http://127.0.0.1:2080" || inet.values["ProxyOverride"] != "*.corp;<local>" {
		t.Fatalf("applied %v", inet.values)
	}
	if inet.order[len(inet.order)-2] != "ProxyEnable=1" {
		t.Fatalf("ProxyEnable must be written last: %v", inet.order)
	}
	if _, err := restoreProxy(ctx, w, j, record); err != nil {
		t.Fatal(err)
	}
	if inet.values["ProxyEnable"] != "0" || inet.values["ProxyOverride"] != "*.corp" {
		t.Fatalf("restored %v", inet.values)
	}
	if _, has := inet.values["ProxyServer"]; has {
		t.Fatal("ProxyServer did not exist before")
	}
}
