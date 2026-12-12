package api_test

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/overlay"
	"ThroneCore/crown/regime"
	"ThroneCore/gen"
	"ThroneCore/internal/rpc"

	"google.golang.org/protobuf/proto"
)

// The synthetic config of api_test.go with a mixed inbound on a free loopback port and the checks on loopback: no Tun,
// no system proxy, and every outbound a direct one. The profile's rule (index 1) sends profile.example direct; the
// rest goes to proxy. The selector's own check timeout outlasts every test.
const startConfig = `{
  "log": {"level": "warn"},
  "inbounds": [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": PORT}],
  "outbounds": [
    {"type": "direct", "tag": "direct"},
    {"type": "direct", "tag": "proxy"},
    {"type": "direct", "tag": "pool-0"},
    {"type": "direct", "tag": "pool-1"},
    {"type": "auto-selector", "tag": "Авто", "outbounds": ["pool-0", "pool-1"], "url": "CHECK_URL",
     "interval": "60s", "timeout": "60s", "warm": [{"tag": "pool-0", "rtt": 4321, "age": 1}]}
  ],
  "dns": {
    "servers": [{"type": "local", "tag": "dns-remote"}, {"type": "local", "tag": "dns-direct"}, {"type": "local", "tag": "dns-local"}],
    "rules": [{"domain": ["local.example"], "action": "predefined"}]
  },
  "route": {
    "rules": [{"action": "sniff"}, {"domain": ["profile.example"], "outbound": "direct"}],
    "final": "proxy"
  }EXPERIMENTAL
}`

// experimental is an "experimental" section a test adds to startConfig, with its leading comma.
var experimental string

// client speaks the core's framed RPC (rpc.Serve) over an in-memory connection, one call at a time.
type client struct {
	conn net.Conn
	mu   sync.Mutex
	id   uint32
}

func serve(t *testing.T) *client {
	t.Helper()
	ours, theirs := net.Pipe()
	done := make(chan struct{})
	go func() {
		rpc.Serve(theirs, false)
		close(done)
	}()
	c := &client{conn: ours}
	t.Cleanup(func() {
		c.call(t, "Stop", &gen.EmptyReq{}, &gen.ErrorResp{}) //nolint:errcheck
		ours.Close()
		<-done
	})
	return c
}

// call returns the core's error status as an error.
func (c *client) call(t *testing.T, method string, request, response proto.Message) error {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	payload, err := proto.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	c.id++
	frame := binary.LittleEndian.AppendUint32(nil, c.id)
	frame = binary.LittleEndian.AppendUint16(frame, uint16(len(method)))
	frame = append(frame, method...)
	frame = binary.LittleEndian.AppendUint32(frame, uint32(len(payload)))
	frame = append(frame, payload...)
	c.conn.SetDeadline(time.Now().Add(30 * time.Second)) //nolint:errcheck
	if _, err := c.conn.Write(frame); err != nil {
		t.Fatal(err)
	}
	var header [9]byte
	if _, err := io.ReadFull(c.conn, header[:]); err != nil {
		t.Fatal(err)
	}
	if id := binary.LittleEndian.Uint32(header[0:]); id != c.id {
		t.Fatalf("answer to request %d, sent %d", id, c.id)
	}
	data := make([]byte, binary.LittleEndian.Uint32(header[5:]))
	if _, err := io.ReadFull(c.conn, data); err != nil {
		t.Fatal(err)
	}
	if header[4] != 0 {
		return &coreError{string(data)}
	}
	if err := proto.Unmarshal(data, response); err != nil {
		t.Fatal(err)
	}
	return nil
}

type coreError struct{ message string }

func (e *coreError) Error() string { return e.message }

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

// start runs Start on the synthetic config and returns its mixed port and the Start error.
func (c *client) start(t *testing.T) (port int, startErr string) {
	t.Helper()
	port = freePort(t)
	config := strings.NewReplacer("PORT", strconv.Itoa(port), "CHECK_URL", checkURL, "EXPERIMENTAL", experimental).Replace(startConfig)
	var response gen.ErrorResp
	if err := c.call(t, "Start", &gen.LoadConfigReq{
		CoreConfig:       proto.String(config),
		NeedExtraProcess: proto.Bool(false),
		NeedXray:         proto.Bool(false),
	}, &response); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(response.GetError(), "clash api is not included in this build") {
		t.Skip("a core with the overlay needs the Clash API: go test -tags with_clash_api, as script/build_go.sh builds")
	}
	return port, response.GetError()
}

func (c *client) prepare(t *testing.T, request *api.PrepareStartRequest) {
	t.Helper()
	if err := c.call(t, "CrownPrepareStart", request, &api.PrepareStartResponse{}); err != nil {
		t.Fatal(err)
	}
}

// route tests a connection to ip:443 named domain on the running core: the outbound and the index of the rule that
// routed it, -1 for the final.
func (c *client) route(t *testing.T, domain, ip string) (outbound string, index int32) {
	t.Helper()
	var response gen.TestRouteResponse
	if err := c.call(t, "TestRoute", &gen.TestRouteRequest{Domain: proto.String(domain), Ip: proto.String(ip)}, &response); err != nil {
		t.Fatal(err)
	}
	if response.GetError() != "" {
		t.Fatal(response.GetError())
	}
	index = -1
	for _, step := range response.GetSteps() {
		if step.GetAction() == "route" {
			index = step.GetIndex()
		}
	}
	return response.GetOutbound(), index
}

// restoredWarm reports whether the managed selector shows the stored result of pool-0 (4321 ms), which the tuning
// drops when the session cannot vouch for the network.
func (c *client) restoredWarm(t *testing.T) bool {
	t.Helper()
	var response gen.QueryAutoSelectorsResponse
	if err := c.call(t, "QueryAutoSelectors", &gen.EmptyReq{}, &response); err != nil {
		t.Fatal(err)
	}
	for _, group := range response.GetGroups() {
		if group.GetTag() != "Авто" {
			continue
		}
		for _, member := range group.GetMembers() {
			if member.GetTag() == "pool-0" {
				return member.GetAverageMs() == 4321
			}
		}
	}
	t.Fatalf("no member pool-0 of «Авто» in %v", &response)
	return false
}

func listening(port int) bool {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), time.Second)
	if err == nil {
		conn.Close()
	}
	return err == nil
}

// setSession gives the test a real «Авто» watcher whose wanted mode is mode: in overlay.ModeWhitelist a session in
// «Авто» has found whitelists in its network (session_rpc_test.go); in overlay.ModeDefault no session runs.
func setSession(t *testing.T, mode string) {
	t.Helper()
	checkConfig, networkSince := api.CheckConfig, api.NetworkSince
	t.Cleanup(func() { api.CheckConfig, api.NetworkSince = checkConfig, networkSince })
	// The fixture's stored result is a second old: a session that started a second before the Start would vouch for
	// it. The tuning tests want a network the session cannot vouch for.
	api.NetworkSince = func() time.Time { return time.Time{} }
	checkURL = silentServer(t)
	api.CheckConfig = func() checkconfig.Config {
		return checkconfig.Config{ProbesAllowed: []string{checkURL}}
	}
	w, _ := useWatcher(t, regime.Whitelist)
	if mode == overlay.ModeWhitelist {
		w.SetTrafficMode(new(regime.ModeAuto), 1, false)
		w.StartSession()
		waitFor(t, func() bool { return w.WantedMode() == overlay.ModeWhitelist })
	}
}

func overlayRequest() *api.PrepareStartRequest {
	return &api.PrepareStartRequest{
		Overlay:             true,
		OverlayRouteIndex:   1,
		OverlayDnsIndex:     1,
		ManagedSelectorTags: []string{"Авто"},
		OverlayTags: &api.OverlayTags{
			Direct: "direct", Proxy: "proxy", DnsRemote: "dns-remote", DnsLocal: "dns-local", DnsDirect: "dns-direct",
		},
	}
}

// Without CrownPrepareStart the config runs as Throne runs it: the profile's rule keeps its index, the stored result
// is restored.
func TestStartWithoutPrepare(t *testing.T) {
	setSession(t, overlay.ModeWhitelist)
	api.TakeStart()
	c := serve(t)
	if _, err := c.start(t); err != "" {
		t.Fatal(err)
	}
	if outbound, index := c.route(t, "profile.example", "203.0.113.5"); outbound != "direct" || index != 1 {
		t.Fatalf("profile.example: %s by rule %d", outbound, index)
	}
	if outbound, index := c.route(t, "other.example", "203.0.113.5"); outbound != "proxy" || index != -1 {
		t.Fatalf("other.example: %s by rule %d", outbound, index)
	}
	if !c.restoredWarm(t) {
		t.Fatal("the stored result was dropped without tuning")
	}
}

// With CrownPrepareStart the core and the route tester both have the overlay's rules, the core starts in the session's
// mode, and the managed selector is tuned.
func TestStartWithPrepare(t *testing.T) {
	setSession(t, overlay.ModeWhitelist)
	c := serve(t)
	c.prepare(t, overlayRequest())
	if _, err := c.start(t); err != "" {
		t.Fatal(err)
	}
	// In the whitelist mode the overlay's rules (1 and 2) come before the profile's, now at 3.
	if outbound, index := c.route(t, "profile.example", "203.0.113.5"); outbound != "proxy" || index != 2 {
		t.Fatalf("profile.example: %s by rule %d", outbound, index)
	}
	if outbound, index := c.route(t, "router.example", "192.168.1.1"); outbound != "direct" || index != 1 {
		t.Fatalf("a private address: %s by rule %d", outbound, index)
	}
	if c.restoredWarm(t) {
		t.Fatal("the tuning kept a stored result of a network the session does not know")
	}
}

// In the default mode the overlay's rules stand in the core but match nothing: the profile routes, from index 3.
func TestStartWithPrepareInDefaultMode(t *testing.T) {
	setSession(t, overlay.ModeDefault)
	c := serve(t)
	c.prepare(t, overlayRequest())
	if _, err := c.start(t); err != "" {
		t.Fatal(err)
	}
	if outbound, index := c.route(t, "profile.example", "203.0.113.5"); outbound != "direct" || index != 3 {
		t.Fatalf("profile.example: %s by rule %d", outbound, index)
	}
}

// A prepared Start holds for one Start: the next one runs the config as it is.
func TestPreparedStartIsOneShot(t *testing.T) {
	setSession(t, overlay.ModeDefault)
	c := serve(t)
	c.prepare(t, overlayRequest())
	if _, err := c.start(t); err != "" {
		t.Fatal(err)
	}
	if err := c.call(t, "Stop", &gen.EmptyReq{}, &gen.ErrorResp{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.start(t); err != "" {
		t.Fatal(err)
	}
	if _, index := c.route(t, "profile.example", "203.0.113.5"); index != 1 {
		t.Fatalf("the second Start still has the overlay: the profile's rule is at %d", index)
	}
}

// A Start refused because a core runs uses up the prepared Start too: the Start after it did not ask for one.
func TestRefusedStartUsesUpThePreparedOne(t *testing.T) {
	setSession(t, overlay.ModeDefault)
	c := serve(t)
	if _, err := c.start(t); err != "" {
		t.Fatal(err)
	}
	c.prepare(t, overlayRequest())
	if _, err := c.start(t); !strings.Contains(err, "already started") {
		t.Fatalf("second Start: %q", err)
	}
	if err := c.call(t, "Stop", &gen.EmptyReq{}, &gen.ErrorResp{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.start(t); err != "" {
		t.Fatal(err)
	}
	if _, index := c.route(t, "profile.example", "203.0.113.5"); index != 1 {
		t.Fatalf("the Start after the refused one has the overlay: the profile's rule is at %d", index)
	}
}

// The cache file keeps the clash mode of the last run, which the core takes over the overlay's default_mode: the
// Start sets the session's mode again.
func TestStartSetsTheSessionModeOverTheCacheFile(t *testing.T) {
	setSession(t, overlay.ModeDefault)
	controller := "127.0.0.1:" + strconv.Itoa(freePort(t))
	cache := filepath.ToSlash(filepath.Join(t.TempDir(), "cache.db"))
	experimental = fmt.Sprintf(`, "experimental": {"cache_file": {"enabled": true, "path": %q}, "clash_api": {"external_controller": %q}}`,
		cache, controller)
	t.Cleanup(func() { experimental = "" })
	c := serve(t)
	c.prepare(t, overlayRequest())
	if _, err := c.start(t); err != "" {
		t.Fatal(err)
	}
	// The config's own Clash API switches the core to the whitelist mode, which the cache file keeps.
	request, err := http.NewRequest(http.MethodPatch, "http://"+controller+"/configs", strings.NewReader(`{"mode": "whitelist"}`))
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if outbound, index := c.route(t, "profile.example", "203.0.113.5"); outbound != "proxy" || index != 2 {
		t.Fatalf("after the switch to whitelist: %s by rule %d", outbound, index)
	}
	if err := c.call(t, "Stop", &gen.EmptyReq{}, &gen.ErrorResp{}); err != nil {
		t.Fatal(err)
	}
	c.prepare(t, overlayRequest())
	if _, err := c.start(t); err != "" {
		t.Fatal(err)
	}
	if outbound, index := c.route(t, "profile.example", "203.0.113.5"); outbound != "direct" || index != 3 {
		t.Fatalf("the core kept the cached mode: %s by rule %d", outbound, index)
	}
}

// An overlay that does not fit the config fails the Start: no core runs, nothing listens.
func TestStartFailsWhenTheOverlayDoesNotApply(t *testing.T) {
	setSession(t, overlay.ModeDefault)
	c := serve(t)
	request := overlayRequest()
	request.OverlayRouteIndex = 9
	c.prepare(t, request)
	port, err := c.start(t)
	if !strings.Contains(err, "out of range") {
		t.Fatalf("Start: %q", err)
	}
	if listening(port) {
		t.Fatal("the mixed inbound of a failed Start listens")
	}
	var response gen.TestRouteResponse
	if err := c.call(t, "TestRoute", &gen.TestRouteRequest{Domain: proto.String("profile.example")}, &response); err != nil {
		t.Fatal(err)
	}
	if response.GetError() == "" {
		t.Fatal("a core runs after the failed Start")
	}
	// The failed Start took the prepared one with it; the next Start runs.
	if _, err := c.start(t); err != "" {
		t.Fatal(err)
	}
}

// checkURL is the selectors' check and the network check of setSession: a loopback server that takes connections and
// never answers, so no check finishes, or replaces the stored result, while a test runs.
var checkURL string

func silentServer(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var held sync.WaitGroup
	done := make(chan struct{})
	held.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			held.Go(func() {
				<-done
				conn.Close()
			})
		}
	})
	t.Cleanup(func() {
		listener.Close()
		close(done)
		held.Wait()
	})
	return "http://" + listener.Addr().String() + "/"
}
