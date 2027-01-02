package desktop

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/desktop/game"
	"ThroneCore/crown/update"
)

func updatesDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func updateCommand(t *testing.T, rev, key string, enabled bool) profileRequest {
	t.Helper()
	line := fmt.Sprintf(`{"id":2,"action":"pages","value":{"updates":{"revision":%q,%q:%t}}}`, rev, key, enabled)
	r, err := profileCommand(line, 1, profileProtocol, true)
	if err != nil {
		t.Fatal(line, err)
	}
	return r
}

func saveUpdate(t *testing.T, u *updateOwner, key string, on bool) {
	t.Helper()
	before := u.view
	u.edit(t.Context(), updateCommand(t, before.Revision, key, on).page.updates)
	if u.saved == nil || u.view.Status != "saving" || u.view.Automatic != before.Automatic || u.view.Wifi != before.Wifi || u.view.Preview != before.Preview {
		t.Fatalf("uncommitted view: %+v", u.view)
	}
	u.committed(<-u.saved)
}

func TestUpdatePreferencesWire(t *testing.T) {
	for _, bad := range []string{
		`"check":false`, `"check":true,"url":"test"`, `"wifi":null`, `"automatic":1`, `"preview":"true"`, `"download":true`, `"install":true`, `"automatic":true,"preview":false`, `"preview":true,"preview":false`, `"Preview":true`,
	} {
		if _, err := profileCommand(`{"id":2,"action":"pages","value":{"updates":{"revision":"1",`+bad+`}}}`, 1, profileProtocol, true); err == nil {
			t.Error("accepted", bad)
		}
	}
	for _, bad := range []string{"0", "-1", "01", "9223372036854775808", ""} {
		var edit updateEdit
		if edit.decode([]byte(fmt.Sprintf(`{"revision":%q,"check":true}`, bad))) {
			t.Error("revision", bad)
		}
	}
}

func TestUpdatePreferencesPreviewPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "synthetic.db")
	ctx := t.Context()
	db := updatesDB(t, path)
	w := profileWindow{}
	w.runner = &game.Runner{}
	u := &w.appUpdates
	u.open(ctx, db, "", nil)
	if u.view.Status != "idle" || u.view.Supported || u.timer != nil || !u.view.Preview || !u.view.Automatic || !u.view.Wifi {
		t.Fatal(u.view)
	}
	manual := updateCommand(t, "1", "check", true)
	w.clientCommand(ctx, manual)
	if u.view.Status != "idle" {
		t.Fatal("hidden window accepted command")
	}
	w.state.Visible = true
	w.clientCommand(ctx, manual)
	if u.view.Status != "unavailable" || u.checked != nil {
		t.Fatal(u.view)
	}
	w.clientCommand(ctx, updateCommand(t, "1", "wifi", false))
	if u.saved == nil {
		t.Fatal("missing write")
	}
	u.committed(<-u.saved)
	if u.view.Wifi || u.view.Status != "idle" {
		t.Fatal(u.view)
	}
	w.clientCommand(ctx, updateCommand(t, "1", "wifi", true))
	if u.saved != nil {
		t.Fatal("stale revision accepted")
	}
	saveUpdate(t, u, "automatic", false)
	u.edit(ctx, updateEdit{u.view.Revision, "wifi", true})
	if u.saved != nil || u.timer != nil {
		t.Fatal("Wi-Fi enabled while automatic off")
	}
	u.close()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = updatesDB(t, path)
	var stable updateOwner
	stable.open(ctx, db, "1.0.0", nil)
	if stable.view.Automatic || stable.view.Wifi || stable.view.Preview || stable.view.Current != "1.0.0" || stable.view.Supported {
		t.Fatal(stable.view)
	}
	stable.edit(ctx, updateEdit{stable.view.Revision, "preview", true})
	stable.close() // normal shutdown flushes the pending write
	var again updateOwner
	again.open(ctx, db, "1.0.0", nil)
	if !again.view.Preview || again.view.Wifi || again.view.Automatic || again.view.Status != "idle" {
		t.Fatal(again.view)
	}
	saveUpdate(t, &again, "preview", false)
	var preview updateOwner
	preview.open(ctx, db, "1.0.0-pre.3", nil)
	if preview.view.Preview || preview.view.Current != "1.0.0-pre.3" {
		t.Fatal(preview.view)
	}
}

// Exercise the real Go selector with in-memory connections only. No listener,
// OS dial, environment URL, installer, file transfer or persistent server.
func syntheticChecker(t *testing.T, paths chan string, block <-chan struct{}) *update.Checker {
	t.Helper()
	data, err := os.ReadFile("../update/testdata/crown-update.json")
	if err != nil {
		t.Fatal(err)
	}
	source, err := update.TestSource("http://127.0.0.1:1234")
	if err != nil {
		t.Fatal(err)
	}
	return &update.Checker{Source: source, Timeout: 3 * time.Second, Dialer: func() update.DialFunc {
		return func(_ context.Context, _, addr string) (net.Conn, error) {
			if addr != "127.0.0.1:1234" {
				return nil, fmt.Errorf("unexpected address")
			}
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				req, err := http.ReadRequest(bufio.NewReader(server))
				if err != nil {
					return
				}
				paths <- req.URL.Path
				if block != nil {
					<-block
				}
				if req.URL.Path == "/download/preview/crown-update.json" {
					fmt.Fprintf(server, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(data), data)
				} else {
					fmt.Fprint(server, "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
				}
			}()
			return client, nil
		}
	}}
}

func TestUpdatePreferencesCheckerAndConsent(t *testing.T) {
	ctx := t.Context()
	paths := make(chan string, 12)
	db := updatesDB(t, ":memory:")
	checker := syntheticChecker(t, paths, nil)
	var dev updateOwner
	dev.open(ctx, db, "", checker)
	dev.check(ctx, true)
	if dev.view.Supported || dev.view.Status != "unavailable" || dev.checked != nil || dev.timer != nil {
		t.Fatal(dev.view)
	}
	var u updateOwner
	u.open(ctx, db, "0.9.0", checker)
	defer u.close()
	if !u.view.Supported || u.timer == nil || u.view.Preview {
		t.Fatal(u.view)
	}
	u.check(ctx, false)
	if u.checked == nil || u.view.Status != "checking" {
		t.Fatal(u.view)
	}
	u.finished(<-u.checked)
	if u.view.Status != "current" || len(paths) != 1 || <-paths != "/latest/download/crown-update.json" {
		t.Fatal(u.view)
	}
	saveUpdate(t, &u, "preview", true)
	saveUpdate(t, &u, "automatic", false)
	u.check(ctx, false)
	if u.timer != nil || u.checked != nil {
		t.Fatal("unsolicited automatic check")
	}
	u.edit(ctx, updateCommand(t, u.view.Revision, "check", true).page.updates)
	pending := u.checked
	u.check(ctx, true)
	if pending == nil || u.checked != pending {
		t.Fatal("manual checks not coalesced")
	}
	u.finished(<-u.checked)
	if u.view.Status != "available" || u.view.Offer != "1.0.0-pre.2" || len(paths) != 2 || <-paths != "/latest/download/crown-update.json" || <-paths != "/download/preview/crown-update.json" {
		t.Fatal(u.view)
	}
	wire, _ := json.Marshal(u.view)
	if strings.Contains(string(wire), "http") || strings.Contains(string(wire), "notes") || strings.Contains(string(wire), "SHA") {
		t.Fatal("private release metadata")
	}
	u.checker = &update.Checker{Source: checker.Source, Dialer: func() update.DialFunc {
		return func(context.Context, string, string) (net.Conn, error) { return nil, fmt.Errorf("private failure") }
	}}
	u.check(ctx, true)
	u.finished(<-u.checked)
	if u.view.Status != "failed" || u.view.Offer != "" {
		t.Fatal(u.view)
	}
}

func TestUpdatePreferencesRevokeAndFailedSave(t *testing.T) {
	db := updatesDB(t, ":memory:")
	paths := make(chan string, 4)
	unblock := make(chan struct{})
	defer close(unblock)
	var u updateOwner
	u.open(t.Context(), db, "1.0.0-pre.1", syntheticChecker(t, paths, unblock))
	defer u.close()
	if _, err := db.Exec("CREATE TRIGGER reject_update BEFORE UPDATE ON crown_updates BEGIN SELECT RAISE(ABORT,'full'); END"); err != nil {
		t.Fatal(err)
	}
	u.check(t.Context(), false)
	pending := u.checked
	select {
	case <-paths:
	case <-time.After(4 * time.Second):
		t.Fatal("check did not start")
	}
	saveUpdate(t, &u, "automatic", false)
	if u.checked != nil || u.timer != nil || u.view.Status != "save" || u.view.Retry != "automatic" || !u.view.Automatic {
		t.Fatal(u.view)
	}
	select {
	case result := <-pending:
		if result.status != "failed" {
			t.Fatal(result)
		}
	case <-time.After(time.Second):
		t.Fatal("check not canceled")
	}
	u.edit(t.Context(), updateEdit{"1", "preview", false})
	u.check(t.Context(), true)
	if u.saved != nil || u.checked != nil || len(paths) != 0 {
		t.Fatal("resumed without retry")
	}
	if _, err := db.Exec("DROP TRIGGER reject_update"); err != nil {
		t.Fatal(err)
	}
	saveUpdate(t, &u, "automatic", false)
	if u.view.Automatic || u.view.Status != "idle" || u.timer != nil || u.view.Retry != "" {
		t.Fatal(u.view)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	var broken updateOwner
	broken.open(t.Context(), db, "1.0.0", u.checker)
	broken.check(t.Context(), true)
	if broken.view.Status != "read" || broken.checked != nil || broken.timer != nil {
		t.Fatal(broken.view)
	}
}
