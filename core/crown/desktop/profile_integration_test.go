package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
)

// Exercise the same transaction-to-request boundary as Connect without
// creating a manager, child process, network connection or OS adapter.
func clientRequest(t *testing.T, w *profileWindow, c *ProfileConnector) (connection.Request, error) {
	t.Helper()
	ctx := t.Context()
	tx, err := w.source.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var generation int64
	var prefs []byte
	if tx.QueryRowContext(ctx, readLibrarySettings).Scan(&generation, &prefs) != nil || generation != w.list.generation {
		t.Fatal("snapshot differs")
	}
	c.routes = w.list.routes
	c.protection = w.list.protection
	c.system = w.list.system
	if w.list.view.Selection.Effective.Kind != routing.ChoiceServer {
		c.selectorURL = profileCheckURL
	}
	return c.verifiedRequest(ctx, tx, w.list.view, prefs)
}

func clientEdit(t *testing.T, w *profileWindow, action, field string) {
	t.Helper()
	var p profilePacket
	w.clientViews(&p)
	if p.Pages == nil || p.Pages.Routing == nil || p.Pages.Protection == nil {
		t.Fatal("missing page data")
	}
	var revision string
	switch action {
	case "routing":
		revision = p.Pages.Routing.Revision
		field = `"reconnect":false,` + field
	case "protection":
		revision = p.Pages.Protection.Revision
	default:
		t.Fatal("unexpected action")
	}
	line := fmt.Sprintf(`{"id":2,"action":%q,"value":{"revision":%q,%s}}`, action, revision, field)
	cmd, err := profileCommand(line, 1, profileProtocol, true)
	if err != nil {
		t.Fatal(err)
	}
	w.clientCommand(t.Context(), cmd)
}

func clientSaved(t *testing.T, w *profileWindow) {
	t.Helper()
	if w.choiceDone == nil {
		t.Fatal("edit not submitted", w.routeError, w.protectionIssue)
	}
	select {
	case result := <-w.choiceDone:
		if w.routePreflight(t.Context(), result.err) {
			t.Fatal("unexpected reconnect")
		}
		w.finishChoice(result)
		w.routeSaved(t.Context(), result.err)
		w.protectionSaved(result.err)
		if result.err != nil {
			t.Fatal(result.err)
		}
	case <-time.After(5 * time.Second):
		w.stopChoice()
		t.Fatal("edit not completed")
	}
}

func TestClientVMRefusesProtectionAndRouting(t *testing.T) {
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	importText(t, w, libA)
	before := w.list.generation
	for _, edit := range [][2]string{
		{"routing", `"mode":"smart"`},
		{"protection", `"tun":true`},
		{"protection", `"grant":true`},
		{"protection", `"kill_switch":true`},
		{"protection", `"remote_dns":"https://1.1.1.1/dns-query"`},
	} {
		clientEdit(t, w, edit[0], edit[1])
		if w.choiceDone != nil || w.cancel != nil || w.list.generation != before {
			t.Fatal("stand policy changed")
		}
	}
	called := false
	connector := ProfileConnector{allowPlan: func(_ context.Context, b []byte) bool {
		called = json.Valid(b)
		return false
	}}
	if r, err := clientRequest(t, w, &connector); !called || !errors.Is(err, connection.ErrUnsupported) || len(r.Config) != 0 {
		t.Fatal("final stand gate bypassed", err)
	}
	if _, err := clientRequest(t, w, &ProfileConnector{protected: true}); err == nil {
		t.Fatal("proxy plan accepted as protected")
	}
}

// Use only generated test records. A fresh, ordinary library may construct
// plans, but the test never starts one or contacts the test hostname.
func TestClientRoutingAndDNSComposeAtConnect(t *testing.T) {
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	w.source.library.options = freshOptions(false)
	importText(t, w, libA)
	base, err := clientRequest(t, w, &ProfileConnector{})
	if err != nil {
		t.Fatal(err)
	}
	clientEdit(t, w, "routing", `"mode":"smart"`)
	clientSaved(t, w)
	smart, err := clientRequest(t, w, &ProfileConnector{})
	if err != nil || smart.Mode != base.Mode || smart.Listener != base.Listener || !bytes.Contains(smart.Config, []byte("www.gstatic.com")) || !bytes.Contains(smart.Config, []byte("rule_set")) {
		t.Fatal("missing smart route or verified proxy probe", err)
	}
	clientEdit(t, w, "protection", `"remote_dns":"https://1.1.1.1/dns-query"`)
	if w.choiceDone != nil {
		t.Fatal("custom DNS overwrote route")
	}
	clientEdit(t, w, "routing", `"mode":"proxy"`)
	clientSaved(t, w)
	clientEdit(t, w, "protection", `"remote_dns":"https://1.1.1.1/dns-query"`)
	clientSaved(t, w)
	w.list, err = w.source.load(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	dns, err := clientRequest(t, w, &ProfileConnector{})
	if err != nil || dns.Mode != base.Mode || dns.Listener != base.Listener || !bytes.Contains(dns.Config, []byte("1.1.1.1")) || bytes.Contains(dns.Config, []byte("rule_set")) {
		t.Fatal("DNS or proxy did not survive reload", err)
	}
	clientEdit(t, w, "routing", `"mode":"smart"`)
	if w.choiceDone != nil {
		t.Fatal("route overwrote custom DNS")
	}
	clientEdit(t, w, "protection", `"reset_dns":true`)
	clientSaved(t, w)
	reset, err := clientRequest(t, w, &ProfileConnector{})
	if err != nil || !bytes.Equal(reset.Config, base.Config) {
		t.Fatal("base request not restored", err)
	}
}

func TestClientTUNOnlyOnCatalogStream(t *testing.T) {
	w := clientFixture(t, filepath.Join(t.TempDir(), "copy"))
	w.list.protection.Tun = true
	w.idle()
	if w.state.Scope != "tun" {
		t.Fatal("missing protected method")
	}
	for _, version := range []int{1, protocolVersion} {
		if _, err := w.frames(version); err == nil {
			t.Fatal("unnegotiated TUN")
		}
		if _, err := profileFrame(w.state, version); err == nil {
			t.Fatal("stand frame claimed TUN")
		}
	}
	lines, err := w.frames(profileProtocol)
	if err != nil || !bytes.Contains([]byte(lines[len(lines)-1]), []byte(`"scope":"tun"`)) {
		t.Fatal("missing v4 method", err)
	}
}

func TestClientRendererLocale(t *testing.T) {
	t.Setenv("LANG", "C.UTF-8")
	t.Setenv("LC_MESSAGES", "ru_KZ.UTF-8")
	t.Setenv("LC_ALL", "C")
	t.Setenv("CROWN_UI_LANG", "en")
	t.Setenv("THRONE_GUARD", "1")
	t.Setenv("CROWN_API_KEY", "sensitive")
	env := rendererEnvironment(nil)
	for _, s := range []string{"LANG=C.UTF-8", "LC_MESSAGES=ru_KZ.UTF-8", "LC_ALL=C", "CROWN_UI_LANG=en"} {
		if !slices.Contains(env, s) {
			t.Fatal("missing", s)
		}
	}
	if slices.Contains(env, "THRONE_GUARD=1") || slices.Contains(env, "CROWN_API_KEY=sensitive") {
		t.Fatal("unexpected renderer environment")
	}
	t.Setenv("CROWN_UI_LANG", "sensitive")
	if slices.Contains(rendererEnvironment(nil), "CROWN_UI_LANG=sensitive") {
		t.Fatal("invalid override passed through")
	}
}
