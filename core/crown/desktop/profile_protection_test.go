package desktop

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"
)

// All platform effects, including the port probe and guard process, are
// in memory. A real SQLite transaction exercises catalog authorization.
type protectionFixture struct {
	*profileWindow
	b                                                        *protectionPlatform
	grant                                                    connection.GrantStatus
	denied, failStart, failVerify, failRestore, failRecovery bool
	asks, starts, restores, recovers                         int
	done                                                     chan error
	gone                                                     chan struct{}
	lost                                                     chan struct{}
	armed                                                    chan struct{}
	disarmed                                                 chan struct{}
	once                                                     sync.Once
	requestConfig                                            connection.Request
}

func (f *protectionFixture) Check(context.Context) (connection.GrantStatus, error) {
	return f.grant, nil
}
func (f *protectionFixture) Request(context.Context) error {
	f.asks++
	if f.denied {
		return connection.ErrGrantDenied
	}
	f.grant = connection.GrantGranted
	return nil
}
func (f *protectionFixture) Recover(context.Context) error {
	f.recovers++
	if f.failRecovery {
		return errProxyRestore
	}
	return nil
}

type fixtureWatch struct{ f *protectionFixture }

func (w fixtureWatch) Done() <-chan struct{} { return w.f.gone }
func (w fixtureWatch) Verify(context.Context) error {
	if w.f.failVerify {
		return ErrProfilePath
	}
	return nil
}
func (w fixtureWatch) Restore(ctx context.Context) error {
	f := w.f
	f.restores++
	r, err := f.b.journal.Load()
	if err != nil || r == nil || f.failRestore || ctx.Err() != nil {
		return errProxyRestore
	}
	if f.starts > 0 && !f.failStart {
		select {
		case <-f.done:
		default:
			return errProxyRestore
		}
	}
	if f.requestConfig.KillSwitch {
		select {
		case <-f.disarmed:
		default:
			return errProxyRestore
		}
	}
	return nil
}
func (f *protectionFixture) Prepare(context.Context, protectionSettings) (protectionWatch, error) {
	return fixtureWatch{f}, nil
}

func (f *protectionFixture) Done() <-chan error { return f.done }
func (f *protectionFixture) Stop(context.Context) error {
	f.once.Do(func() { close(f.done) })
	return nil
}
func (f *protectionFixture) streamMeasured(ctx context.Context, _ profileCheck, out chan<- profileSample, _ map[string]string, latency uint64) error {
	select {
	case out <- profileSample{latency: latency}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-f.done:
		return ErrProfilePath
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (f *protectionFixture) launch(_ context.Context, r *connection.Request) (protectedSession, error) {
	f.starts++
	f.requestConfig = *r
	if r.KillSwitch {
		select {
		case <-f.armed:
		default:
			return nil, connection.ErrKillSwitch
		}
	}
	if f.failStart {
		return nil, ErrProfileStart
	}
	return f, nil
}

type fixtureGuard struct {
	*bytes.Buffer
	closed chan struct{}
	input  io.WriteCloser
}
type fixtureDisarm struct{ f *protectionFixture }

func (d fixtureDisarm) Write(b []byte) (int, error) {
	var cfg struct {
		TunName string   `json:"tun_name"`
		CIDRs   []string `json:"tun_cidrs"`
	}
	if json.Unmarshal(b, &cfg) != nil || cfg.TunName != "throne-tun" || len(cfg.CIDRs) == 0 {
		return 0, connection.ErrKillSwitch
	}
	close(d.f.armed)
	return len(b), nil
}
func (d fixtureDisarm) Close() error         { close(d.f.disarmed); return nil }
func (g fixtureGuard) Wait() error           { <-g.closed; return nil }
func (g fixtureGuard) Stdin() io.WriteCloser { return g.input }
func (g fixtureGuard) Stdout() io.Reader     { return g.Buffer }
func (f *protectionFixture) Launch(context.Context) (connection.GuardProcess, error) {
	g := fixtureGuard{bytes.NewBufferString("READY\n"), make(chan struct{}), fixtureDisarm{f}}
	go func() {
		select {
		case <-f.disarmed:
		case <-f.lost:
		}
		close(g.closed)
	}()
	return g, nil
}

func newProtectionFixture(t *testing.T) *protectionFixture {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec(freshSchema); err != nil {
		t.Fatal(err)
	}
	opts := freshOptions(false)
	opts.Probe = func(context.Context, connection.Listener) error { return nil }
	src, err := NewLibrarySource(t.Context(), db, []byte(freshPreferences), opts)
	if err != nil {
		t.Fatal(err)
	}
	f := &protectionFixture{done: make(chan error), gone: make(chan struct{}), armed: make(chan struct{}), lost: make(chan struct{}), disarmed: make(chan struct{}), grant: connection.GrantGranted}
	f.b = &protectionPlatform{grant: f, guard: f, canGuard: func() bool { return true }, launch: f.launch, recovery: f, journal: &connection.MemoryJournal{}, probe: func(string, uint16) error { return nil }}
	src.systemDir, src.protection = "synthetic", f.b
	if err := src.openProtection(t.Context()); err != nil {
		t.Fatal(err)
	}
	l, err := src.load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	f.profileWindow = &profileWindow{list: l, source: src}
	f.state.Visible = true
	f.idle()
	importText(t, f.profileWindow, libA+"\n"+libB)
	return f
}
func (f *protectionFixture) edit(t *testing.T, field string) error {
	t.Helper()
	msg := fmt.Sprintf(`{"revision":%q,%s}`, f.protectionView().Revision, field)
	f.protectionCommand(t.Context(), json.RawMessage(msg))
	if f.choiceDone == nil {
		t.Fatalf("no edit for %s (%s)", field, f.protectionIssue)
	}
	r := <-f.choiceDone
	f.finishChoice(r)
	f.protectionSaved(r.err)
	return r.err
}
func (f *protectionFixture) save(t *testing.T, fields ...string) {
	t.Helper()
	for _, field := range fields {
		if err := f.edit(t, field); err != nil {
			t.Fatal(err)
		}
	}
}
func (f *protectionFixture) connect(t *testing.T) (context.CancelFunc, <-chan profileSample, <-chan error) {
	t.Helper()
	op, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	updates, done := make(chan profileSample, 2), make(chan error, 1)
	go func() { done <- f.source.run(op, f.list, updates) }()
	return cancel, updates, done
}
func protectionReceive[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(4 * time.Second):
		t.Fatal("no worker response")
	}
	var z T
	return z
}

func TestProfileProtectionGrantAndEdits(t *testing.T) {
	f := newProtectionFixture(t)
	f.grant = connection.GrantMissing
	f.b.check(t.Context())
	v := f.protectionView()
	if !v.Editable || !v.CanRequest || v.TunAvailable || v.KillAvailable || f.asks != 0 || v.RemoteDNS != "" {
		t.Fatal("bad initial state")
	}
	for _, field := range []string{`"tun":true`, `"kill_switch":true`, `"grant":false`, `"grant":null`, `"mtu":1280`, `"direct_dns":"file:///tmp/secret"`, `"remote_dns":"https://name:pass@example.org/dns-query"`, `"remote_dns":""`, `"remote_dns":null`, `"dns_cache":false,"grant":true`, `"grant":true,"grant":true`, `"core":"/tmp/ThroneCore"`} {
		raw := fmt.Sprintf(`{"revision":%q,%s}`, v.Revision, field)
		f.protectionCommand(t.Context(), json.RawMessage(raw))
		if f.choiceDone != nil || f.asks != 0 {
			t.Fatal("accepted", field)
		}
	}
	f.denied = true
	if !errors.Is(f.edit(t, `"grant":true`), connection.ErrGrantDenied) || f.asks != 1 || f.list.protection.Tun || f.protectionIssue != "denied" {
		t.Fatal("permission denial lost")
	}
	f.denied = false
	f.save(t, `"grant":true`)
	if f.asks != 2 || f.list.protection.Tun || f.starts != 0 || !f.protectionView().TunAvailable {
		t.Fatal("grant changed method")
	}
	f.save(t, `"tun":true`, `"kill_switch":true`)
	f.handle(t.Context(), command{Action: "system"})
	if f.choiceDone != nil || !f.list.protection.KillSwitch {
		t.Fatal("old action downgraded method")
	}
	if _, _, issue := f.protectionView().edit([]byte(fmt.Sprintf(`{"revision":%q,"tun":false}`, f.protectionView().Revision))); issue == "" {
		t.Fatal("implicit guard disable")
	}
	f.source.protection = nil
	if err := f.source.run(t.Context(), f.list, nil); !errors.Is(err, connection.ErrTunUnavailable) {
		t.Fatal(err)
	}
	f.save(t, `"kill_switch":false`, `"tun":false`)
	if f.list.protection.custom() || f.list.system || f.starts != 0 {
		t.Fatal("manual restore failed")
	}
}

func TestProfileProtectionVerifiedSession(t *testing.T) {
	f := newProtectionFixture(t)
	selectFirstFixed(t, f.profileWindow)
	f.save(t, `"remote_dns":"https://9.9.9.9/dns-query"`, `"direct_dns":"1.1.1.1"`, `"dns_cache":false`, `"tun":true`, `"kill_switch":true`, `"ipv6":true`, `"strict_route":true`, `"mtu":1400`)
	// The same protected method must survive a selector change and reload.
	selectAndWait(f.profileWindow, t.Context(), command{Action: "select", Server: serverID("managed:"+routing.AutoChoice().Encode(), 0)})
	list, err := f.source.load(t.Context(), nil)
	if err != nil || list.protection != f.list.protection || list.view.Selection.Effective.Kind != routing.ChoiceAuto {
		t.Fatal("reload", err)
	}
	f.list = list
	cancel, updates, done := f.connect(t)
	if got := protectionReceive(t, updates); got.latency == 0 || got.protectionError != "" {
		t.Fatal("unchecked start")
	}
	r := f.requestConfig
	if !r.KillSwitch || r.Mode != connection.ModeTun || len(r.TunCIDRs) != 2 || r.Listener.Host != listenAddr {
		t.Fatal("protection lost")
	}
	var config struct {
		Route    json.RawMessage
		Inbounds []json.RawMessage
		DNS      struct {
			Final        string
			Servers      []map[string]string
			DisableCache bool `json:"disable_cache"`
		}
		Outbounds []json.RawMessage
	}
	if json.Unmarshal(r.Config, &config) != nil || len(config.Inbounds) != 2 || len(config.Outbounds) != 3 ||
		config.DNS.Final != "dns-remote" || !config.DNS.DisableCache || len(config.DNS.Servers) != 2 ||
		config.DNS.Servers[0]["detour"] != "proxy" || config.DNS.Servers[0]["server"] != "9.9.9.9" ||
		config.DNS.Servers[1]["server"] != "1.1.1.1" {
		t.Fatal("wrong DNS or selector")
	}
	route, e := sjson.UnmarshalExtendedContext[option.RouteOptions](t.Context(), config.Route)
	if e != nil || route.Final != "proxy" || !route.AutoDetectInterface || len(route.Rules) != 2 || route.DefaultDomainResolver.Server != "dns-direct" {
		t.Fatal("route", e)
	}
	var tun option.TunInboundOptions
	if json.Unmarshal(config.Inbounds[1], &tun) != nil || tun.InterfaceName != r.TunName || tun.MTU != 1400 || !tun.AutoRedirect || !tun.StrictRoute || len(tun.Address) != 2 {
		t.Fatal("tun mismatch")
	}
	for i, cidr := range r.TunCIDRs {
		if tun.Address[i].String() != cidr {
			t.Fatal("guard subnet mismatch")
		}
	}
	cancel()
	if !errors.Is(protectionReceive(t, done), context.Canceled) || f.restores != 1 || !f.b.ready() {
		t.Fatal("disconnect")
	}
	if entry, e := f.b.journal.Load(); entry != nil || e != nil {
		t.Fatal("journal not clear")
	}
}

func TestProfileProtectionFailures(t *testing.T) {
	for _, kind := range []string{"start", "verify", "crash", "watch", "guard", "restore"} {
		t.Run(kind, func(t *testing.T) {
			f := newProtectionFixture(t)
			f.save(t, `"tun":true`)
			if kind != "restore" {
				f.save(t, `"kill_switch":true`)
			}
			f.failStart = kind == "start"
			f.failVerify = kind == "verify"
			f.failRestore = kind == "restore"
			cancel, updates, done := f.connect(t)
			if !f.failStart && !f.failVerify {
				if protectionReceive(t, updates).latency == 0 {
					t.Fatal("no verification")
				}
				switch kind {
				case "crash":
					f.once.Do(func() { close(f.done) })
				case "watch":
					close(f.gone)
				case "guard":
					close(f.lost)
				}
			}
			if kind != "restore" {
				warning := protectionReceive(t, updates).protectionError
				if kind == "guard" {
					if warning != "guard_lost" {
						t.Fatal(warning)
					}
					select {
					case <-f.done:
						t.Fatal("guard loss stopped tunnel")
					default:
					}
				} else if warning != "blocked" {
					t.Fatal(warning)
				}
				select {
				case <-f.disarmed:
					t.Fatal("block lifted without disconnect")
				default:
				}
			}
			cancel()
			err := protectionReceive(t, done)
			entry, e := f.b.journal.Load()
			if e != nil || f.restores != 1 || err == nil {
				t.Fatal("cleanup not attempted", err)
			}
			if kind == "restore" {
				if !errors.Is(err, errProxyRestore) || entry == nil || f.b.ready() {
					t.Fatal("forgot incomplete rollback")
				}
				// A fresh owner must verify the interrupted session independently.
				reopened := &protectionPlatform{journal: f.b.journal, recovery: f}
				f.failRecovery = true
				if reopened.recover(t.Context()) == nil {
					t.Fatal("unverified recovery")
				}
				if entry, _ := f.b.journal.Load(); entry == nil {
					t.Fatal("lost recovery record")
				}
				f.failRecovery = false
				if reopened.recover(t.Context()) != nil {
					t.Fatal("verified recovery failed")
				}
			} else if entry != nil || !f.b.ready() {
				t.Fatal("cleanup failed", err)
			}
		})
	}
}

func TestProfileProtectionSnapshot(t *testing.T) {
	f := newProtectionFixture(t)
	original := f.list
	f.save(t, `"remote_dns":"https://8.8.8.8/dns-query"`)
	if !f.list.protection.custom() {
		t.Fatal("explicit remote DNS ignored")
	}
	if _, e := f.source.saveProtection(t.Context(), original, protectionDefaults(), false); !errors.Is(e, catalog.ErrChanged) {
		t.Fatal("lost update")
	}
	f.source.library.options.allowPlan = func(context.Context, []byte) bool { return true }
	if _, e := f.source.load(t.Context(), nil); e == nil {
		t.Fatal("VM accepted outside DNS")
	}
	f.source.library.options.allowPlan = nil
	f.save(t, `"reset_dns":true`, `"tun":true`)
	var raw []byte
	var rev int64
	if f.source.DB.QueryRow(readLibrarySettings).Scan(&rev, &raw) != nil {
		t.Fatal("no prefs")
	}
	if _, e := f.list.protection.listener(raw, false); e == nil {
		t.Fatal("unprotected translation")
	}
	for _, damage := range [][2]string{{`"tun": true`, `"tun": null`}, {`"kill_switch": false`, `"kill_switch": null`}, {`"connection_method": "tun"`, `"connection_method": "proxy_only"`}} {
		bad := bytes.Replace(raw, []byte(damage[0]), []byte(damage[1]), 1)
		if _, _, e := readProtection(bad); e == nil {
			t.Fatal("accepted damaged settings", damage[0])
		}
	}
}
