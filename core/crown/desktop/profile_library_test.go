package desktop

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/storage"
	"ThroneCore/crown/subscription"
)

const librarySettings = `{"connection_method":"proxy_only","traffic_mode":"custom","untouched":{"key":"secret-field"}}`
const libA = "ss://YWVzLTEyOC1nY206cGFzcw@one.example.test:4888#DE"
const libB = "ss://YWVzLTEyOC1nY206cGFzcw@two.example.test:4899#NL"

func libraryFixture(t testing.TB, path, allowed string) *profileWindow {
	t.Helper()
	schema, err := os.ReadFile(filepath.Join("..", "..", "..", "experiments", "qt-296", "schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	_, stat := os.Stat(path)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if os.IsNotExist(stat) {
		_, err = db.Exec(string(schema) + `
    INSERT INTO settings VALUES ('inbound_socks_port','17321'),('current_route_id','1');
    INSERT INTO route_profiles(id) VALUES(1);`)
		if err != nil {
			t.Fatal(err)
		}
	}
	src, err := NewLibrarySource(t.Context(), db, []byte(librarySettings), LibraryOptions{
		Probe:    func(context.Context, connection.Listener) error { return nil },
		AllowURL: func(u string) bool { return u == allowed }, RefreshInterval: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := src.load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &profileWindow{source: src, list: list}
	w.idle()
	return w
}

// BenchmarkLibrary measures the coordinator with a synthetic HTTP provider
// and an on-disk database. It starts neither the renderer nor ThroneCore.
func BenchmarkLibrary(b *testing.B) {
	var body bytes.Buffer
	body.WriteByte('[')
	for i := range 1002 {
		if i != 0 {
			body.WriteByte(',')
		}
		fmt.Fprintf(&body, `{"type":"shadowsocks","tag":"DE %d","server":"relay.example.test","server_port":%d,"method":"aes-128-gcm","password":"test"}`, 1000+i, 1000+i)
	}
	body.WriteByte(']')
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, _ *http.Request) { out.Write(body.Bytes()) }))
	defer server.Close()
	plan := subscription.Classify(server.URL, subscription.SourceText)
	for _, mode := range []string{"initial", "refresh", "select"} {
		b.Run(mode, func(b *testing.B) {
			var w *profileWindow
			setup := func() {
				w = libraryFixture(b, filepath.Join(b.TempDir(), "copy.db"), server.URL)
			}
			apply := func() {
				next, notice, err := w.source.importProfiles(b.Context(), w.list, plan, 0)
				if err != nil || notice != "" || len(next.rows) != 1002 || next.port == 0 {
					b.Fatal("import", err)
				}
				w.list = next
			}
			if mode != "initial" {
				setup()
				apply()
			}
			b.ReportAllocs()
			for b.Loop() {
				switch mode {
				case "initial":
					b.StopTimer()
					setup()
					b.StartTimer()
					apply()
					b.StopTimer()
					w.source.DB.Close()
					b.StartTimer()
				case "refresh":
					apply()
				case "select":
					index := 0
					if w.list.rows[0].Selected {
						index = 1001
					}
					s, ok := w.list.view.Servers.Find(w.list.ids[w.list.rows[index].ID])
					if !ok {
						b.Fatal("missing server")
					}
					next, err := w.source.load(b.Context(), &profileChange{current: &w.list, target: s})
					if err != nil || !next.rows[index].Selected {
						b.Fatal("selection", err)
					}
					w.list = next
				}
			}
		})
	}
}

func importWait(t *testing.T, w *profileWindow) {
	t.Helper()
	select {
	case r := <-w.importDone:
		w.finishImport(t.Context(), r)
	case <-time.After(4 * time.Second):
		w.stopImport()
		t.Fatal("no import result")
	}
}
func importText(t *testing.T, w *profileWindow, text string) {
	t.Helper()
	w.handle(t.Context(), command{Action: "import", URL: text})
	if w.pending == nil || w.state.Pending == "" {
		t.Fatal("no confirmation")
	}
	w.answer(t.Context(), w.question, true)
	if w.state.Phase != "importing" || w.state.Pending != "" {
		t.Fatal("no progress state")
	}
	importWait(t, w)
}

func TestLibraryImportRefreshAndReopen(t *testing.T) {
	ctx := t.Context()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch requests.Add(1) {
		case 1:
			w.Header().Set("Profile-Title", "Desktop")
			fmt.Fprint(w, libA+"\n"+"ssh://hidden@third.example.test:22#Other\n"+libB)
		case 2:
			fmt.Fprint(w, strings.Replace(libB, "NL", "NL-new", 1)+"\n"+libA)
		case 3:
			w.WriteHeader(http.StatusForbidden)
		case 4:
			w.Header().Set("x-hwid-max-devices-reached", "true")
			fmt.Fprint(w, libA)
		default:
			fmt.Fprint(w, libA)
		}
	}))
	defer server.Close()
	url := server.URL + "/key?test=hidden-token"
	path := filepath.Join(t.TempDir(), "copy.db")
	w := libraryFixture(t, path, url)
	if w.state.Phase != "empty" {
		t.Fatal("unexpected initial phase", w.state.Phase)
	}
	initial, err := w.frames(profileProtocol)
	if err != nil || len(initial) != 1 || !strings.Contains(initial[0], `"count":0`) {
		t.Fatal("empty catalog framing")
	}
	w.handle(ctx, command{Action: "import", URL: url})
	stale := w.question
	w.handle(ctx, command{Action: "import", URL: libB})
	if stale <= 0 || w.question != stale || w.pending == nil || w.pending.Kind != subscription.PlanSubscription ||
		w.pending.URL != url || w.state.Pending != "127.0.0.1" || w.importDone != nil || requests.Load() != 0 {
		t.Fatal("overwritten confirmation or request before consent")
	}
	w.answer(ctx, stale, false)
	second := w.question
	checkServerPrompt := func() {
		t.Helper()
		if second <= stale || w.question != second || w.pending == nil || w.pending.Kind != subscription.PlanServers ||
			len(w.pending.Entries) != 1 || w.pending.Entries[0].Raw != libB || w.state.Pending != subscription.OwnGroupName {
			t.Fatal("expected queued server confirmation")
		}
		if w.importDone != nil || requests.Load() != 0 {
			t.Fatal("import started without consent")
		}
	}
	checkServerPrompt()
	w.answer(ctx, stale, true)
	checkServerPrompt()
	w.answer(ctx, second, false)
	if w.question != 0 || w.pending != nil || w.state.Pending != "" || w.inboxView() != nil || w.importDone != nil || requests.Load() != 0 {
		t.Fatal("cancelled import remained queued or started")
	}
	importText(t, w, url)
	if w.state.Phase != "ready" || len(w.list.rows) != 3 || w.list.rows[1].Selectable || w.list.label != "DE" || w.list.port != 17321 {
		t.Fatalf("first phase=%s rows=%d label=%q", w.state.Phase, len(w.list.rows), w.list.label)
	}
	firstID, secondID := w.list.rows[0].ID, w.list.rows[2].ID
	lines, err := w.frames(profileProtocol)
	if err != nil || len(lines) != 2 {
		t.Fatal("list not committed")
	}
	for _, line := range lines {
		for _, secret := range []string{"hidden-token", "@", "cGFzcw", "secret-field", "one.example.test"} {
			if strings.Contains(line, secret) {
				t.Fatal("raw input in renderer state")
			}
		}
	}
	var data []byte
	if w.source.DB.QueryRow("SELECT records FROM crown_records").Scan(&data) != nil || !bytes.Contains(data, []byte("ssh://hidden")) {
		t.Fatal("unsupported row discarded")
	}
	selectAndWait(w, ctx, command{Action: "select", Server: secondID})
	if w.list.label != "NL" {
		t.Fatal("choice")
	}
	w.source.DB.Close()
	w = libraryFixture(t, path, url)
	if w.list.label != "NL" || w.list.rows[2].ID != secondID {
		t.Fatal("persistence")
	}
	importText(t, w, url)
	if len(w.list.rows) != 2 || w.list.label != "NL-new" || w.list.rows[0].ID != secondID || w.list.rows[1].ID != firstID || !w.list.rows[0].Selected {
		t.Fatal("reordered selection changed")
	}
	for i := 0; i < 2; i++ {
		importText(t, w, url)
		if w.state.Phase != "failed" || w.list.label != "NL-new" || w.list.port != 17321 || !w.list.rows[0].Selected || w.refresh == nil {
			t.Fatal("lost after refusal", i)
		}
	}
	w.startDue(ctx)
	importWait(t, w)
	if w.state.Phase != "failed" || w.list.port != 0 || w.list.label != "" || w.list.view.Selection.Lost == "" || len(w.list.rows) != 1 {
		t.Fatal("removed server silently remapped")
	}
	selectAndWait(w, ctx, command{Action: "select", Server: firstID})
	if w.list.port != 17321 || w.list.label != "DE" {
		t.Fatal("manual recovery after removal")
	}
	var prefs []byte
	if w.source.DB.QueryRow("SELECT prefs FROM crown_library").Scan(&prefs) != nil || !bytes.Contains(prefs, []byte("secret-field")) {
		t.Fatal("future fields lost")
	}
}

func TestLibraryRefusesStaleSaveAndRollsBackProjection(t *testing.T) {
	ctx := t.Context()
	w := libraryFixture(t, filepath.Join(t.TempDir(), "private.db"), "")
	importText(t, w, libA)
	if w.list.label != "DE" {
		t.Fatal("own group")
	}
	original := w.list
	importText(t, w, libA)
	if len(w.list.rows) != 1 || original.rows[0].ID != w.list.rows[0].ID {
		t.Fatal("own duplicate")
	}
	_, _, err := w.source.importProfiles(ctx, original, subscription.Classify(libB, subscription.SourceText), 0)
	if err == nil {
		t.Fatal("stale update")
	}
	db := w.source.DB
	if _, err := db.Exec("CREATE TRIGGER forbid_write BEFORE INSERT ON profiles BEGIN SELECT RAISE(ABORT,'secret error'); END"); err != nil {
		t.Fatal(err)
	}
	importText(t, w, libB)
	if w.state.Phase != "failed" || strings.Contains(w.state.Error, "secret") {
		t.Fatal("write error leaked or ignored")
	}
	var record []byte
	var rev int64
	if db.QueryRow("SELECT revision,records FROM crown_library JOIN crown_records USING(id)").Scan(&rev, &record) != nil || rev != w.list.generation || bytes.Contains(record, []byte("two.example")) {
		t.Fatal("half-written records")
	}
	fresh, err := w.source.load(ctx, nil)
	if err != nil || len(fresh.rows) != 1 || fresh.label != "DE" {
		t.Fatal("half-written list")
	}
	w.cancel = func() {}
	w.handle(ctx, command{Action: "import", URL: libB})
	if w.pending != nil {
		t.Fatal("live session changed")
	}
}

func TestLibraryPolicyAndCancellation(t *testing.T) {
	ctx := t.Context()
	var other atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { other.Add(1) }))
	defer target.Close()
	entered := make(chan struct{})
	var times atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if times.Add(1) == 1 {
			http.Redirect(out, r, target.URL, 302)
			return
		}
		close(entered)
		<-r.Context().Done()
	}))
	defer server.Close()
	w := libraryFixture(t, filepath.Join(t.TempDir(), "copy.db"), server.URL)
	importText(t, w, server.URL)
	if other.Load() != 0 || w.state.Phase != "failed" || w.list.generation != 1 {
		t.Fatal("redirect or half-import")
	}
	w.handle(ctx, command{Action: "import", URL: server.URL})
	w.answer(ctx, w.question, true)
	w.answer(ctx, w.question, true)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("no request")
	}
	w.handle(ctx, command{Action: "cancel"})
	importWait(t, w)
	if w.state.Phase != "empty" || w.list.generation != 1 || times.Load() != 2 {
		t.Fatal("cancel or duplicate confirmation")
	}
	w.source.library.options.Fetcher.RequireProxy = true
	importText(t, w, server.URL)
	if times.Load() != 2 || w.state.Phase != "failed" {
		t.Fatal("direct fetch despite required proxy")
	}
	var persisted []byte
	var s subscription.State
	if w.source.DB.QueryRow("SELECT records FROM crown_records").Scan(&persisted) != nil || json.Unmarshal(persisted, &s) != nil || len(s.Groups) != 0 {
		t.Fatal("partial group persisted")
	}
}

func TestLibraryKeepsCopiedGroupsSeparate(t *testing.T) {
	ctx := t.Context()
	orig, initial := profileWindowFixture(t)
	db := orig.source.DB
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		fmt.Fprint(out, libB)
	}))
	defer server.Close()
	if _, err := db.Exec("UPDATE groups SET url=? WHERE id=1", server.URL); err != nil {
		t.Fatal(err)
	}
	src, err := NewLibrarySource(ctx, db, *initial, LibraryOptions{
		Probe:    func(context.Context, connection.Listener) error { return nil },
		AllowURL: func(u string) bool { return u == server.URL },
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := src.load(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &profileWindow{source: src, list: list}
	w.idle()
	importText(t, w, libA)
	if len(w.list.rows) != 4 || w.list.view.Selection.Stored.Server != 12 || w.list.ids[w.list.rows[3].ID] <= 13 || w.refresh != nil {
		t.Fatal("lost the old choice, reused a copied ID or scheduled a disabled refresh")
	}
	before := w.list.generation
	importText(t, w, server.URL)
	if w.state.Phase != "failed" || w.list.generation != before || hits.Load() != 0 {
		t.Fatal("duplicate URL in a copied group fetched or overwritten", hits.Load())
	}
	var members, raw string
	if db.QueryRow("SELECT g.profiles_json,p.outbound_json FROM groups g JOIN profiles p ON p.gid=g.id WHERE g.id=1 AND p.id=12").Scan(&members, &raw) != nil ||
		members != "[12,13,11]" || !strings.Contains(raw, "hidden-token") {
		t.Fatal("copied group changed")
	}
}

func TestLibraryConcurrentPreferenceChangeDuringFetch(t *testing.T) {
	ctx := t.Context()
	started, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		fmt.Fprint(out, libA)
	}))
	defer server.Close()
	w := libraryFixture(t, filepath.Join(t.TempDir(), "copy.db"), server.URL)
	w.handle(ctx, command{Action: "import", URL: server.URL})
	w.answer(ctx, w.question, true)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("request timeout")
	}
	// A second writer must be able to commit while the provider is pending.
	write, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	prefs := []byte(strings.Replace(librarySettings, "secret-field", "later-value", 1))
	_, err := w.source.DB.ExecContext(write, "UPDATE crown_library SET revision=revision+1,prefs=? WHERE id=1", prefs)
	close(release)
	importWait(t, w)
	if err != nil || w.state.Phase != "failed" || len(w.list.rows) != 0 {
		t.Fatal("stale fetch accepted or held a write lock", err)
	}
	var revision, count int
	var saved []byte
	if w.source.DB.QueryRow("SELECT revision,prefs,(SELECT count(*) FROM profiles) FROM crown_library").Scan(&revision, &saved, &count) != nil || revision != 2 || !bytes.Equal(saved, prefs) || count != 0 {
		t.Fatal("newer data overwritten")
	}
}

func TestLibraryRefreshTimerAndPartialBatch(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, _ *http.Request) {
		suffix := requests.Add(1)
		for i := range 206 {
			fmt.Fprintf(out, "ss://YWVzLTEyOC1nY206cGFzcw@one.example.test:%d#DE-%d-%d\n", 3000+i, i, suffix)
		}
	}))
	defer server.Close()
	w := libraryFixture(t, filepath.Join(t.TempDir(), "copy.db"), server.URL)
	w.source.library.options.RefreshInterval = time.Millisecond
	importText(t, w, server.URL)
	if len(w.list.rows) != 206 || w.refresh == nil || w.due == 0 || w.list.label != "DE-0-1" {
		t.Fatal("missing initial timer or list")
	}
	generation := w.list.generation
	db := w.source.DB
	if _, err := db.Exec(`CREATE TRIGGER skip_one BEFORE UPDATE ON profiles WHEN OLD.name='DE-150-1' BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	select {
	case <-w.refresh:
		w.startDue(t.Context())
	case <-time.After(4 * time.Second):
		t.Fatal("automatic refresh did not fire")
	}
	importWait(t, w)
	if requests.Load() != 2 || w.state.Phase != "failed" || w.list.generation != generation || w.refresh == nil {
		t.Fatal("incomplete second batch published or retry lost")
	}
	reopened, err := w.source.load(t.Context(), nil)
	if err != nil || reopened.generation != generation || reopened.label != "DE-0-1" || len(reopened.rows) != 206 || reopened.rows[205].Name != "DE-205-1" {
		t.Fatal("partial batch persisted")
	}
	if _, err := db.Exec("DROP TRIGGER skip_one"); err != nil {
		t.Fatal(err)
	}
	importText(t, w, server.URL)
	if w.list.generation != generation+1 || w.list.label != "DE-0-3" || w.list.rows[205].Name != "DE-205-3" {
		t.Fatal("manual recovery failed")
	}
}

func TestProfileDetachedSettingsMayUseSnapshotConnection(t *testing.T) {
	w, prefs := profileWindowFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	w.source.Settings = func(ctx context.Context) ([]byte, error) {
		var n int
		err := w.source.DB.QueryRowContext(ctx, "SELECT count(*) FROM profiles").Scan(&n)
		return *prefs, err
	}
	if list, err := w.source.load(ctx, nil); err != nil || list.port != 17321 {
		t.Fatal("detached settings reader blocked", err)
	}
}

// Deliberately awkward spacing, a nested homonym before the actual choice,
// an escaped string and an integer beyond the exact range of float64.
const qtClientPrefs = `{
  "future" : {"server_choice" : "server:41", "big":9007199254740993,"raw":"\u0416"},
  "connection_method": "proxy_only",
  "server_choice" : "server:41",
  "traffic_mode" : "custom",
  "untouched" : [true, null, "server:41"]
}
`

type qtClientCase struct{ dir, ref, point string }

func qtClientOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func qtClientWrite(t *testing.T, dir, rel string, data []byte) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	qtClientOK(t, os.MkdirAll(filepath.Dir(path), 0700))
	qtClientOK(t, os.WriteFile(path, data, 0600))
}

func qtClientSQL(t *testing.T, dir, statement string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "crown.db"))
	qtClientOK(t, err)
	defer db.Close()
	_, err = db.Exec(statement)
	qtClientOK(t, err)
	qtClientOK(t, db.Close())
}

func qtClientSeed(t *testing.T) qtClientCase {
	t.Helper()
	dir := t.TempDir()
	schema, err := os.ReadFile(filepath.Join("..", "..", "..", "experiments", "qt-296", "schema.sql"))
	qtClientOK(t, err)
	qtClientSQL(t, dir, string(schema)+`
INSERT INTO settings VALUES ('inbound_socks_port','17321'),('inbound_address','127.0.0.1'),
 ('remember_enable','false'),('remember_id','41'),('current_group','1'),('current_route_id','3'),
 ('future_setting','keep'),('sub_auto_update','0'),('system_proxy_enabled','false'),
 ('tun_mode_enabled','false'),('device_id','original');
INSERT INTO route_profiles(id,name) VALUES(3,'Plain');
INSERT INTO groups(id,name,url,skip_auto_update,profiles_json,route_id,pinned_json)
 VALUES(1,'Local','',1,'[41,77,602,9009]',-1,'[77]');
INSERT INTO groups_order VALUES(1,0);
INSERT INTO profiles(id,type,gid,name,outbound_json,created_at) VALUES
 (41,'shadowsocks',1,'First','{"type":"shadowsocks","tag":"First","server":"one.example.test","server_port":8338,"method":"aes-128-gcm","password":"fixture"}',1),
 (602,'shadowsocks',1,'Middle','{"type":"shadowsocks","tag":"Middle","server":"two.example.test","server_port":8339,"method":"aes-128-gcm","password":"fixture"}',1),
 (9009,'shadowsocks',1,'Last','{"type":"shadowsocks","tag":"Last","server":"three.example.test","server_port":8340,"method":"aes-128-gcm","password":"fixture"}',1),
 (77,'external_core',1,'Opaque','{"type":"external_core","tag":"Opaque","opaque":[0,true,"keep"]}',1);
INSERT INTO entity_ids(profile_last_id,group_last_id,route_profile_last_id,otp_profile_last_id) VALUES(9009,1,3,1);
CREATE TABLE otp_profiles(id INTEGER PRIMARY KEY,secret TEXT,algorithm INTEGER,type INTEGER,digits INTEGER,period INTEGER,counter INTEGER,updated_at INTEGER);
INSERT INTO otp_profiles VALUES(1,'GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ',0,1,6,30,4,0);
CREATE TABLE future_table(id INTEGER PRIMARY KEY,payload BLOB);
INSERT INTO future_table VALUES(8,X'00CAFE00FF');`)
	qtClientWrite(t, dir, "crown.json", []byte(qtClientPrefs))
	qtClientWrite(t, dir, "hwid", []byte("original"))
	qtClientWrite(t, dir, "icons/Off.png", []byte("old icon"))
	qtClientWrite(t, dir, "crown/telemetry/queue.json", []byte(`[{"test":true}]`))
	qtClientWrite(t, dir, "future-file.bin", []byte{0, 255, 1, 0})
	s, err := storage.Open(dir)
	qtClientOK(t, err)
	defer s.Close()
	point, _, err := s.Begin(storage.DefaultSupport())
	qtClientOK(t, err)
	if point.Reference() == "" {
		t.Fatal("missing return reference")
	}
	qtClientOK(t, s.Close())
	return qtClientCase{dir, point.Reference(), point.Dir}
}

func (c qtClientCase) open(t *testing.T) (*storage.Session, *QtReturn) {
	t.Helper()
	s, err := storage.Open(c.dir)
	qtClientOK(t, err)
	t.Cleanup(func() { s.Close() })
	q, err := NewQtReturn(t.Context(), s, c.ref)
	qtClientOK(t, err)
	if q == nil {
		t.Fatal("nil Qt return client")
	}
	return s, q
}

// Include the return point, all opaque data and any unexpected SQLite
// sidecars. The owner record is rewritten on each new session.
func (c qtClientCase) files(t *testing.T) map[string][]byte {
	t.Helper()
	return c.readFiles(t, os.ReadFile, runtime.GOOS == "windows")
}

var qtRetiredSettings = regexp.MustCompile(`(?i)^crown[.]json[.][0-9a-f]{32}[.]crown-old[.]tmp$`)

func (c qtClientCase) readFiles(t *testing.T, read func(string) ([]byte, error), retry bool) map[string][]byte {
	t.Helper()
	inv, err := storage.TakeInventory(c.dir)
	qtClientOK(t, err)
	out := make(map[string][]byte)
	for _, e := range inv.Entries {
		if e.Dir || e.Path == storage.LockFileName {
			continue
		}
		b, err := read(filepath.Join(c.dir, filepath.FromSlash(e.Path)))
		// Windows can list a retired journal file while it disappears. Start
		// the entire inventory over once. A persistent file must still compare.
		if retry && os.IsNotExist(err) && qtRetiredSettings.MatchString(e.Path) {
			return c.readFiles(t, read, false)
		}
		qtClientOK(t, err)
		out[e.Path] = b
	}
	return out
}

func TestQtReturnClientRetiredSettings(t *testing.T) {
	c := qtClientCase{dir: t.TempDir()}
	const scratch = "CROWN.JSON.25831A1950D7942EE09CAEEC02C4BB35.CROWN-OLD.tmp"
	qtClientWrite(t, c.dir, "0-first", []byte("first"))
	qtClientWrite(t, c.dir, scratch, []byte("retained"))
	if string(c.files(t)[scratch]) != "retained" {
		t.Fatal("ignored an existing temporary file")
	}
	got := c.readFiles(t, func(path string) ([]byte, error) {
		if filepath.Base(path) == scratch {
			qtClientOK(t, os.Remove(path))
			qtClientWrite(t, c.dir, "0-first", []byte("second"))
			qtClientWrite(t, c.dir, "added", []byte("new"))
		}
		return os.ReadFile(path)
	}, true)
	if len(got) != 2 || string(got["0-first"]) != "second" || string(got["added"]) != "new" {
		t.Fatal("inventory mixed two different snapshots")
	}
}

func (c qtClientCase) refuse(t *testing.T, call func() error) {
	t.Helper()
	before := c.files(t)
	if call() == nil {
		t.Fatal("operation should have been rejected")
	}
	if !reflect.DeepEqual(before, c.files(t)) {
		t.Fatal("rejected operation changed the configuration")
	}
}

func TestQtReturnClientSelectAcrossSessions(t *testing.T) {
	c := qtClientSeed(t)
	ctx := t.Context()
	before := c.files(t)
	for _, pair := range [][3]int64{{41, 602, 9009}, {602, 9009, 41}, {9009, 41, 602}} {
		from, to := pair[0], pair[1]
		s, q := c.open(t)
		plan, err := q.Plan(ctx)
		qtClientOK(t, err)
		if !plan.Compatible || !reflect.DeepEqual(before, c.files(t)) {
			t.Fatal("starting plan or file set changed")
		}
		qtClientOK(t, q.Select(ctx, from, to))
		qtClientOK(t, storage.RequireHeld(s.Lock, c.dir))
		want := strings.Replace(qtClientPrefs, "\n  \"server_choice\" : \"server:41\"", fmt.Sprintf("\n  \"server_choice\" : \"server:%d\"", to), 1)
		before["crown.json"] = []byte(want)
		if !reflect.DeepEqual(before, c.files(t)) {
			t.Fatal("selection changed more than the top-level choice token")
		}
		c.refuse(t, func() error { return q.Select(ctx, from, pair[2]) })
		qtClientOK(t, s.Close())

		// Read back from a new owner and a detached production source. There
		// is no Replace callback, runtime, network listener or private library.
		reopened, err := storage.Open(c.dir)
		qtClientOK(t, err)
		t.Cleanup(func() { reopened.Close() })
		snap, rep, err := reopened.Snapshot(t.TempDir(), storage.DefaultSupport())
		qtClientOK(t, err)
		if rep.Integrity != "ok" || rep.Settings["remember_enable"] != "false" || rep.Settings["remember_id"] != "41" || rep.Tables["crown_library"] != nil || rep.Tables["crown_records"] != nil {
			t.Fatal("selection altered Qt settings or schema")
		}
		db, err := sql.Open("sqlite", snap.Path)
		qtClientOK(t, err)
		src := ProfileSource{DB: db, Settings: func(context.Context) ([]byte, error) { return os.ReadFile(filepath.Join(c.dir, "crown.json")) }}
		list, err := src.load(ctx, nil)
		qtClientOK(t, db.Close())
		qtClientOK(t, reopened.Close())
		qtClientOK(t, err)
		sel := list.view.Selection
		if sel.Stored != routing.ServerChoice(to) || sel.Effective != sel.Stored || sel.Lost != "" || list.port != 17321 {
			t.Fatal("detached owner did not recover the selected fixed server")
		}
	}
}

func TestQtReturnClientSelectionGuards(t *testing.T) {
	c := qtClientSeed(t)
	ctx := t.Context()
	_, q := c.open(t)
	for _, tc := range []struct {
		name     string
		from, to int64
	}{
		{"stale", 602, 9009}, {"no change", 41, 41}, {"zero", 41, 0}, {"negative", 41, -1}, {"overflow", 41, 1 << 31},
		{"absent", 41, 500}, {"unsupported", 41, 77}, {"missing previous", 0, 602},
	} {
		t.Run(tc.name, func(t *testing.T) { c.refuse(t, func() error { return q.Select(ctx, tc.from, tc.to) }) })
	}
	for name, raw := range map[string]string{
		"automatic":        strings.ReplaceAll(qtClientPrefs, "server:41", "auto"),
		"stale settings":   strings.ReplaceAll(qtClientPrefs, "server:41", "server:9009"),
		"missing choice":   strings.Replace(qtClientPrefs, "\n  \"server_choice\" : \"server:41\",", "", 1),
		"duplicate choice": `{"server_choic\u0065":"server:41",` + qtClientPrefs[1:],
		"system proxy":     strings.Replace(qtClientPrefs, "proxy_only", "proxy", 1),
		"tun":              strings.Replace(qtClientPrefs, "proxy_only", "tun", 1),
	} {
		t.Run(name, func(t *testing.T) {
			qtClientWrite(t, c.dir, "crown.json", []byte(raw))
			c.refuse(t, func() error { return q.Select(ctx, 41, 602) })
		})
	}
	qtClientWrite(t, c.dir, "crown.json", []byte(qtClientPrefs))
	qtClientSQL(t, c.dir, "UPDATE settings SET value='true' WHERE key='remember_enable'")
	c.refuse(t, func() error { return q.Select(ctx, 41, 602) })
	qtClientSQL(t, c.dir, "UPDATE settings SET value='-1' WHERE key='remember_id'")
	qtClientOK(t, q.Select(ctx, 41, 602))
}

func TestQtReturnClientOwnership(t *testing.T) {
	c := qtClientSeed(t)
	other := qtClientSeed(t)
	ctx := t.Context()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	s, q := c.open(t)
	openDenied := func(ctx context.Context, ref string) {
		t.Helper()
		c.refuse(t, func() error {
			v, err := NewQtReturn(ctx, s, ref)
			if v != nil {
				t.Fatal("unverified client")
			}
			return err
		})
	}
	for _, ref := range []string{"", other.ref, c.point, c.ref + "x"} {
		openDenied(ctx, ref)
	}
	openDenied(cancelled, c.ref)
	denied := func(ctx context.Context) {
		t.Helper()
		output := filepath.Join(t.TempDir(), "blocked.thrn")
		c.refuse(t, func() error { _, err := q.Plan(ctx); return err })
		c.refuse(t, func() error { return q.Select(ctx, 41, 602) })
		c.refuse(t, func() error { return q.Export(ctx, output) })
		if _, err := os.Lstat(output); !os.IsNotExist(err) {
			t.Fatal("unexpected export")
		}
	}
	denied(cancelled)
	qtClientOK(t, s.Close())
	// A lock on the same path held by another owner cannot revive q.
	rival, err := storage.Acquire(c.dir, "gui")
	qtClientOK(t, err)
	defer rival.Release()
	openDenied(ctx, c.ref)
	denied(ctx)
}

func TestQtReturnClientPointDamage(t *testing.T) {
	c := qtClientSeed(t)
	ctx := t.Context()
	_, q := c.open(t)
	qtClientWrite(t, c.point, "files/hwid", []byte("altered"))
	if plan, err := q.Plan(ctx); err == nil && plan.Compatible {
		t.Fatal("damaged point offered as compatible")
	}
	c.refuse(t, func() error { return q.Select(ctx, 41, 602) })
}

// Execute only on synthetic snapshots or a readback copy of the synthetic export.
func qtClientCheckDB(t *testing.T, path, query string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	qtClientOK(t, err)
	defer db.Close()
	var ok bool
	qtClientOK(t, db.QueryRow(query).Scan(&ok))
	if !ok {
		t.Fatal("unexpected portable or device state")
	}
}

func TestQtReturnClientExplicitRestore(t *testing.T) {
	c := qtClientSeed(t)
	ctx := t.Context()
	s, q := c.open(t)
	out := t.TempDir()
	compatible := filepath.Join(out, "compatible.thrn")
	qtClientOK(t, s.Export(compatible, storage.AllParts, out))
	choice := func(path string) storage.ReturnChoice { return storage.ReturnChoice{Confirmed: true, ExportPath: path} }
	c.refuse(t, func() error { return q.Restore(ctx, choice(compatible)) })

	// The same client must see later incompatible data when it replans.
	qtClientSQL(t, c.dir, `CREATE TABLE newer_content(id INTEGER PRIMARY KEY);
INSERT INTO newer_content VALUES (9);
UPDATE profiles SET name='Edited' WHERE id=41;
UPDATE settings SET value='current' WHERE key='device_id';
UPDATE settings SET value='18222' WHERE key='inbound_socks_port';
UPDATE entity_ids SET profile_last_id=10001;
UPDATE otp_profiles SET counter=17;`)
	plan, err := q.Plan(ctx)
	qtClientOK(t, err)
	if plan.Compatible || len(plan.Incompatible) == 0 || len(plan.Choices) != 3 {
		t.Fatal("expected an explicit incompatible return decision")
	}
	c.refuse(t, func() error { return q.Select(ctx, 41, 602) })
	qtClientWrite(t, c.dir, "crown.json", []byte(`{"connection_method":"tun","traffic_mode":"smart","server_choice":"server:602"}`))
	qtClientWrite(t, c.dir, "hwid", []byte("new identity"))
	qtClientWrite(t, c.dir, "icons/Off.png", []byte("new icon"))
	qtClientWrite(t, c.dir, "future-file.bin", []byte("current opaque"))
	qtClientWrite(t, c.dir, "crown/telemetry/queue.json", []byte("[]"))
	before := c.files(t)
	partial := filepath.Join(out, "partial.thrn")
	qtClientOK(t, s.Export(partial, storage.Parts{Profiles: true}, out))
	path := filepath.Join(out, "current.thrn")
	qtClientOK(t, q.Export(ctx, path))
	if !reflect.DeepEqual(before, c.files(t)) {
		t.Fatal("export modified the source")
	}
	for _, bad := range []storage.ReturnChoice{{ExportPath: path}, {Confirmed: true}, choice(compatible), choice(partial)} {
		c.refuse(t, func() error { return q.Restore(ctx, bad) })
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	c.refuse(t, func() error { return q.Restore(cancelled, choice(path)) })
	qtClientOK(t, s.Close())
	c.refuse(t, func() error { return q.Restore(ctx, choice(path)) })

	// Restore under a new exclusive session using the independently saved
	// reference. Portable changes remain available in the complete export.
	next, restarted := c.open(t)
	qtClientOK(t, restarted.Restore(ctx, choice(path)))
	qtClientOK(t, storage.RequireHeld(next.Lock, c.dir))
	qtClientOK(t, next.Close())
	owner, err := storage.Acquire(c.dir, "gui")
	qtClientOK(t, err)
	defer owner.Release()
	after := c.files(t)
	for name, data := range before {
		if name != "crown.db" && name != "crown.json" && name != "icons/Off.png" && !bytes.Equal(data, after[name]) {
			t.Fatalf("restore replayed local state or modified the return point at %s", name)
		}
	}
	var prefs map[string]json.RawMessage
	qtClientOK(t, json.Unmarshal(after["crown.json"], &prefs))
	if len(before) != len(after) || string(after["icons/Off.png"]) != "old icon" ||
		string(prefs["connection_method"]) != `"tun"` || string(prefs["traffic_mode"]) != `"custom"` ||
		string(prefs["server_choice"]) != `"server:41"` || !bytes.Contains(prefs["future"], []byte("9007199254740993")) {
		t.Fatal("incorrect return of portable preferences")
	}
	qtClientCheckDB(t, filepath.Join(c.dir, "crown.db"), `SELECT
 (SELECT name FROM profiles WHERE id=41)='First'
 AND (SELECT count(*) FROM sqlite_schema WHERE name IN ('newer_content','crown_library','crown_records'))=0
 AND (SELECT value FROM settings WHERE key='device_id')='current'
 AND (SELECT value FROM settings WHERE key='inbound_socks_port')='18222'
 AND (SELECT value FROM settings WHERE key='future_setting')='keep'
 AND (SELECT counter FROM otp_profiles WHERE id=1)=17
 AND (SELECT profile_last_id FROM entity_ids)=10001
 AND (SELECT profiles_json FROM groups WHERE id=1)='[41,77,602,9009]'
 AND (SELECT pinned_json FROM groups WHERE id=1)='[77]'
 AND (SELECT type FROM profiles WHERE id=77)='external_core'
 AND (SELECT payload FROM future_table WHERE id=8)=X'00CAFE00FF'`)
	b, err := os.ReadFile(path)
	qtClientOK(t, err)
	archive, err := storage.ReadArchive(bytes.NewReader(b))
	qtClientOK(t, err)
	if archive.Parts() != storage.AllParts || len(archive.Files) != 3 || string(archive.Files["icons/Off.png"]) != "new icon" ||
		bytes.Contains(archive.Files["crown.json"], []byte("connection_method")) ||
		!bytes.Contains(archive.Files["crown.json"], []byte("server:602")) {
		t.Fatal("incomplete or nonportable export")
	}
	qtClientWrite(t, out, "crown.db", archive.Files["database"])
	qtClientCheckDB(t, filepath.Join(out, "crown.db"), `SELECT
 (SELECT name FROM profiles WHERE id=41)='Edited'
 AND (SELECT count(*) FROM newer_content WHERE id=9)=1
 AND (SELECT count(*) FROM settings WHERE key IN ('device_id','inbound_socks_port','remember_enable'))=0`)
}

func TestQtReturnClientRefusesReusedIDs(t *testing.T) {
	for name, edit := range map[string]string{
		"different address": `UPDATE profiles SET outbound_json=replace(outbound_json,'two.example.test','replacement.example.test') WHERE id=602`,
		"recreated":         `UPDATE profiles SET created_at=999 WHERE id=602`,
		"source changed":    `UPDATE profiles SET outbound_json=replace(outbound_json,'one.example.test','replacement.example.test') WHERE id=41`,
	} {
		t.Run(name, func(t *testing.T) {
			c := qtClientSeed(t)
			_, q := c.open(t)
			qtClientSQL(t, c.dir, edit)
			c.refuse(t, func() error { return q.Select(t.Context(), 41, 602) })
		})
	}
}
