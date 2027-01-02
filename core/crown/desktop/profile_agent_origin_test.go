package desktop

import (
	"net/http"
	"testing"

	"ThroneCore/crown/subscription"
)

func TestSourceParametersAgentOrigin(t *testing.T) {
	const agent = "Override/2"
	const same = "http://127.0.0.1:18080/next"
	const away = "http://127.0.0.1:18081/away"
	const back = "http://127.0.0.1:18080/back"
	for _, origin := range []string{"manual", "timer"} {
		t.Run(origin, func(t *testing.T) {
			w, stub := parameterFixture(t)
			providerSend(t, w, "save_source_parameters", parameterEdit{parameterToken(t, w), "set", agent, 1})
			parameterFinish(t, w, true)
			opts := &w.source.library.options
			opts.AllowURL = func(u string) bool { return u == parameterURL || u == same || u == away || u == back }
			opts.Fetcher.AllowRedirect = nil
			// The fixture already fetched once. A return to the original port is
			// still part of the redirected request, unlike the next manual refresh.
			hops := []struct{ url, ua string }{
				{parameterURL, agent}, {same, agent}, {away, subscription.DefaultUserAgent},
				{back, subscription.DefaultUserAgent}, {parameterURL, agent},
			}
			stub.reply = func(r *http.Request, i int) (int, string, string) {
				n := i - 2
				if n < 0 || n >= len(hops) {
					t.Error("unexpected request")
					return 500, "", ""
				}
				hop := hops[n]
				if "http://"+r.Host+r.RequestURI != hop.url || r.UserAgent() != hop.ua || r.Header.Values("X-Hwid") != nil || r.Header.Values("Referer") != nil {
					t.Error("wrong target or headers on hop", i)
				}
				if n < 3 {
					return 302, "", hops[n+1].url
				}
				if n == 3 {
					return 200, libA + "\n" + libB, ""
				}
				return 200, libA, ""
			}
			for pass := 0; pass < 2; pass++ {
				before := w.list.generation
				timer := pass == 0 && origin == "timer"
				if timer {
					w.preferences.current.RefreshHours = 12
					w.preferences.desired = w.preferences.current
					w.scheduleRefresh(t.Context())
					if w.refresh == nil || w.due == 0 {
						t.Fatal("missing scheduled target")
					}
					w.startDue(t.Context())
				} else {
					eligibilityManual(t, w)
				}
				r := eligibilityResult(t, w)
				w.finishImport(t.Context(), r)
				g := ownerState(t, w).Groups[0]
				if r.err != nil || r.notice != "" || r.automatic != timer || w.list.generation != before+1 || stub.calls.Load() != int32(5+pass) ||
					g.URL != parameterURL || g.UserAgent != agent || len(g.Records) != 2-pass || g.Records[0].Raw != libA || pass == 0 && g.Records[1].Raw != libB {
					t.Fatal("wrong commit or lost subscription override on pass", pass)
				}
			}
		})
	}
}
