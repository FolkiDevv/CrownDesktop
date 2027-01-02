package desktop

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"ThroneCore/crown/desktop/connection"
)

var (
	errSystemProxy  = errors.New("desktop: system proxy unavailable")
	errProxyRestore = errors.New("desktop: system proxy restoration required")
)

func profileMethod(prefs []byte) (bool, error) {
	var p struct {
		Method connection.Mode `json:"connection_method"`
	}
	if json.Unmarshal(prefs, &p) != nil {
		return false, errProfileData
	}
	switch p.Method {
	case connection.ModeProxyOnly:
		return false, nil
	case connection.ModeSystemProxy:
		return true, nil
	default:
		return false, errProfileData
	}
}

// The system choice is limited to the separate library. The rollback
// process has no server credentials, config payload, port or path input.
type profileSystem struct {
	journal *connection.FileJournal
	backend *verifiedProxy
}

func librarySystem(root string, recovering bool) *profileSystem {
	r := connection.ExecRunner{}
	b := connection.DefaultProxyBackend(r)
	if runtime.GOOS == "linux" {
		b = &connection.GnomeProxy{Runner: r, Tool: "/usr/bin/gsettings"}
	}
	return &profileSystem{
		journal: &connection.FileJournal{Path: filepath.Join(root, "proxy.json")},
		backend: &verifiedProxy{ProxyBackend: b, prepare: !recovering},
	}
}

type verifiedProxy struct {
	connection.ProxyBackend
	prepare bool
}

// A single connection can require several rounds of independent reads.
// Limit simultaneous tools to four. Never overlap writes with any read.
type proxyQuery struct {
	key    string
	args   []string
	output string
	err    error
}

func readProxyQueries(ctx context.Context, runner connection.Runner, tool string, queries []proxyQuery) error {
	var group sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i := range queries {
		q := &queries[i]
		slots <- struct{}{}
		group.Go(func() {
			defer func() { <-slots }()
			q.output, q.err = runner.Run(ctx, tool, q.args...)
		})
	}
	group.Wait()
	for _, q := range queries {
		if q.err != nil {
			return errSystemProxy
		}
	}
	return ctx.Err()
}

func (b *verifiedProxy) snapshot(ctx context.Context) (connection.Settings, error) {
	g, ok := b.ProxyBackend.(*connection.GnomeProxy)
	if !ok {
		return b.ProxyBackend.Read(ctx)
	}
	// Keep the backend's set of keys. In particular do not enumerate all
	// proxy settings, which can include unrelated credentials.
	keys := g.Desired(nil, listenAddr, 2080)
	qs := make([]proxyQuery, 0, len(keys))
	for key := range keys {
		schema, name, _ := strings.Cut(key, " ")
		qs = append(qs, proxyQuery{key: key, args: []string{"get", schema, name}})
	}
	if readProxyQueries(ctx, g.Runner, g.Tool, qs) != nil {
		return nil, errSystemProxy
	}
	for _, q := range qs {
		value := strings.TrimSpace(q.output)
		if value == "" {
			return nil, errSystemProxy
		}
		keys[q.key] = value
	}
	return keys, nil
}

// Refuse proxy configurations we cannot preserve or which take precedence
// over manual settings. A restore must still run after changes to these options.
func proxyPreflight(ctx context.Context, b connection.ProxyBackend, current connection.Settings) error {
	switch proxy := b.(type) {
	case *connection.WindowsProxy:
		auto, _, err := proxy.Settings.Get("AutoConfigURL")
		if err != nil || auto != "" {
			return errSystemProxy
		}
	case *connection.GnomeProxy:
		// With a private XDG_CONFIG_HOME, gsettings may read a different
		// database from the one written by the desktop's dconf service.
		if !standardProxySession() {
			return errSystemProxy
		}
		v, e := proxy.Runner.Run(ctx, proxy.Tool, "get", "org.gnome.system.proxy.http", "use-authentication")
		if e != nil || strings.TrimSpace(v) != "false" || current["org.gnome.system.proxy mode"] == "'auto'" {
			return errSystemProxy
		}
	case *connection.MacProxy:
		if len(current) == 0 {
			return errSystemProxy
		}
		var checks []proxyQuery
		for key, value := range current {
			service, kind, _ := strings.Cut(key, "\x00")
			if strings.HasPrefix(service, "-") || len(strings.Fields(value)) != 3 || macProxyCommand[kind] == "" {
				return errSystemProxy
			}
			if kind == "web" {
				checks = append(checks,
					proxyQuery{key: "Enabled: No", args: []string{"-getautoproxyurl", service}},
					proxyQuery{key: "Auto Proxy Discovery: Off", args: []string{"-getproxyautodiscovery", service}})
			}
			checks = append(checks, proxyQuery{key: "Authenticated Proxy Enabled: 0", args: []string{"-get" + macProxyCommand[kind], service}})
		}
		if readProxyQueries(ctx, proxy.Runner, "/usr/sbin/networksetup", checks) != nil {
			return errSystemProxy
		}
		for _, check := range checks {
			if !strings.Contains("\n"+strings.TrimSpace(check.output)+"\n", "\n"+check.key+"\n") {
				return errSystemProxy
			}
		}
	}
	return nil
}

func standardProxySession() bool {
	home, dir := os.Getenv("HOME"), os.Getenv("XDG_CONFIG_HOME")
	return filepath.IsAbs(home) && (dir == "" || filepath.Clean(dir) == filepath.Join(home, ".config")) &&
		os.Getenv("GSETTINGS_BACKEND") == "" && os.Getenv("DCONF_PROFILE") == ""
}

func (b *verifiedProxy) Read(ctx context.Context) (connection.Settings, error) {
	v, err := b.snapshot(ctx)
	if err != nil {
		return nil, errSystemProxy
	}
	if b.prepare {
		if err = proxyPreflight(ctx, b.ProxyBackend, v); err != nil {
			return nil, err
		}
		b.prepare = false
	}
	return v, nil
}

var macProxyCommand = map[string]string{"web": "webproxy", "secureweb": "securewebproxy", "socks": "socksfirewallproxy"}

// networksetup leaves the last host and port behind when switched off.
// An initially empty service needs both fields cleared before disabling it.
func (b *verifiedProxy) Write(ctx context.Context, values connection.Settings, remove []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if mac, ok := b.ProxyBackend.(*connection.MacProxy); ok {
		for k, v := range values {
			if v != "off - 0" {
				continue
			}
			service, kind, _ := strings.Cut(k, "\x00")
			name, ok := macProxyCommand[kind]
			if !ok || service == "" || strings.HasPrefix(service, "-") {
				return errSystemProxy
			}
			if _, err := mac.Runner.Run(ctx, "/usr/sbin/networksetup", "-set"+name, service, "", "0"); err != nil {
				return errSystemProxy
			}
		}
	}
	if w, ok := b.ProxyBackend.(*connection.WindowsProxy); ok && len(remove) > 0 {
		// On a fresh account, notifying WinINet with absent values can
		// repopulate them from its last active connection. Publish explicit
		// defaults first, then remove only our unchanged placeholders.
		neutral := maps.Clone(values)
		if neutral == nil {
			neutral = connection.Settings{}
		}
		for _, k := range remove {
			switch k {
			case "ProxyEnable":
				neutral[k] = "0"
			case "ProxyServer", "ProxyOverride":
				neutral[k] = ""
			default:
				return errSystemProxy
			}
		}
		if _, writing := neutral["ProxyEnable"]; !writing {
			// A later restore of just the bypass list can encounter the
			// same fresh-account behavior when the enable key is absent.
			if _, present, err := w.Settings.Get("ProxyEnable"); err != nil {
				return errSystemProxy
			} else if !present {
				neutral["ProxyEnable"] = "0"
				remove = append(remove, "ProxyEnable")
			}
		}
		if w.Write(ctx, neutral, nil) != nil {
			return errSystemProxy
		}
		for _, k := range remove {
			got, exists, err := w.Settings.Get(k)
			if err != nil || exists && (got != neutral[k] || w.Settings.Delete(k) != nil) {
				return errSystemProxy
			}
		}
	} else if err := b.ProxyBackend.Write(ctx, values, remove); err != nil {
		return errSystemProxy
	}
	current, err := b.snapshot(ctx)
	if err != nil {
		return errSystemProxy
	}
	for k, v := range values {
		if got, ok := current[k]; !ok || got != v {
			return errSystemProxy
		}
	}
	for _, k := range remove {
		if _, ok := current[k]; ok {
			return errSystemProxy
		}
	}
	return nil
}

func safeProxyPath(path string, dir bool) error {
	st, err := os.Lstat(path)
	if !dir && os.IsNotExist(err) {
		return nil
	}
	if err != nil || dir != st.IsDir() || (!dir && !st.Mode().IsRegular()) || !privateLibraryEntry(path, st) {
		return errProxyRestore
	}
	return nil
}

// Never turn arbitrary journal keys into registry names or command arguments.
// The record must describe exactly the loopback setting this build applies.
func (s *profileSystem) validate(ctx context.Context, r *connection.Record) error {
	if r.Mode != connection.ModeSystemProxy || r.GuardArmed || r.Generation == 0 {
		return errProxyRestore
	}
	if r.Proxy == nil {
		return nil
	}
	pr := r.Proxy
	if len(pr.Applied) == 0 || len(pr.Applied) > 1024 {
		return errProxyRestore
	}
	matched := false
	for port := uint16(firstLibraryPort); port <= lastLibraryPort; port++ {
		want := s.backend.Desired(pr.Before, listenAddr, port)
		if _, windows := s.backend.ProxyBackend.(*connection.WindowsProxy); windows {
			// An override that already bypasses local hosts is left untouched
			// and absent from both sides of the sparse journal.
			if _, changed := pr.Applied["ProxyOverride"]; !changed {
				delete(want, "ProxyOverride")
			}
		}
		if maps.Equal(pr.Applied, want) {
			matched = true
			break
		}
	}
	if !matched {
		return errProxyRestore
	}
	for k := range pr.Before {
		if _, ok := pr.Applied[k]; !ok {
			return errProxyRestore
		}
	}
	switch s.backend.ProxyBackend.(type) {
	case *connection.GnomeProxy:
		if len(pr.Before) != len(pr.Applied) {
			return errProxyRestore
		}
	case *connection.MacProxy:
		current, err := s.backend.Read(ctx)
		if err != nil {
			return errProxyRestore
		}
		for k := range pr.Applied {
			if _, ok := current[k]; !ok {
				return errProxyRestore
			}
			name, _, _ := strings.Cut(k, "\x00")
			if strings.HasPrefix(name, "-") {
				return errProxyRestore
			}
		}
	}
	return nil
}

func (s *profileSystem) restore(ctx context.Context) error {
	if err := safeProxyPath(s.journal.Path, false); err != nil {
		return err
	}
	r, err := s.journal.Load()
	if err != nil {
		return errProxyRestore
	}
	if r == nil {
		return nil
	}
	if err = s.validate(ctx, r); err != nil {
		return err
	}
	m := connection.New(connection.Config{Journal: s.journal, Proxy: s.backend})
	if _, err = m.Recover(ctx); err != nil {
		return errProxyRestore
	}
	return nil
}

func lockProxy(ctx context.Context, root string) (*os.File, error) {
	path := filepath.Join(root, "proxy.lock")
	if safeProxyPath(root, true) != nil || safeProxyPath(path, false) != nil {
		return nil, errProxyRestore
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, errProxyRestore
	}
	for {
		ok, err := tryLock(f)
		if err != nil {
			f.Close()
			return nil, errProxyRestore
		}
		if ok {
			return f, nil
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, errProxyRestore
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// The single-instance lock was acquired first. An independent lock prevents
// a fast restart racing the old rollback process after a coordinator crash.
func recoverLibraryProxy(ctx context.Context, root string) error {
	if _, e := os.Lstat(filepath.Join(root, "proxy.json")); os.IsNotExist(e) {
		if _, e = os.Lstat(filepath.Join(root, "proxy.lock")); os.IsNotExist(e) {
			return nil
		}
	}
	op, cancel := context.WithTimeout(ctx, 4*timeout)
	defer cancel()
	lock, err := lockProxy(op, root)
	if err != nil {
		return err
	}
	defer lock.Close()
	return librarySystem(root, true).restore(op)
}

// WatchLibraryProxy is a private recovery-only child. READY means the lock
// is held and no old record remains. EOF also happens on abrupt parent loss.
func WatchLibraryProxy() error {
	in, e := os.Stdin.Stat()
	if e != nil || in.Mode()&os.ModeNamedPipe == 0 || os.Getenv("CROWN_PROXY_WATCH") != "1" {
		return errProxyRestore
	}
	dir, e := libraryParent()
	if e != nil {
		return errProxyRestore
	}
	root := filepath.Join(dir, libraryName(os.Getenv("CROWN_LIBRARY_TEST_VM") == "1"))
	ctx, cancel := context.WithTimeout(context.Background(), 3*timeout)
	defer cancel()
	lock, e := lockProxy(ctx, root)
	if e != nil {
		return e
	}
	defer lock.Close()
	sys := librarySystem(root, true)
	if e = sys.restore(ctx); e != nil {
		return e
	}
	if _, e = io.WriteString(os.Stdout, "READY\n"); e != nil {
		return e
	}
	var one [1]byte
	_, _ = os.Stdin.Read(one[:])
	end, stop := context.WithTimeout(context.Background(), 3*timeout)
	defer stop()
	return sys.restore(end)
}

type proxyWatch struct {
	system   *profileSystem
	input    io.WriteCloser
	lifetime context.Context
	done     <-chan error
}

func startProxyWatch(ctx context.Context, root string) (*proxyWatch, error) {
	exe, e := os.Executable()
	if e != nil {
		return nil, errSystemProxy
	}
	parent, e := libraryParent()
	if e != nil || root != filepath.Join(parent, libraryName(os.Getenv("CROWN_LIBRARY_TEST_VM") == "1")) {
		return nil, errSystemProxy
	}
	cmd := sibling(filepath.Dir(exe), "Crown")
	cmd.Path = exe
	cmd.Args = []string{exe, "--restore-library-proxy"}
	cmd.Env = append(cmd.Env, "CROWN_PROXY_WATCH=1")
	for _, k := range []string{"LOCALAPPDATA", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "CROWN_LIBRARY_TEST_VM"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	input, e := cmd.StdinPipe()
	if e != nil {
		return nil, errSystemProxy
	}
	ready, e := cmd.StdoutPipe()
	if e != nil {
		input.Close()
		return nil, errSystemProxy
	}
	if cmd.Start() != nil {
		input.Close()
		ready.Close()
		return nil, errSystemProxy
	}
	lifetime, exited := context.WithCancel(context.Background())
	done := make(chan error, 1)
	result := make(chan bool, 1)
	go func() {
		var msg [6]byte
		_, err := io.ReadFull(ready, msg[:])
		result <- err == nil && string(msg[:]) == "READY\n"
		ready.Close()
		err = cmd.Wait()
		exited()
		done <- err
	}()
	w := &proxyWatch{librarySystem(root, false), input, lifetime, done}
	select {
	case ok := <-result:
		if ok && ctx.Err() == nil {
			return w, nil
		}
	case <-ctx.Done():
	case <-time.After(4 * timeout):
	}
	if err := w.close(); err != nil {
		return nil, err
	}
	return nil, errSystemProxy
}

func (w *proxyWatch) close() error {
	_ = w.input.Close()
	select {
	case err := <-w.done:
		if err != nil {
			return errProxyRestore
		}
		return nil
	case <-time.After(4 * timeout):
		return errProxyRestore
	}
}

func libraryName(vm bool) string {
	if vm {
		return "CrownSimplePreviewVM"
	}
	return "CrownSimplePreview"
}
