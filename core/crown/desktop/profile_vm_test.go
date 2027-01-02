//go:build crown_vm

package desktop

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/storage"
	"ThroneCore/crown/launchplan"
)

// Run only in a clean leased guest next to its matching ThroneCore.
// The two cores, source and destination of each request stay on loopback.
func TestQtProfileVM(t *testing.T) {
	if os.Getenv("CROWN_PROFILE_TEST_VM") != "1" {
		t.Skip("requires leased test VM")
	}
	for _, kind := range []string{"shadowsocks", "socks", "http", "trojan", "vmess", "vless", "hysteria2", "tuic"} {
		t.Run(kind, func(t *testing.T) { exerciseProfile(t, kind, profileTrial{}) })
	}
	t.Run("large", func(t *testing.T) { exerciseProfile(t, "shadowsocks", profileTrial{large: true}) })
}

func TestProfileWindowVM(t *testing.T) {
	if os.Getenv("CROWN_PROFILE_TEST_VM") != "1" || os.Getenv("CROWN_WINDOW_TEST_VM") != "1" {
		t.Skip("requires leased desktop VM with CrownUI")
	}
	exerciseProfile(t, "shadowsocks", profileTrial{window: true, large: os.Getenv("CROWN_LARGE_TEST_VM") == "1"})
}

type profileTrial struct{ large, window bool }

func exerciseProfile(t *testing.T, kind string, trial profileTrial) {
	large := trial.large
	library := trial.window && os.Getenv("CROWN_LIBRARY_TEST_VM") == "1"
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	// Keep the hostname through preflight and selection. A literal loopback
	// server in the source profile is a provider placeholder.
	const host = "relay.crown.test"
	pinRelay := kind == "shadowsocks" && !large && !trial.window && os.Getenv("CROWN_PROFILE_RELAY_LOOPBACK_VM") == "1"
	if !pinRelay {
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(ips) == 0 {
			t.Fatal("missing local relay mapping")
		}
		for _, ip := range ips {
			if !ip.IP.Equal(net.IPv4(127, 0, 0, 1)) {
				t.Fatal("non-local relay mapping")
			}
		}
	}

	reserve := func() net.Listener {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		return ln
	}
	port := func(ln net.Listener) uint16 { return uint16(ln.Addr().(*net.TCPAddr).Port) }
	relay, stale, inbound := reserve(), reserve(), reserve()
	relayPort, stalePort, listenPort := port(relay), port(stale), port(inbound)
	client, server := relayPair(t, kind, host, relayPort)
	root := t.TempDir()
	input := filepath.Join(root, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	schema, err := os.ReadFile(filepath.Join("..", "..", "..", "experiments", "qt-296", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(input, "crown.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal("fixture open")
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal("fixture setup failed")
		}
	}
	exec(string(schema))
	exec(`ALTER TABLE profiles ADD COLUMN latency_at INTEGER NOT NULL DEFAULT 0;
 INSERT INTO route_profiles(id) VALUES(1);
 INSERT INTO groups(id,url,profiles_json) VALUES(1,'https://example.test/hidden','[11,12]');
 INSERT INTO groups_order VALUES(1,0);
 INSERT INTO settings VALUES ('current_route_id','1'),('remember_id','11'),
 ('inbound_address','127.0.0.1'),('inbound_socks_port',?)`, strconv.Itoa(int(listenPort)))
	for id, p := range map[int]uint16{11: stalePort, 12: relayPort} {
		if trial.window {
			client["tag"] = map[int]string{11: "Offline", 12: "Online"}[id]
		}
		client["server_port"] = p
		raw, err := json.Marshal(client)
		if err != nil {
			t.Fatal("encoding test profile")
		}
		exec("INSERT INTO profiles(id,gid,name,type,outbound_json) VALUES(?,1,'DE Same',?,?)", id, kind, string(raw))
	}
	if trial.window {
		exec("UPDATE groups SET name='Desktop' WHERE id=1")
	}
	if large {
		exec(`WITH RECURSIVE seq(id) AS (
 SELECT 1000 UNION ALL SELECT id+1 FROM seq WHERE id<1999)
 INSERT INTO profiles(id,gid,name,type,test_country,outbound_json)
 SELECT id,1,'DE '||id,'shadowsocks','GB',json_object('type','shadowsocks','tag','DE '||id,
 'server','relay.crown.test','server_port',id,'method','aes-128-gcm','password','test')
 FROM seq`)
		exec(`UPDATE groups SET profiles_json=(SELECT json_group_array(id) FROM profiles WHERE gid=1) WHERE id=1`)
		if trial.window {
			exec("UPDATE groups SET profiles_json=(SELECT json_group_array(id) FROM (SELECT id FROM profiles WHERE gid=1 ORDER BY id=12, id)) WHERE id=1")
		}
	}
	if library {
		// Start with an empty synthetic Qt source. Every server used by this
		// variant must arrive through the subscription and survive a reopen.
		exec("DELETE FROM profiles; DELETE FROM groups_order; DELETE FROM groups; DELETE FROM settings WHERE key='remember_id'")
	}
	if err := db.Close(); err != nil {
		t.Fatal("fixture close")
	}
	crown := []byte(`{"server_choice":"server:12","traffic_mode":"custom","connection_method":"proxy_only"}`)
	if library {
		crown = []byte(librarySettings)
	}
	settingsPath := filepath.Join(input, "crown.json")
	if err := os.WriteFile(settingsPath, crown, 0600); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	report, err := storage.Preflight(input, root, storage.DefaultSupport())
	if err != nil || report.Blocked() {
		t.Fatal("preflight refused synthetic profile")
	}
	copy, err := storage.SnapshotDatabase(dbPath, filepath.Join(root, "copy.db"))
	if err != nil {
		t.Fatal("copy failed")
	}
	snapshot, err := sql.Open("sqlite", copy.Path)
	if err != nil {
		t.Fatal("snapshot open")
	}
	defer snapshot.Close()
	tx, err := snapshot.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal("read transaction")
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "PRAGMA query_only=ON"); err != nil {
		t.Fatal("query_only")
	}
	read := func() catalog.View {
		view, err := catalog.FromQt(ctx, tx, crown, nil)
		if err != nil || !library && (view.Selection.Effective.Server != 12 || large && len(view.Servers.Subscriptions) != 1002) || library && len(view.Servers.Subscriptions) != 0 {
			t.Fatal("wrong stored server", err)
		}
		return view
	}
	view := read()
	if library {
		t.Log("preflight accepted empty source")
	} else {
		t.Log("preflight accepted, saved server 12 overrides remembered 11")
	}

	// A local relay has no system settings, subscription input or route edits.
	relay.Close()
	stale.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := privateDirFor("crown-relay-test")
	if err != nil {
		t.Fatal(err)
	}
	ch, err := startCoreContext(ctx, filepath.Dir(exe), dir)
	if err != nil {
		t.Fatal("starting relay", err)
	}
	defer ch.close()
	route := map[string]any{"final": "test-out"}
	if library && (os.Getenv("CROWN_LIBRARY_SYSTEM_VM") == "1" || os.Getenv("CROWN_LIBRARY_MANAGED_VM") == "1") {
		// The guest OS can also discover this proxy. Only forward challenges
		// to the fixture's loopback addresses, never guest background traffic.
		route["rules"] = []any{
			map[string]any{"ip_cidr": []string{"127.0.0.1/32"}, "action": "route", "outbound": "test-out"},
			map[string]any{"inbound": []string{"test-in"}, "action": "reject"},
		}
	}
	config, err := json.Marshal(map[string]any{
		"log":       map[string]bool{"disabled": true},
		"inbounds":  []any{server},
		"outbounds": []any{map[string]string{"type": "direct", "tag": "test-out"}},
		"route":     route,
	})
	if err != nil {
		t.Fatal("encoding relay config")
	}
	ctl := control{ch.conn, 1}
	if err = ctl.load(ctx, config); err != nil {
		t.Fatal("local relay", err)
	}
	t.Log("local relay ready")

	probe := func(ctx context.Context, l connection.Listener) error { return verifyPath(ctx, l.Port) }
	if trial.window {
		inbound.Close()
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		snapshot.SetMaxOpenConns(1)
		if library {
			if err := snapshot.Close(); err != nil {
				t.Fatal("closing read-only snapshot")
			}
			checkLibraryWindow(t, ctx, copy.Path, crown, probe, listenPort, relayPort, stalePort, client)
		} else {
			checkProfileWindow(t, ctx, root, snapshot, crown, probe, listenPort)
		}
		after, err := os.ReadFile(dbPath)
		prefs, e := os.ReadFile(settingsPath)
		if err != nil || e != nil || !bytes.Equal(original, after) || !bytes.Equal(crown, prefs) {
			t.Fatal("source changed")
		}
		t.Log("source database and settings unchanged")
		return
	}
	newConnector := func(check ProfileProbe) (*ProfileConnector, error) {
		if !pinRelay {
			return NewProfileConnector(check, nil)
		}
		private, err := privateDirFor("crown-profile-ipc")
		if err != nil {
			return nil, ErrProfileStart
		}
		password, _ := server["password"].(string)
		want, err := launchplan.Plan(launchplan.ShadowsocksServer{
			Host: host, Port: relayPort, Method: "aes-128-gcm", Password: password,
		}, launchplan.Settings{LocalPort: listenPort, Stats: true})
		if err != nil {
			return nil, connection.ErrUnsupported
		}
		core := loopbackRelayCore{
			profileCore: profileCore{bin: filepath.Dir(exe), private: private, check: check},
			listenPort:  listenPort,
			want:        want,
		}
		return &ProfileConnector{manager: connection.New(connection.Config{Core: core})}, nil
	}
	// Window trials returned above. Only the normal, unpinned Shadowsocks
	// trial cancels a GET and then reconnects on the same connector.
	cancelHTTP := kind == "shadowsocks" && !large && !pinRelay
	entered := make(chan struct{}, 1)
	var httpErr error
	check := probe
	if cancelHTTP {
		first := true
		check = func(ctx context.Context, l connection.Listener) error {
			// Connect serializes probes. The busy port fails before the first one.
			if !first {
				return probe(ctx, l)
			}
			first = false
			if l.Host != "127.0.0.1" || l.Port != listenPort {
				return errors.New("unexpected cancellation proxy")
			}
			httpErr = cancelProfileGET(ctx, l.Port, entered)
			return httpErr
		}
	}
	connect, err := newConnector(check)
	if err != nil {
		t.Fatal(err)
	}
	defer connect.Disconnect(context.Background())
	if err := connect.Connect(ctx, view, tx, crown); !errors.Is(err, connection.ErrPortBusy) {
		t.Fatal("busy listener", err)
	}
	inbound.Close()
	available := func() {
		ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", listenPort))
		if err != nil {
			t.Fatal("listener not released")
		}
		ln.Close()
	}
	t.Log("busy listener refused")
	// Cancel during the data-path check, after a real core claimed the port.
	waiting := connect
	if !cancelHTTP {
		waiting, err = newConnector(func(ctx context.Context, l connection.Listener) error {
			close(entered)
			<-ctx.Done()
			return ctx.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	result := make(chan error, 1)
	go func() { result <- waiting.Connect(ctx, view, tx, crown) }()
	select {
	case <-entered:
	case err := <-result:
		t.Fatal("start failed before cancellation", err)
	case <-ctx.Done():
		t.Fatal("startup timeout")
	}
	if cancelHTTP && waiting.Status().Phase != connection.PhaseStarting {
		t.Fatal("GET reached origin outside startup")
	}
	if err := waiting.Connect(ctx, view, tx, crown); !errors.Is(err, connection.ErrBusy) {
		t.Fatal("second click", err)
	}
	if err := waiting.Disconnect(ctx); err != nil {
		t.Fatal("stop during start", err)
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal("cancel result", err)
	}
	if cancelHTTP {
		// Receiving result joins the probe. Connect alone could mask a
		// transport failure by returning its own canceled context.
		var requestErr *url.Error
		if ctx.Err() != nil || !errors.As(httpErr, &requestErr) || !errors.Is(requestErr.Err, context.Canceled) {
			t.Fatal("proxied GET did not return context.Canceled")
		}
		t.Log("origin received proxied GET, client.Do returned context.Canceled")
	}
	if waiting.Status().Phase != connection.PhaseIdle {
		t.Fatal("stale phase")
	}
	available()
	t.Log("duplicate click rejected, in-flight start canceled, port free")

	rounds := 5
	if large {
		rounds = 24
	}
	for i := 0; i < rounds; i++ {
		// 12 adjacent pairs. Reverse the order in every other pair to
		// spread warmup and drift. Both paths revalidate before launch.
		refresh := !large || i%4 == 0 || i%4 == 3
		current := view
		start := time.Now()
		if refresh {
			current = read()
		}
		prepared := time.Since(start)
		if err := connect.Connect(ctx, current, tx, crown); err != nil {
			t.Fatal("start failed", err)
		}
		launched := time.Since(start)
		status := connect.Status()
		if status.Phase != connection.PhaseConnected || status.ProfileID != 12 || status.Desired == nil || status.Desired.Config != nil {
			t.Fatal("wrong connection status")
		}
		if err := connect.Connect(ctx, view, tx, bytes.Replace(crown, []byte("server:12"), []byte("server:11"), 1)); !errors.Is(err, catalog.ErrChanged) {
			t.Fatal("stale switch", err)
		}
		if connect.Status().Generation != status.Generation {
			t.Fatal("rejected switch stopped the session")
		}
		check := time.Now()
		for j := 0; j < 10; j++ {
			if err := verifyPath(ctx, listenPort); err != nil {
				t.Fatal("traffic failed")
			}
		}
		traffic := time.Since(check)
		stop := time.Now()
		if err := connect.Disconnect(ctx); err != nil {
			t.Fatal("disconnect", err)
		}
		elapsed := time.Since(stop)
		available()
		t.Logf("round=%d start_us=%d requests=10 traffic_us=%d stop_us=%d refresh=%t view_us=%d", i+1, launched.Microseconds(), traffic.Microseconds(), elapsed.Microseconds(), refresh, prepared.Microseconds())
	}
	ch.close()
	if err := connect.Connect(ctx, view, tx, crown); !errors.Is(err, ErrProfilePath) || connect.Status().Phase != connection.PhaseFailed {
		t.Fatal("lost relay accepted", err)
	}
	available()
	after, err := os.ReadFile(dbPath)
	prefs, e := os.ReadFile(settingsPath)
	if err != nil || e != nil || !bytes.Equal(original, after) || !bytes.Equal(crown, prefs) {
		t.Fatal("source changed")
	}
	t.Log("relay down refused, listener released, original database and settings unchanged")
}

func cancelProfileGET(ctx context.Context, port uint16, entered chan<- struct{}) error {
	path := "/crown-stand-check/" + rand.Text()
	release := make(chan struct{})
	origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		select {
		case entered <- struct{}{}:
		default:
		}
		// Keep headers pending until Do returns, even if the proxy does
		// not propagate a closed connection to this handler.
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	origin.Config.ReadHeaderTimeout = timeout
	origin.Start()
	defer origin.Close()
	defer close(release)
	if !origin.Listener.Addr().(*net.TCPAddr).IP.Equal(net.IPv4(127, 0, 0, 1)) {
		return errors.New("unexpected cancellation origin")
	}

	proxy := &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))}
	dialer := net.Dialer{Timeout: timeout}
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:             http.ProxyURL(proxy),
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				if addr != proxy.Host {
					return nil, errors.New("direct dial refused")
				}
				return dialer.DialContext(ctx, "tcp4", addr)
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin.URL+path, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err == nil {
		res.Body.Close()
		return errors.New("unexpected response before cancellation")
	}
	return err
}

type loopbackRelayCore struct {
	profileCore
	listenPort uint16
	want       []byte
}

func (c loopbackRelayCore) Start(ctx context.Context, generation uint64, r *connection.Request) (connection.Session, error) {
	// Match the entire deterministic single-outbound plan, including the
	// reserved relay port and secret, before changing just its server field.
	field := []byte(`"server":"relay.crown.test"`)
	if r == nil || r.ProfileID != 12 || r.Mode != connection.ModeProxyOnly ||
		r.Listener != (connection.Listener{Host: "127.0.0.1", Port: c.listenPort}) ||
		!bytes.Equal(r.Config, c.want) || bytes.Count(r.Config, field) != 1 {
		return nil, connection.ErrUnsupported
	}
	next := *r
	next.Config = bytes.Replace(r.Config, field, []byte(`"server":"127.0.0.1"`), 1)
	return c.profileCore.Start(ctx, generation, &next)
}

func relayPair(t *testing.T, kind, host string, port uint16) (map[string]any, map[string]any) {
	t.Helper()
	secret := rand.Text()
	const uuid = "cd7f7d8e-422c-4a43-92e1-4e3705f40f40"
	client := map[string]any{"type": kind, "tag": "DE Same", "server": host}
	server := map[string]any{"type": kind, "tag": "test-in", "listen": "127.0.0.1", "listen_port": port}
	user := map[string]any{}
	switch kind {
	case "shadowsocks":
		client["method"], server["method"] = "aes-128-gcm", "aes-128-gcm"
		client["password"], server["password"] = secret, secret
	case "socks", "http":
		user["username"], client["username"] = "synthetic", "synthetic"
		user["password"], client["password"] = secret, secret
	case "trojan", "hysteria2", "tuic":
		user["password"], client["password"] = secret, secret
		if kind == "tuic" {
			user["uuid"], client["uuid"] = uuid, uuid
		}
		// The guest generates a short-lived, self-signed certificate. This
		// fixture never adds a root to the system or changes the real client.
		server["tls"] = relayTLS(t, host)
		client["tls"] = map[string]any{"enabled": true, "server_name": host, "insecure": true}
	case "vmess", "vless":
		user["uuid"], client["uuid"] = uuid, uuid
		if kind == "vmess" {
			client["security"] = "auto"
		}
	default:
		t.Fatal("unsupported fixture")
	}
	if len(user) > 0 {
		server["users"] = []any{user}
	}
	return client, server
}

func relayTLS(t *testing.T, host string) map[string]any {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: []string{host}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"enabled": true, "certificate": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}))}
}
