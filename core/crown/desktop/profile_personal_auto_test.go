package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
)

// Use the same selection and durable write as a click on the first enabled
// server. Some tests specifically exercise fixed-only features such as ping.
func selectFirstFixed(t *testing.T, w *profileWindow) {
	t.Helper()
	managedPick(t, w, available, "")
	if w.list.view.Selection.Stored.Kind != routing.ChoiceServer {
		t.Fatal("fixed choice did not persist")
	}
}

func TestPersonalAutoReopen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "library")
	open := func() *profileWindow {
		w := repairFixture(t, dir)
		w.source.library.options = freshOptions(false)
		return w
	}
	w := open()
	initial := w.list.settings
	importText(t, w, "socks://west.example.test:1081#West")
	check := func() {
		t.Helper()
		s := w.list.view.Selection
		if w.list.settings != initial || s.Stored != routing.AutoChoice() || s.Effective != s.Stored || s.Lost != "" ||
			w.state.Phase != "ready" || w.state.Server != "Auto" || w.state.Port != 2080 || w.cancel != nil ||
			len(w.list.rows) != 2 || !w.list.rows[0].Selected || w.list.rows[0].Availability != "auto" ||
			w.list.rows[1].Name != "West" || w.list.rows[1].Selected || !w.list.rows[1].Selectable {
			t.Fatal("unexpected Auto state", s, w.state.Phase)
		}
		c := &ProfileConnector{}
		req, err := clientRequest(t, w, c)
		if err != nil || req.ProfileID != catalog.AutoID || len(c.members) != 1 ||
			!bytes.Contains(req.Config, []byte(`"type":"socks"`)) {
			t.Fatal("West was not the sole Auto member", err)
		}
	}
	check()
	if err := w.source.DB.Close(); err != nil {
		t.Fatal(err)
	}
	w = open()
	check()
}

func TestPersonalExplicitChoice(t *testing.T) {
	w := repairFixture(t, filepath.Join(t.TempDir(), "multiple"))
	w.source.library.options = freshOptions(false)
	importText(t, w, libA+"\n"+libB)
	managedPlan(t, w, 2)
	selectFirstFixed(t, w)
	saved := w.list.view.Selection.Stored
	importText(t, w, strings.Replace(libA, "one.example.test", "third.example.test", 1))
	if len(w.list.ids) != 3 || w.list.view.Selection.Stored != saved || w.list.label != "DE" {
		t.Fatal("later import replaced an explicit choice")
	}
}

func TestPersonalAutoMembershipAndRefusal(t *testing.T) {
	const unreachable = "socks://192.0.2.1:1081#Unavailable"
	w := repairFixture(t, filepath.Join(t.TempDir(), "copy"))
	w.source.library.options = freshOptions(false)
	importText(t, w, unreachable+"\n"+libA+"\n"+libB)
	if len(w.list.rows) != 4 || len(w.list.ids) != 2 || w.list.rows[1].Availability != "unreachable" || w.list.rows[1].Selectable {
		t.Fatal("storage-only record lost or selectable")
	}
	managedPlan(t, w, 2)
	ctx, config := experiencePlan(t, w)
	if sessionExperience(ctx) == nil || !bytes.Contains(config, []byte(`"type":"auto-selector"`)) ||
		bytes.Contains(config, []byte("192.0.2.1")) || !w.list.routes.plain() || w.traffic != nil {
		t.Fatal("unexpected personal learning, membership or traffic scope")
	}
	experienceEdit(t, w, "off")
	if sessionExperience(w.experienceSession(t.Context())) != nil {
		t.Fatal("learning survived opt-out")
	}
	managedPlan(t, w, 2)
	for _, change := range []string{
		"UPDATE groups SET front_proxy_id=7",
		"UPDATE groups SET route_id=1",
		"UPDATE profiles SET outbound_json=replace(outbound_json,'one.example.test','changed.example.test')",
	} {
		func() {
			tx, err := w.source.DB.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			var prefs []byte
			if err = tx.QueryRow("SELECT prefs FROM crown_library").Scan(&prefs); err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec(change); err != nil {
				t.Fatal(err)
			}
			c := ProfileConnector{selectorURL: profileCheckURL, routes: w.list.routes, protection: w.list.protection}
			if req, err := c.verifiedRequest(t.Context(), tx, w.list.view, prefs); err == nil || len(req.Config) != 0 {
				t.Fatal("changed route or membership fell back to a fixed server")
			}
		}()
	}
}

func TestPersonalAutoStand(t *testing.T) {
	const relay = "ss://YWVzLTEyOC1nY206cGFzcw@relay.crown.test:4888#Relay"
	w := repairFixture(t, filepath.Join(t.TempDir(), "stand"))
	importText(t, w, relay)
	if w.experienceView().Available || sessionExperience(w.experienceSession(t.Context())) != nil ||
		routeSnapshot(t, w).Editable || w.source.library.options.check.url != relayHealthURL {
		t.Fatal("stand gained non-stand capabilities")
	}
	// Inspect the exact selector before DNS. Do not resolve even a synthetic host.
	check := func(allow func(context.Context, []byte) bool) {
		t.Helper()
		tx, err := w.source.DB.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		var prefs []byte
		if err = tx.QueryRow("SELECT prefs FROM crown_library").Scan(&prefs); err != nil {
			t.Fatal(err)
		}
		c := ProfileConnector{selectorURL: relayHealthURL, allowPlan: allow, routes: w.list.routes, protection: w.list.protection}
		if req, err := c.verifiedRequest(t.Context(), tx, w.list.view, prefs); !errors.Is(err, connection.ErrUnsupported) || len(req.Config) != 0 {
			t.Fatal("bypassed stand refusal", err)
		}
	}
	inspected := false
	check(func(_ context.Context, data []byte) bool {
		var p struct {
			Outbounds []struct{ Type, Server, URL, Method string }
		}
		if json.Unmarshal(data, &p) != nil || len(p.Outbounds) != 2 || p.Outbounds[0].Type != routing.SelectorType ||
			p.Outbounds[0].URL != relayHealthURL || p.Outbounds[1].Server != "relay.crown.test" ||
			p.Outbounds[1].Type != "shadowsocks" || p.Outbounds[1].Method != "aes-128-gcm" || bytes.Contains(data, []byte(profileCheckURL)) {
			t.Fatal("wrong stand plan")
		}
		inspected = true
		return false
	})
	if !inspected {
		t.Fatal("stand policy skipped")
	}
	importText(t, w, libA)
	if len(w.list.ids) != 2 || w.list.view.Selection.Stored != routing.AutoChoice() {
		t.Fatal("mixed catalog missing")
	}
	check(w.source.library.options.allowPlan) // Non-relay member rejected before DNS.
}

// Drive the normal subscription path entirely over an in-memory pipe.
func TestPersonalSubscriptionSelection(t *testing.T) {
	w := repairFixture(t, filepath.Join(t.TempDir(), "copy"))
	const url = "http://127.0.0.1:18080/sub"
	w.source.library.options.Fetcher.DialContext = func(context.Context, string, string) (net.Conn, error) {
		client, peer := net.Pipe()
		go func() {
			defer peer.Close()
			peer.SetDeadline(time.Now().Add(3 * time.Second))
			if req, err := http.ReadRequest(bufio.NewReader(peer)); err == nil && req.URL.Path == "/sub" {
				req.Body.Close()
				fmt.Fprintf(peer, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(libA), libA)
			}
		}()
		return client, nil
	}
	importText(t, w, url)
	saved := w.list.view.Selection.Stored
	if saved.Kind != routing.ChoiceServer || w.list.label != "DE" || len(w.list.view.Servers.Subscriptions) != 1 {
		t.Fatal("first subscription lost its initial fixed server")
	}
	importText(t, w, libB)
	importText(t, w, url)
	if w.list.view.Selection.Stored != saved || w.list.label != "DE" || len(w.list.ids) != 2 {
		t.Fatal("personal import or refresh changed the subscription selection")
	}
	managedPick(t, w, "auto", "Auto")
	managedPlan(t, w, 1)
	if sel, err := w.list.view.Selector(); err != nil || sel.Spec.Members()[0] != saved.Server {
		t.Fatal("Auto did not prioritize the subscription", err)
	}
}
