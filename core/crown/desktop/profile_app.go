package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/subscription"
)

// This database belongs to a fresh Simple installation only. It has no
// migration from an existing Qt directory. Keep the table and column names
// needed by the shared catalog reader. Only Go can open it for writing.
const freshSchema = `
CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL) STRICT;
INSERT INTO settings VALUES ('inbound_socks_port','2080'),('inbound_address','127.0.0.1'),('current_route_id','1');
CREATE TABLE groups (
 id INTEGER PRIMARY KEY, name TEXT NOT NULL, url TEXT NOT NULL,
 archive INTEGER NOT NULL DEFAULT 0, profiles_json TEXT NOT NULL,
 route_id INTEGER NOT NULL DEFAULT -1, front_proxy_id INTEGER NOT NULL DEFAULT -1,
 landing_proxy_id INTEGER NOT NULL DEFAULT -1
) STRICT;
CREATE TABLE groups_order (group_id INTEGER PRIMARY KEY REFERENCES groups(id), display_order INTEGER NOT NULL UNIQUE) STRICT;
CREATE TABLE profiles (
 id INTEGER PRIMARY KEY, gid INTEGER NOT NULL REFERENCES groups(id),
 type TEXT NOT NULL, name TEXT NOT NULL, outbound_json TEXT NOT NULL, test_country TEXT
) STRICT;
CREATE TABLE route_profiles (
 id INTEGER PRIMARY KEY, default_outbound_id INTEGER NOT NULL DEFAULT -1,
 is_raw INTEGER NOT NULL DEFAULT 0, is_remote INTEGER NOT NULL DEFAULT 0,
 custom_dns INTEGER NOT NULL DEFAULT 0, endpoint_profile_ids TEXT NOT NULL DEFAULT '[]',
 inner_hop_endpoint_ids TEXT NOT NULL DEFAULT '[]'
) STRICT;
INSERT INTO route_profiles(id) VALUES(1);
CREATE TABLE route_rules (route_profile_id INTEGER NOT NULL REFERENCES route_profiles(id), disabled INTEGER NOT NULL DEFAULT 0) STRICT;
PRAGMA application_id=0x43524e31;
PRAGMA user_version=1;`

const freshPreferences = `{"connection_method":"proxy_only","traffic_mode":"custom"}`

// Refuse unrelated schemas, including a Qt database copied to this location.
// The only allowed first run is an empty SQLite database.
func ensureFreshSchema(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return errProfileData
	}
	defer tx.Rollback()
	var app, version, entries int
	if tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&app) != nil ||
		tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version) != nil ||
		tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&entries) != nil {
		return errProfileData
	}
	switch {
	case app == 0 && version == 0 && entries == 0:
		if _, err = tx.ExecContext(ctx, freshSchema); err != nil {
			return errProfileData
		}
	case app == 0x43524e31 && version == 1:
		// If the first launch was interrupted before the initial preferences
		// commit, a completely empty library can safely finish setup.
		var tables, profiles int
		if tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name IN ('crown_library','crown_records')").Scan(&tables) != nil ||
			tx.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM groups)+(SELECT count(*) FROM profiles)").Scan(&profiles) != nil ||
			tables == 1 || tables == 0 && profiles != 0 {
			return errProfileData
		}
		if tables == 2 {
			var valid int
			if tx.QueryRowContext(ctx, "SELECT count(*) FROM crown_library JOIN crown_records USING(id) WHERE id=1").Scan(&valid) != nil || valid != 1 {
				return errProfileData
			}
		}
	default:
		return errProfileData
	}
	return tx.Commit()
}

func freshSource(ctx context.Context, dir string, options LibraryOptions) (ProfileSource, error) {
	fail := func() (ProfileSource, error) { return ProfileSource{}, errProfileData }
	// A question mark in a filename would become driver options.
	if !filepath.IsAbs(dir) || strings.Contains(dir, "?") || os.MkdirAll(filepath.Dir(dir), 0700) != nil {
		return fail()
	}
	// Existing directories (even empty or interrupted setups) are never a
	// first launch. Only the creator of both directory and database qualifies.
	madeDir := os.Mkdir(dir, 0700)
	if madeDir != nil && !errors.Is(madeDir, os.ErrExist) {
		return fail()
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || !privateLibraryEntry(dir, st) {
		return fail()
	}
	path := filepath.Join(dir, "library.sqlite")
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		info, e := os.Lstat(path + suffix)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil || !info.Mode().IsRegular() || !privateLibraryEntry(path+suffix, info) {
			return fail()
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	created := madeDir == nil && err == nil
	if err == nil {
		if f.Close() != nil {
			return fail()
		}
	} else if !errors.Is(err, os.ErrExist) {
		return fail()
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return fail()
	}
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "PRAGMA foreign_keys=ON"); err != nil || ensureFreshSchema(ctx, db) != nil {
		db.Close()
		return fail()
	}
	// Only the private, local preview can opt into a WAL. Validate ownership
	// before touching journal mode. Keep commit durability for every choice.
	var journal string
	if db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&journal) != nil ||
		(journal != "wal" && journal != "delete") {
		db.Close()
		return fail()
	}
	if _, err = db.ExecContext(ctx, "PRAGMA synchronous=FULL"); err != nil {
		db.Close()
		return fail()
	}
	source, err := NewLibrarySource(ctx, db, []byte(freshPreferences), options)
	if err != nil {
		db.Close()
		return fail()
	}
	source.library.firstWelcome = created && options.allowPlan == nil
	return source, nil
}

// Follow the existing selector's HTTPS check through the verified mixed
// listener. Never fall back to a direct connection or follow a redirect.
func checkHTTPS(ctx context.Context, l connection.Listener) error {
	if l.Host != listenAddr || l.Port == 0 {
		return ErrProfilePath
	}
	proxy := &url.URL{Scheme: "http", Host: net.JoinHostPort(l.Host, strconv.Itoa(int(l.Port)))}
	client := http.Client{
		Timeout:       timeout,
		Transport:     &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, profileCheckURL, nil)
	if err != nil {
		return ErrProfilePath
	}
	res, err := client.Do(req)
	if err != nil {
		return ErrProfilePath
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent || res.TLS == nil || len(res.TLS.VerifiedChains) == 0 {
		return ErrProfilePath
	}
	return nil
}

// The offline VM suite has its own profile root and never uses the public
// connectivity check. Only its synthetic relay is permitted in a launch plan.
func localRelayPlan(ctx context.Context, config []byte) bool {
	var plan struct {
		Outbounds []struct {
			Type, Tag, Server, Method, URL string
			Outbounds                      []string
		}
		Endpoints []json.RawMessage
	}
	if json.Unmarshal(config, &plan) != nil || len(plan.Endpoints) != 0 || len(plan.Outbounds) == 0 {
		return false
	}
	relays := plan.Outbounds
	if len(relays) > 1 {
		header := relays[0]
		relays = relays[1:]
		if header.Type != "crown-auto-selector" || header.URL != relayHealthURL || header.Tag != "proxy" || len(header.Outbounds) != len(relays) {
			return false
		}
		members := make(map[string]bool, len(relays))
		for _, tag := range header.Outbounds {
			if tag == "" || tag == "proxy" || members[tag] {
				return false
			}
			members[tag] = true
		}
		for _, ob := range relays {
			if !members[ob.Tag] {
				return false
			}
			delete(members, ob.Tag)
		}
	}
	for _, ob := range relays {
		if ob.Type != "shadowsocks" || ob.Method != "aes-128-gcm" || ob.Server != "relay.crown.test" {
			return false
		}
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, "relay.crown.test")
	if err != nil || len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		if !ip.IP.Equal(net.IPv4(127, 0, 0, 1)) {
			return false
		}
	}
	return true
}

func freshOptions(vm bool) LibraryOptions {
	options := LibraryOptions{
		AllowURL: func(raw string) bool {
			u, err := url.Parse(raw)
			if err != nil || u.User != nil || u.Hostname() == "" {
				return false
			}
			if vm {
				return u.Scheme == "http" && u.Host == "127.0.0.1:18080"
			}
			return u.Scheme == "https"
		},
		Probe: checkHTTPS,
		Fetcher: subscription.Fetcher{
			Timeout: 15 * time.Second, MaxRedirects: 5,
			AllowRedirect: func(from, to *url.URL) bool { return from.Scheme == to.Scheme && strings.EqualFold(from.Host, to.Host) },
		},
	}
	if vm {
		options.Probe = func(ctx context.Context, l connection.Listener) error { return verifyPath(ctx, l.Port) }
		options.allowPlan = localRelayPlan
		options.check = profileCheck{relayHealthURL, 3 * time.Second, time.Second}
	} else if os.Getenv("CROWN_LIBRARY_CHECK_PATH") == "1" {
		options.check = profileCheck{profileCheckURL, time.Minute, 10 * time.Second}
	}
	return options
}

// ShouldShowQtWizard routes only a plain VM launch to the prepared
// transition fixture. Never fall through to library initialization if
// the fixture root is present but its ownership cannot be verified.
func ShouldShowQtWizard(args []string) (bool, error) {
	if len(args) != 0 || os.Getenv("CROWN_LIBRARY_TEST_VM") != "1" {
		return false, nil
	}
	root, err := transitionRoot()
	if err != nil {
		return false, errProfileData
	}
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.IsDir() || !privateLibraryEntry(root, info) {
		return false, errProfileData
	}
	return true, nil
}

// RunLibrary opens the private library without discovering a Qt profile.
func RunLibrary(ctx context.Context, action string, vm bool, bindings map[string]string) error {
	return runLibrary(ctx, action, vm, bindings, nil)
}

// A secondary launch never inspects a source or initializes a database.
func runLibrary(ctx context.Context, action string, vm bool, bindings map[string]string, offer *qtCopyOffer) error {
	if !validAction(action) {
		return errProfileData
	}
	name := libraryName(vm)
	dir, err := privateDirFor(name + "-ipc")
	if err != nil {
		return errProfileData
	}
	o, err := claim(dir, action)
	if err != nil || o == nil {
		return err
	}
	defer o.close()
	parent, err := libraryParent()
	if err != nil {
		return errProfileData
	}
	root := filepath.Join(parent, name)
	if err := recoverLibraryProxy(ctx, root); err != nil {
		return err
	}
	src, err := chooseLibrarySource(ctx, root, vm, offer)
	if err != nil {
		return err
	}
	defer src.DB.Close()
	src.library.firstWelcome = src.library.firstWelcome && !vm && bindings == nil && welcomeEnvironment(os.LookupEnv)
	src.Shortcuts = bindings
	src.systemDir = root
	src.protection = src.clientProtection()
	if err := src.openProtection(ctx); err != nil {
		return err
	}
	return runOwnedWindow(ctx, o, action, src)
}
