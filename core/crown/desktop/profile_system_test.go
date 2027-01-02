package desktop

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
)

func TestProfileSystemMethod(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	path := filepath.Join(dir, "library.sqlite")
	w := libraryFixture(t, path, "")
	selectAndWait(w, ctx, command{Action: "system"})
	if w.list.system || w.state.Scope != scopeProxy {
		t.Fatal("unavailable mode accepted")
	}
	w.source.systemDir = dir
	w.idle()
	stale := w.list
	if w.state.Scope != "manual" {
		t.Fatal("unsafe default")
	}
	selectAndWait(w, ctx, command{Action: "system"})
	if !w.list.system || w.state.Scope != "system" || w.state.Error != "" {
		t.Fatal("empty list change", w.state.Error)
	}
	if _, err := w.source.load(ctx, &profileChange{current: &stale, method: connection.ModeProxyOnly}); !errors.Is(err, catalog.ErrChanged) {
		t.Fatal("stale method replaced preference", err)
	}
	importText(t, w, libA)
	if !w.list.system || w.list.label != "DE" || w.list.port == 0 {
		t.Fatal("import lost preference")
	}
	w.cancel = func() {}
	selectAndWait(w, ctx, command{Action: "manual"})
	w.cancel = nil
	if !w.list.system {
		t.Fatal("changed while connected")
	}
	fresh, err := w.source.load(ctx, nil)
	if err != nil || !fresh.system || fresh.label != "DE" {
		t.Fatal("method not saved", err)
	}
	selectAndWait(w, ctx, command{Action: "manual"})
	fresh, err = w.source.load(ctx, nil)
	if err != nil || fresh.system || w.state.Scope != "manual" || fresh.label != "DE" {
		t.Fatal("manual preference not restored", err)
	}
	if _, err = os.Stat(filepath.Join(dir, "proxy.json")); !os.IsNotExist(err) {
		t.Fatal("settings edit touched proxy")
	}
}

func TestProfileSystemCommand(t *testing.T) {
	for _, s := range []string{"manual", "system"} {
		wire := `{"id":2,"action":"` + s + `"}`
		c, err := profileCommand(wire, 1, 4, true)
		if err != nil || c.Action != s || c.ID != 2 {
			t.Fatal(s)
		}
		for _, bad := range []struct {
			line    string
			last    uint64
			version int
			stream  bool
		}{
			{wire, 1, 3, true}, {wire, 1, 4, false}, {wire, 0, 4, true}, {wire, 2, 4, true}, {wire + "{}", 1, 4, true},
			{`{"id":2,"action":"system","server":"x"}`, 1, 4, true},
			{`{"id":2,"action":"manual","action":"system"}`, 1, 4, true},
			{`{"id":2,"Action":"system"}`, 1, 4, true},
		} {
			if _, e := profileCommand(bad.line, bad.last, bad.version, bad.stream); e == nil {
				t.Fatal("unexpected method", bad)
			}
		}
	}
	for _, raw := range []string{`{}`, `{"connection_method":"vpn"}`, `{"connection_method":"system_proxy","connection_method":"proxy_only"}`} {
		if _, e := profileMethod([]byte(raw)); e == nil {
			t.Fatal("unsupported method")
		}
	}
}

type trialRegistry struct {
	data   connection.Settings
	ignore bool
	writes int
}

func (r *trialRegistry) Get(k string) (string, bool, error) { v, ok := r.data[k]; return v, ok, nil }
func (r *trialRegistry) Set(k, v string) error {
	r.writes++
	if !r.ignore {
		r.data[k] = v
	}
	return nil
}
func (r *trialRegistry) Delete(k string) error {
	r.writes++
	if !r.ignore {
		delete(r.data, k)
	}
	return nil
}
func (*trialRegistry) Notify() error { return nil }

func TestProfileSystemJournal(t *testing.T) {
	ctx := t.Context()
	for _, override := range []string{"", "localhost", "<LOCAL>;host"} {
		dir := t.TempDir()
		sys := librarySystem(dir, true)
		settings := &trialRegistry{data: connection.Settings{"ProxyEnable": "0"}}
		if override != "" {
			settings.data["ProxyOverride"] = override
		}
		sys.backend = &verifiedProxy{ProxyBackend: &connection.WindowsProxy{Settings: settings}}
		before := maps.Clone(settings.data)
		want := sys.backend.Desired(before, listenAddr, 2080)
		old := maps.Clone(before)
		for k := range old {
			if _, ok := want[k]; !ok {
				delete(old, k)
			}
		}
		rec := &connection.Record{Generation: 1, Mode: connection.ModeSystemProxy, Proxy: &connection.ProxyRecord{Before: old, Applied: want}}
		maps.Copy(settings.data, want)
		want["ProxyServer"] = "http://other.test:8080"
		if sys.journal.Save(rec) != nil || sys.restore(ctx) == nil || settings.writes != 0 {
			t.Fatal("invalid endpoint accepted")
		}
		want["ProxyServer"] = settings.data["ProxyServer"]
		if sys.journal.Save(rec) != nil {
			t.Fatal("save")
		}
		settings.ignore = true
		if e := sys.restore(ctx); e == nil {
			t.Fatal("silently failed restore accepted")
		}
		settings.ignore = false
		if e := sys.restore(ctx); e != nil || !maps.Equal(settings.data, before) {
			t.Fatal("retry failed", e, override)
		}
		if r, e := sys.journal.Load(); e != nil || r != nil {
			t.Fatal("journal remains")
		}
		settings.data["AutoConfigURL"] = "http://auto.test"
		if !errors.Is(proxyPreflight(ctx, sys.backend.ProxyBackend, before), errSystemProxy) {
			t.Fatal("automatic proxy overwritten")
		}
	}
}

func TestProfileSystemLock(t *testing.T) {
	dir := t.TempDir()
	if os.Chmod(dir, 0700) != nil {
		t.Fatal("permissions")
	}
	f, err := lockProxy(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := recoverLibraryProxy(ctx, dir); !errors.Is(err, errProxyRestore) {
		t.Fatal("conflicting recovery permitted", err)
	}
}

// Cancellation after one field changed is different from cancelling
// before launch. The fresh cleanup context must be able to undo that field.
type interruptedProxy struct {
	*connection.WindowsProxy
	cancel context.CancelFunc
}

func (p *interruptedProxy) Write(ctx context.Context, v connection.Settings, remove []string) error {
	if p.cancel != nil {
		if err := p.Settings.Set("ProxyServer", v["ProxyServer"]); err != nil {
			return err
		}
		p.cancel()
		p.cancel = nil
		return ctx.Err()
	}
	return p.WindowsProxy.Write(ctx, v, remove)
}

type testProxyCore struct{ done chan error }

func (s *testProxyCore) Start(context.Context, uint64, *connection.Request) (connection.Session, error) {
	return s, nil
}
func (s *testProxyCore) Stop(context.Context) error { close(s.done); return nil }
func (s *testProxyCore) Done() <-chan error         { return s.done }

func TestProfileSystemInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	sys := librarySystem(t.TempDir(), true)
	initial := connection.Settings{"ProxyEnable": "1", "ProxyServer": "old.example.test:5678", "ProxyOverride": "<local>"}
	reg := &trialRegistry{data: maps.Clone(initial)}
	sys.backend = &verifiedProxy{ProxyBackend: &interruptedProxy{&connection.WindowsProxy{Settings: reg}, cancel}}
	core := &testProxyCore{done: make(chan error)}
	manager := connection.New(connection.Config{Core: core, Proxy: sys.backend, Journal: sys.journal, Probe: func(string, uint16) error { return nil }})
	r := connection.Request{ProfileID: 1, Mode: connection.ModeSystemProxy, Listener: connection.Listener{Host: listenAddr, Port: 2080}}
	if manager.Connect(ctx, r) == nil || ctx.Err() == nil || reg.writes != 2 || !maps.Equal(reg.data, initial) {
		t.Fatal("interrupted apply did not roll back", reg.writes)
	}
	select {
	case <-core.done:
	default:
		t.Fatal("core still running")
	}
	if record, e := sys.journal.Load(); e != nil || record != nil {
		t.Fatal("journal remains")
	}
}

type testReadProxy func(context.Context, string, ...string) (string, error)

func (fn testReadProxy) Run(ctx context.Context, tool string, args ...string) (string, error) {
	return fn(ctx, tool, args...)
}

func TestProfileSystemRead(t *testing.T) {
	t.Setenv("DCONF_PROFILE", "")
	t.Setenv("GSETTINGS_BACKEND", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	ctx := t.Context()
	g := &connection.GnomeProxy{Tool: "fake"}
	keys := g.Desired(nil, listenAddr, 2080)
	for _, fail := range []string{"", "host", "auth", "mode", "xdg"} {
		t.Setenv("XDG_CONFIG_HOME", "")
		if fail == "xdg" {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		}
		g.Runner = testReadProxy(func(_ context.Context, tool string, args ...string) (string, error) {
			if tool != "fake" || len(args) != 3 || args[0] != "get" {
				return "", errSystemProxy
			}
			if args[2] == "use-authentication" {
				if fail == "auth" {
					return "true", nil
				}
				return "false", nil
			}
			if args[2] == "host" && fail == "host" {
				return "", errSystemProxy
			}
			if args[2] == "mode" && fail == "mode" {
				return "'auto'", nil
			}
			return keys[args[1]+" "+args[2]] + "\n", nil
		})
		proxy := &verifiedProxy{ProxyBackend: g, prepare: true}
		data, e := proxy.Read(ctx)
		if (fail == "") != (e == nil) || (e == nil && !maps.Equal(data, keys)) {
			t.Fatal(fail, e)
		}
	}
	for _, fail := range []string{"", "-getwebproxy", "-getautoproxyurl", "-getproxyautodiscovery", "-getsocksfirewallproxy", "-getsecurewebproxy"} {
		m := &connection.MacProxy{Runner: testReadProxy(func(_ context.Context, tool string, args ...string) (string, error) {
			if len(args) != 2 || args[1] != "Service X" || args[0] == fail {
				return "", errSystemProxy
			}
			return "Authenticated Proxy Enabled: 0\nEnabled: No\nAuto Proxy Discovery: Off\n", nil
		})}
		snapshot := connection.Settings{"Service X\x00web": "off - 0", "Service X\x00secureweb": "off - 0", "Service X\x00socks": "off - 0"}
		if (proxyPreflight(ctx, m, snapshot) == nil) != (fail == "") {
			t.Fatal("missing preflight check", fail)
		}
	}
}
