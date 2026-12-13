package overlay

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ThroneCore/internal/boxmain"
	"ThroneCore/internal/routetest"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/experimental/clashmode"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"
)

// The mode manager comes with the Clash API, which the core builds include (TestCoreBuildsIncludeClashAPI) and a plain
// go test leaves out.
func skipWithoutClashAPI(t *testing.T, err error) {
	t.Helper()
	if err != nil && strings.Contains(err.Error(), "clash api is not included in this build") {
		t.Skip("a core with the overlay needs the Clash API: go test -tags with_clash_api, as script/build_go.sh builds")
	}
}

func freePort(t *testing.T) uint16 {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return uint16(listener.Addr().(*net.TCPAddr).Port)
}

// mixedAddress is where the mixed inbound of the core that logged last to logPath listens. The inbound takes a free
// port itself: a port picked ahead and let go can be taken by another socket before the core binds it. The core logs
// the address synchronously while it starts.
func mixedAddress(t *testing.T, logPath string) string {
	t.Helper()
	content, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	const listening = "inbound/mixed[mixed-in]: tcp server started at "
	address := ""
	for line := range strings.Lines(string(content)) {
		if _, at, found := strings.Cut(line, listening); found {
			address = strings.TrimSpace(at)
		}
	}
	if address == "" {
		t.Fatalf("the core log names no mixed inbound:\n%s", content)
	}
	return address
}

type started struct {
	box   *boxmain.Box
	rules []option.Rule
	mixed string
	log   string
}

func (s *started) mode(t *testing.T) string {
	t.Helper()
	manager := service.PtrFromContext[clashmode.Manager](s.box.Context())
	if manager == nil {
		t.Fatal("the core has no clash mode manager")
	}
	return manager.Mode()
}

// startOffline starts the fixture's core with the overlay, offline: every outbound is a direct one under its own tag,
// the inbounds listen on free loopback ports, and the cache file and the log live in dir.
func startOffline(t *testing.T, dir string, initialMode string) *started {
	t.Helper()
	content, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	s := &started{log: filepath.Join(dir, "box.log")}
	var applyErr error
	box, cancel, err := boxmain.Create(content, nil, func(options *option.Options) {
		p := desktopParams()
		p.InitialMode = initialMode
		if applyErr = Apply(options, p); applyErr != nil {
			return
		}
		for i, outbound := range options.Outbounds {
			options.Outbounds[i] = option.Outbound{Type: C.TypeDirect, Tag: outbound.Tag, Options: &option.DirectOutboundOptions{}}
		}
		// sing-box refuses a detour to an empty direct outbound; nothing resolves through it here anyway.
		for _, server := range options.DNS.Servers {
			if remote, isHTTPS := server.Options.(*option.RemoteHTTPSDNSServerOptions); isHTTPS {
				remote.Detour = ""
			}
		}
		for i := range options.Inbounds {
			switch typed := options.Inbounds[i].Options.(type) {
			case *option.HTTPMixedInboundOptions:
				typed.ListenPort = 0
			case *option.DirectInboundOptions:
				typed.ListenPort = 0 // any free port: nothing here queries it
			}
		}
		options.Experimental.CacheFile.Path = filepath.Join(dir, "cache.db")
		options.Log = &option.LogOptions{Level: "info", Output: s.log, DisableColor: true}
		s.rules = options.Route.Rules
	})
	if box != nil {
		t.Cleanup(func() { box.CloseWithTimeout(cancel, 5*time.Second, t.Log, true) })
	}
	if applyErr != nil {
		t.Fatal(applyErr)
	}
	skipWithoutClashAPI(t, err)
	if err != nil {
		t.Fatal(err)
	}
	s.box = box
	s.mixed = mixedAddress(t, s.log)
	return s
}

// route is the outbound the running core picks for a connection to target ("ip:port" or "domain:port").
func (s *started) route(t *testing.T, target string) string {
	t.Helper()
	host, port, err := net.SplitHostPort(target)
	if err != nil {
		t.Fatal(err)
	}
	portNumber, _ := strconv.Atoi(port)
	request := routetest.Request{Port: int32(portNumber), Network: "tcp"}
	if net.ParseIP(host) != nil {
		request.IP = host
	} else {
		request.Domain = host
	}
	query, err := routetest.Parse(request)
	if err != nil {
		t.Fatal(err)
	}
	env := routetest.Running(s.box, s.rules)
	defer env.Close()
	result := env.Test(context.Background(), query)
	if result.Error != "" || result.Action != C.RuleActionTypeRoute {
		t.Fatalf("%s: %+v", target, result)
	}
	return result.Outbound
}

func TestModeSwitchesRoutingWithoutRestart(t *testing.T) {
	s := startOffline(t, boxDir(t), ModeWhitelist)
	if mode := s.mode(t); mode != ModeWhitelist {
		t.Fatalf("started in %q", mode)
	}
	routes := map[string]map[string]string{
		// The whitelist rules: private networks direct, everything else, Russian sites included, through the proxy.
		ModeWhitelist: {"1.1.1.1:443": "proxy", "192.168.1.1:443": "direct", "example.ru:443": "proxy"},
		// The smart profile's own: private networks and .ru direct, the rest to its final, the proxy.
		ModeDefault: {"1.1.1.1:443": "proxy", "192.168.1.1:443": "direct", "example.ru:443": "direct"},
	}
	for _, mode := range []string{ModeWhitelist, ModeDefault, ModeWhitelist} {
		if _, err := SetMode(s.box.Context(), mode); err != nil {
			t.Fatal(err)
		}
		for target, want := range routes[mode] {
			if got := s.route(t, target); got != want {
				t.Fatalf("%s: %s goes to %q, want %q", mode, target, got, want)
			}
		}
	}
}

// The Clash API that carries the mode manager has no external_controller: it listens nowhere.
func TestModeManagerOpensNoPort(t *testing.T) {
	s := startOffline(t, boxDir(t), ModeDefault)
	if _, err := SetMode(s.box.Context(), ModeWhitelist); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(s.log)
	if err != nil {
		t.Fatal(err)
	}
	log := string(content)
	if !strings.Contains(log, "updated mode: "+ModeWhitelist) {
		t.Fatalf("the core log has no mode switch:\n%s", log)
	}
	if strings.Contains(log, "restful api listening") || strings.Contains(log, "clash-api") {
		t.Fatalf("the Clash API listens:\n%s", log)
	}
}

func echoServer(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	return listener.Addr().String()
}

// dialThrough opens a connection to target through the core's mixed inbound (HTTP CONNECT).
func dialThrough(t *testing.T, proxy, target string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", proxy, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, nil)
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT %s: %v %v", target, response, err)
	}
	if reader.Buffered() != 0 {
		t.Fatal("bytes after the CONNECT response")
	}
	return conn
}

func alive(conn net.Conn) bool {
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.WriteString(conn, "ping"); err != nil {
		return false
	}
	buffer := make([]byte, 4)
	_, err := io.ReadFull(conn, buffer)
	return err == nil && string(buffer) == "ping"
}

func TestSetModeResetsConnectionsOnlyOnChange(t *testing.T) {
	s := startOffline(t, boxDir(t), ModeWhitelist)
	echo := echoServer(t)
	conn := dialThrough(t, s.mixed, echo)
	if !alive(conn) {
		t.Fatal("no echo through the core")
	}

	for _, mode := range []string{ModeWhitelist, strings.ToUpper(ModeWhitelist)} {
		changed, err := SetMode(s.box.Context(), mode)
		if err != nil || changed {
			t.Fatalf("SetMode(%q) in the same mode: changed %v, %v", mode, changed, err)
		}
		if !alive(conn) {
			t.Fatalf("SetMode(%q) without a change closed the connection", mode)
		}
	}

	changed, err := SetMode(s.box.Context(), ModeDefault)
	if err != nil || !changed {
		t.Fatalf("SetMode(%q): changed %v, %v", ModeDefault, changed, err)
	}
	if s.mode(t) != ModeDefault {
		t.Fatalf("mode %q after the switch", s.mode(t))
	}
	if alive(conn) {
		t.Fatal("the connection opened by the whitelist rules survived the switch")
	}
	// New connections go through by the new rules.
	if !alive(dialThrough(t, s.mixed, echo)) {
		t.Fatal("no echo after the switch")
	}
}

// The mode manager starts in the mode the cache file kept from the last run; Sync puts the wanted one back.
func TestSyncOverridesTheCachedMode(t *testing.T) {
	dir := boxDir(t)
	first := startOffline(t, dir, ModeDefault)
	if _, err := SetMode(first.box.Context(), ModeWhitelist); err != nil {
		t.Fatal(err)
	}
	first.box.Close()

	second := startOffline(t, dir, ModeDefault)
	if mode := second.mode(t); mode != ModeWhitelist {
		t.Fatalf("the second run started in %q, not in the cached %q", mode, ModeWhitelist)
	}
	// Empty is ModeDefault, as Params.InitialMode.
	if err := Sync(second.box.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if mode := second.mode(t); mode != ModeDefault {
		t.Fatalf("after Sync: %q", mode)
	}
}

// A core started without the overlay has no whitelist mode: SetMode leaves it, the mode its user chose included.
func TestSetModeWithoutOverlayStaysInDefault(t *testing.T) {
	content, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	dir := boxDir(t)
	box, cancel, err := boxmain.Create(content, nil, func(options *option.Options) {
		options.Inbounds = nil
		options.Experimental.CacheFile.Path = filepath.Join(dir, "cache.db")
		// The user's Clash API: a mode manager whose modes lack the whitelist.
		options.Experimental.ClashAPI = &option.ClashAPIOptions{DefaultMode: "Global"}
	})
	skipWithoutClashAPI(t, err)
	if err != nil {
		t.Fatal(err)
	}
	defer box.CloseWithTimeout(cancel, 5*time.Second, t.Log, true)
	for _, mode := range []string{ModeWhitelist, ModeDefault} {
		changed, err := SetMode(box.Context(), mode)
		if err != nil || changed {
			t.Fatalf("SetMode(%q): changed %v, %v", mode, changed, err)
		}
	}
	if mode := service.PtrFromContext[clashmode.Manager](box.Context()).Mode(); mode != "Global" {
		t.Fatalf("mode %q", mode)
	}
}

// boxDir holds a core's cache file and log. Windows may keep them locked for a moment after the core closed, which
// t.TempDir's cleanup reports as a failure; this one retries and gives up quietly.
func boxDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "crown-overlay-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 20 {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Logf("left %s behind", dir)
	})
	return dir
}
