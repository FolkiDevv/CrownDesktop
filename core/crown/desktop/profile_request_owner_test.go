package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

const ownerURL = "http://one.example.test/sub/a"
const ownerFirst = "SYNTHETIC00001"
const ownerNext = "SYNTHETIC00002"

// Only net.Pipe, including redirects. No peer launch or endpoint.
func requestOwnerFixture(t *testing.T) *profileWindow {
	t.Helper()
	w := repairFixture(t, telemetryOwnerDir(t))
	w.source.library.options = LibraryOptions{AllowURL: func(raw string) bool {
		return raw == ownerURL || raw == "http://two.example.test/sub/b" || raw == ownerURL+"/next"
	}}
	w.source.library.peer = &telemetryPeerPolicy{}
	return w
}

func ownerReply(w *profileWindow, hwid, redirect, body string) {
	rev := w.list.generation
	l := w.source.library
	l.identity = func(version, id int64, raw string) http.Header {
		if raw != ownerURL || version != rev || id != 1 || hwid == "" {
			return nil
		}
		return http.Header{"x-hwid": {hwid}}
	}
	l.options.Fetcher.DialContext = func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			server.SetDeadline(time.Now().Add(3 * time.Second))
			req, err := http.ReadRequest(bufio.NewReader(server))
			if err != nil {
				return
			}
			req.Body.Close()
			expected := hwid
			if req.Host != "one.example.test" {
				expected = ""
			}
			if req.Header.Get("X-Hwid") != expected || len(req.Header.Values("X-Hwid")) > 1 {
				return
			}
			if redirect != "" && req.URL.Path == "/sub/a" {
				fmt.Fprintf(server, "HTTP/1.1 302 Found\r\nLocation: %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", redirect)
				return
			}
			fmt.Fprintf(server, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
		}()
		return client, nil
	}
}

func ownerState(t *testing.T, w *profileWindow) subscription.State {
	t.Helper()
	var raw, prefs []byte
	var s subscription.State
	var rev int64
	if w.source.DB.QueryRow(readLibrary).Scan(&rev, &prefs, &raw) != nil || rev != w.list.generation ||
		bytes.Contains(raw, []byte("SYNTHETIC")) || bytes.Contains(prefs, []byte("SYNTHETIC")) ||
		json.Unmarshal(raw, &s) != nil || len(s.Groups) != 1 || s.Groups[0].UpdatedAt.IsZero() {
		t.Fatal("missing or contaminated commit")
	}
	return s
}

func ownerDecision(t *testing.T, w *profileWindow, decision peerDecision, claim string, want bool) {
	t.Helper()
	s := ownerState(t, w)
	p := w.source.library.peer
	p.decision = func(rev, id int64, raw string) (peerDecision, string) {
		if rev != w.list.generation || id != 1 || raw != ownerURL {
			t.Fatal("wrong consent key")
		}
		return decision, claim
	}
	w.peer = &profileTelemetryPeer{policy: *p, hashes: []string{telemetry.DomainHash("one.example.test")}}
	defer func() { w.peer = nil }()
	if _, ok := w.peerRoster(w.list.generation-1, s.Groups); ok {
		t.Fatal("stale roster")
	}
	members, ok := w.peerRoster(w.list.generation, s.Groups)
	if ok != want || (!ok && len(members) != 0) || (ok && (len(members) != 1 || members[0].subscription.HWID != claim)) {
		t.Fatal("incorrect consent or identity")
	}
}

func TestRequestOwnerCommit(t *testing.T) {
	w := requestOwnerFixture(t)
	ownerReply(w, ownerFirst, "", libA)
	w.handle(t.Context(), command{Action: "import", URL: ownerURL})
	if w.pending == nil || len(w.list.requestIdentities) != 0 {
		t.Fatal("unconfirmed fetch")
	}
	w.answer(t.Context(), w.question, true)
	importWait(t, w)
	ownerDecision(t, w, peerGranted, ownerFirst, true)
	ownerDecision(t, w, peerRevoked, "", true)
	ownerDecision(t, w, peerGranted, ownerFirst, false)
	ownerReply(w, ownerNext, "", libB)
	importText(t, w, ownerURL)
	ownerDecision(t, w, peerGranted, ownerNext, true)
	ownerDecision(t, w, peerGranted, ownerFirst, false)
	ownerReply(w, ownerFirst, "", libA)
	importText(t, w, ownerURL)
	ownerDecision(t, w, 0, "", false)
	ownerReply(w, "", "", libB)
	importText(t, w, ownerURL)
	ownerDecision(t, w, peerGranted, ownerNext, false)
}

func TestRequestOwnerRollback(t *testing.T) {
	w := requestOwnerFixture(t)
	ownerReply(w, ownerFirst, "", libA)
	importText(t, w, ownerURL)
	before := ownerState(t, w).Groups[0]
	ownerReply(w, ownerNext, "", "")
	importText(t, w, ownerURL)
	if g := ownerState(t, w).Groups[0]; g.TriedAt.IsZero() || !g.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatal("rejected response replaced group")
	}
	ownerDecision(t, w, peerGranted, ownerFirst, true)
	rev := w.list.generation
	if _, err := w.source.DB.Exec("CREATE TRIGGER reject_update BEFORE UPDATE ON crown_records BEGIN SELECT RAISE(ABORT,'rollback'); END"); err != nil {
		t.Fatal("rollback fixture failed")
	}
	ownerReply(w, ownerNext, "", libB)
	importText(t, w, ownerURL)
	if w.list.generation != rev || w.state.Phase != "failed" {
		t.Fatal("partial transaction")
	}
	ownerDecision(t, w, peerGranted, ownerFirst, true)
	if _, err := w.source.DB.Exec("DROP TRIGGER reject_update"); err != nil {
		t.Fatal("rollback cleanup failed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	get := w.source.library.identity
	w.source.library.identity = func(rev, id int64, url string) http.Header { cancel(); return get(rev, id, url) }
	_, _, err := w.source.importProfiles(ctx, w.list, subscription.Plan{}, 1)
	if err == nil || ctx.Err() == nil {
		t.Fatal("canceled fetch committed")
	}
	ownerDecision(t, w, peerGranted, ownerFirst, true)
}

func TestRequestOwnerRedirect(t *testing.T) {
	w := requestOwnerFixture(t)
	ownerReply(w, ownerFirst, ownerURL+"/next", libA)
	importText(t, w, ownerURL)
	ownerDecision(t, w, peerGranted, ownerFirst, true)
	ownerReply(w, ownerNext, "http://two.example.test/sub/b", libB)
	importText(t, w, ownerURL)
	if !ownerState(t, w).Groups[0].TriedAt.IsZero() || len(w.list.requestIdentities) != 0 {
		t.Fatal("foreign redirect retained identity or failed to import")
	}
	ownerDecision(t, w, peerGranted, ownerNext, false)
}

func TestRequestOwnerInvalidation(t *testing.T) {
	for _, query := range []string{"UPDATE groups SET archive=1", "UPDATE crown_library SET revision=revision+1", "UPDATE crown_records SET records=x'00'"} {
		w := requestOwnerFixture(t)
		ownerReply(w, ownerFirst, "", libA)
		importText(t, w, ownerURL)
		ownerDecision(t, w, peerGranted, ownerFirst, true)
		if _, err := w.source.DB.Exec(query); err != nil {
			t.Fatal("source mutation failed")
		}
		w.scheduleRefresh(t.Context())
		if len(w.list.requestIdentities) != 0 {
			t.Fatal("invalidated roster retained identity")
		}
	}
}

func TestRequestOwnerAmbiguousSettings(t *testing.T) {
	for _, h := range []http.Header{nil, {"X-Hwid": {ownerFirst, ownerNext}}, {"x-hwid": {ownerFirst}, "X-Hwid": {ownerNext}}, {"X-Hwid": {" " + ownerFirst}}, {"X-Hwid": {ownerFirst + "\r\n"}}, {"Authorization": {ownerFirst}}} {
		var a acceptedRequestIdentity
		if a.authorized(h, subscription.Group{ID: 1, URL: ownerURL}) != nil || a.group != 0 {
			t.Fatal("invalid provider credentials accepted")
		}
	}
}

func TestRequestOwnerPlaceholder(t *testing.T) {
	w := requestOwnerFixture(t)
	ownerReply(w, ownerFirst, "", "ss://YWVzLTEyOC1nY206cGFzcw@0.0.0.0:1#Expired")
	importText(t, w, ownerURL)
	if g := ownerState(t, w).Groups[0]; g.Notice != subscription.NoticePlaceholders || len(w.list.requestIdentities) != 0 {
		t.Fatal("placeholder became eligible")
	}
	ownerDecision(t, w, peerGranted, ownerFirst, false)
}

func TestRequestOwnerLateCancel(t *testing.T) {
	w := requestOwnerFixture(t)
	ownerReply(w, ownerFirst, "", libA)
	w.handle(t.Context(), command{Action: "import", URL: ownerURL})
	w.answer(t.Context(), w.question, true)
	select {
	case r := <-w.importDone:
		if r.err != nil || len(r.list.requestIdentities) != 1 {
			t.Fatal("missing committed candidate")
		}
		w.handle(t.Context(), command{Action: "cancel"})
		w.finishImport(t.Context(), r)
	case <-time.After(5 * time.Second):
		w.stopImport()
		t.Fatal("missing result")
	}
	ownerDecision(t, w, peerGranted, ownerFirst, false)
}
