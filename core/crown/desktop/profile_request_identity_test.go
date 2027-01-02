package desktop

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

func TestCommittedRequestIdentity(t *testing.T) {
	const raw = "https://one.example.test/sub/a"
	stamp := time.Unix(100, 0)
	w := &profileWindow{source: ProfileSource{systemDir: "private", library: &profileLibrary{options: freshOptions(false)}}}
	w.list.generation = 3
	source := sourceSummary{host: "one.example.test", group: 7, records: 1, updated: stamp}
	w.browser = sourceBrowser{items: []sourceSummary{source}, disabled: map[int64]bool{}}
	a := acceptedRequestIdentity{revision: 3, group: 7, updatedAt: stamp, request: telemetry.Subscription{URL: raw, HWID: "SYNTHETIC00001"}}
	check := func(rev, id int64, url string, b *acceptedRequestIdentity, want string) {
		t.Helper()
		got, ok := w.requestHWID(rev, id, url, b)
		if ok != (want != "") || got != want {
			t.Fatal("wrong request identity availability or value")
		}
	}
	check(3, 7, raw, &a, a.request.HWID)
	check(3, 7, raw, nil, "") // withdrawal cannot reuse the previous answer
	check(3, 8, raw, &a, "")
	check(3, 7, raw+"?other", &a, "")
	check(3, 7, "https://ONE.example.test/sub/a", &a, "")
	empty := a
	empty.request.HWID = ""
	check(3, 7, raw, &empty, "")
	w.browser.disabled[7] = true
	check(3, 7, raw, &a, "")
	delete(w.browser.disabled, 7)
	w.browser.unavailable = true
	check(3, 7, raw, &a, "")
	w.browser.unavailable = false
	w.browser.items = nil
	check(3, 7, raw, &a, "")
	w.browser.items = []sourceSummary{source, source}
	check(3, 7, raw, &a, "")
	w.browser.items = []sourceSummary{source}
	next := a
	next.revision++
	next.request.HWID = "SYNTHETIC00002"
	check(4, 7, raw, &next, "") // pending or rolled back
	check(3, 7, raw, &a, a.request.HWID)
	w.list.generation++
	check(3, 7, raw, &a, "")
	check(4, 7, raw, &a, "")
	w.browser.items[0].updated = stamp.Add(time.Second)
	check(4, 7, raw, &next, "") // same URL but a different accepted refresh
	next.updatedAt = w.browser.items[0].updated
	check(4, 7, raw, &next, next.request.HWID)
	w.source.library.options = freshOptions(true)
	check(4, 7, raw, &next, "")
}

// Exercise the private updater over an in-memory pipe. A successful response
// alone supplies no identity. A failed projection cannot advance the roster.
func TestCommittedRequestIdentityPrivateFetch(t *testing.T) {
	w := repairFixture(t, filepath.Join(t.TempDir(), "copy"))
	const raw = "http://127.0.0.1:18080/sub"
	opts := &w.source.library.options
	opts.allowPlan = nil
	observed := make(chan bool, 2)
	opts.Fetcher.DialContext = func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			server.SetDeadline(time.Now().Add(3 * time.Second))
			req, err := http.ReadRequest(bufio.NewReader(server))
			if err != nil {
				observed <- false
				return
			}
			req.Body.Close()
			observed <- req.URL.Path == "/sub" && len(req.Header.Values("X-Hwid")) == 0
			fmt.Fprintf(server, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(libA), libA)
		}()
		return client, nil
	}
	read := func() (int64, []byte) {
		t.Helper()
		var rev int64
		var prefs, records []byte
		if w.source.DB.QueryRow(readLibrary).Scan(&rev, &prefs, &records) != nil {
			t.Fatal("missing committed state")
		}
		return rev, records
	}
	importText(t, w, raw)
	if len(w.browser.items) != 1 || len(observed) != 1 || !<-observed {
		t.Fatal("expected one private fetch without an identity")
	}
	rev, records := read()
	id := w.browser.items[0].group
	if got, ok := w.requestHWID(rev, id, raw, nil); ok || got != "" {
		t.Fatal("invented a binding")
	}
	if _, err := w.source.DB.Exec("CREATE TRIGGER stop_write BEFORE UPDATE ON crown_records BEGIN SELECT RAISE(ABORT,'rollback'); END"); err != nil {
		t.Fatal("rollback fixture failed")
	}
	if _, _, err := w.source.importProfiles(t.Context(), w.list, subscription.Plan{}, id); err == nil || len(observed) != 1 || !<-observed {
		t.Fatal("expected a failed commit after the second private fetch")
	}
	after, saved := read()
	if after != rev || !bytes.Equal(saved, records) {
		t.Fatal("partial subscription write")
	}
	candidate := acceptedRequestIdentity{revision: rev + 1, group: id, updatedAt: w.browser.items[0].updated, request: telemetry.Subscription{URL: raw, HWID: "SYNTHETIC00002"}}
	if got, ok := w.requestHWID(rev+1, id, raw, &candidate); ok || got != "" {
		t.Fatal("published a rolled-back request")
	}
}
