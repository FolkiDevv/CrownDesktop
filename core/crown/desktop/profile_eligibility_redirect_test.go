package desktop

import (
	"net/http"
	"testing"
)

// The owner rejects a return to the original host even though the
// fetcher would continue without the original identity headers.
func TestEligibilityReturnHop(t *testing.T) {
	w, stub := eligibilityOwner(t)
	w.source.library.identity = func(int64, int64, string) http.Header { return http.Header{"X-Hwid": {ownerFirst}} }
	stub.reply = func(r *http.Request, n int) (int, string, string) {
		if n == 1 {
			if r.Header.Get("X-Hwid") != ownerFirst {
				t.Error("missing original header")
			}
			return 302, "", "http://two.example.test/sub/b"
		}
		if r.Referer() != "" || r.Header.Get("X-Hwid") != "" {
			t.Errorf("identity present after host change on request %d", n)
		}
		if n == 2 {
			return 302, "", ownerURL + "/next"
		}
		return 200, libA, ""
	}
	importText(t, w, ownerURL)
	if stub.calls.Load() != 2 || w.state.Phase != "failed" || w.list.generation != 1 || len(w.list.requestIdentities) != 0 {
		t.Fatal("identity-bearing return hop allowed")
	}
}
