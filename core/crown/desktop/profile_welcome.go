package desktop

import (
	"context"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"ThroneCore/crown/desktop/importplan"
	"ThroneCore/crown/subscription"
)

// Only the owner writes the offer. The activation listener may revoke
// the empty guard pipe independently of a blocked catalog delivery.
type welcomeGuard struct {
	writer *os.File
	closed atomic.Bool
}

func (g *welcomeGuard) revoke() {
	if g != nil && !g.closed.Swap(true) {
		g.writer.Close()
	}
}

type welcomeView struct {
	Stage string `json:"stage"`
	Token string `json:"token"`
}
type welcomeOffer struct {
	guard    *welcomeGuard
	view     *welcomeView
	expires  time.Time
	question int64
}
type welcomeReply struct {
	token, op, text string
	question        int64
}

func (r *welcomeReply) decode(raw []byte) bool {
	var m map[string]json.RawMessage
	if jsonv2.Unmarshal(raw, &m) != nil || len(m) != 2 || jsonv2.Unmarshal(m["token"], &r.token) != nil || len(r.token) != 32 {
		return false
	}
	if b, err := hex.DecodeString(r.token); err != nil || hex.EncodeToString(b) != r.token {
		return false
	}
	for k, v := range m {
		if k == "token" {
			continue
		}
		r.op = k
		switch k {
		case "ready", "dismiss":
			return string(v) == "true"
		case "text":
			return jsonv2.Unmarshal(v, &r.text) == nil && len(r.text) > 0 && len(r.text) <= 4096
		case "confirm":
			return jsonv2.Unmarshal(v, &r.question) == nil && r.question > 0
		}
	}
	return false
}

func welcomeEnvironment(lookup func(string) (string, bool)) bool {
	for _, k := range []string{"CROWN_LIBRARY_TEST_VM", "CROWN_PROFILE_TEST_VM", "CROWN_WINDOW_TEST_VM", "CROWN_STAND_SHOW_KEY", "CROWN_STAND_TOGGLE_KEY", "CROWN_LIBRARY_CHECK_PATH", "CROWN_OFFLINE", "CROWN_NO_CLIPBOARD", "CI"} {
		if _, ok := lookup(k); ok {
			return false
		}
	}
	return true
}

func (w *profileWindow) prepareWelcome(ctx context.Context, action string) *os.File {
	l := w.source.library
	if l == nil || !l.firstWelcome {
		return nil
	}
	l.firstWelcome = false
	// ExtraFiles is unavailable on Windows. Do not silently downgrade.
	if (runtime.GOOS != "darwin" && runtime.GOOS != "linux") || action != "SHOW" || w.greeted || !w.freshWelcome(ctx) {
		return nil
	}
	r, writer, err := os.Pipe()
	if err != nil {
		return nil
	}
	w.welcome.guard = &welcomeGuard{writer: writer}
	return r
}

func (w *profileWindow) freshWelcome(ctx context.Context) bool {
	l := w.source.library
	queued := 0
	if w.queue != nil {
		queued = w.queue.Len()
	}
	asking := w.welcome.question != 0
	if ctx.Err() != nil || !w.source.supportsSelectors() || l.options.allowPlan != nil || l.telemetryStand != nil || l.peer != nil || l.identity != nil || w.stand != nil || w.peer != nil ||
		w.runner == nil || !w.state.Visible || w.state.Phase != "empty" || w.state.Error != "" || w.list.generation != 1 || len(w.list.rows) != 0 || w.list.port != 0 ||
		w.preferences.current.Onboarded || w.preferences.desired.Onboarded || w.preferences.written != nil || w.startupState.Connect ||
		w.cancel != nil || w.importDone != nil || w.choiceDone != nil || w.repaired != nil || w.restoreRequired() || w.rejected != "" || w.fetching != "" ||
		w.question != w.welcome.question || (w.pending != nil) != asking || queued > 1 || (queued == 1) != asking {
		return false
	}
	// A revision alone cannot prove freshness. Check the original preferences
	// and allocation state, including stored-only and archived imports.
	var data []byte
	var s subscription.State
	return w.source.DB.QueryRowContext(ctx, `SELECT records FROM crown_library JOIN crown_records USING(id)
 JOIN crown_interface USING(id) WHERE id=1 AND revision=1 AND prefs=? AND onboarded=0
 AND NOT EXISTS(SELECT 1 FROM groups) AND NOT EXISTS(SELECT 1 FROM profiles)
 AND NOT EXISTS(SELECT 1 FROM settings WHERE key IN ('import_clipboard_seen','import_clipboard_declined'))`, []byte(freshPreferences)).Scan(&data) == nil &&
		jsonv2.Unmarshal(data, &s) == nil && s.Version == subscription.StateVersion && s.NextID == 1 && len(s.Groups) == 0
}

func (w *profileWindow) greetWelcome(ctx context.Context, version, attempt int) {
	a := &w.welcome
	if a.guard == nil || a.guard.closed.Load() || a.view != nil || attempt != 0 || version != profileProtocol || !w.freshWelcome(ctx) {
		w.dismissWelcome()
		return
	}
	a.move("wait", 10*time.Second)
}
func (a *welcomeOffer) move(stage string, ttl time.Duration) {
	a.view = &welcomeView{Stage: stage, Token: batchHandle() + batchHandle()}
	a.expires = time.Now().Add(ttl)
}

func (w *profileWindow) dismissWelcome() {
	a := w.welcome
	w.welcome = welcomeOffer{}
	a.guard.revoke()
	if a.question != 0 && a.question == w.question {
		w.queue.Resolve(a.question)
		w.pending, w.question, w.state.Pending, w.pendingUnavailable = nil, 0, "", 0
	}
}

func welcomeLink(s string) bool {
	if len(s) > 4096 || strings.IndexFunc(s, func(r rune) bool { return r <= ' ' || r > 126 }) != -1 {
		return false
	}
	scheme, body, ok := strings.Cut(s, "://")
	if !ok {
		return false
	}
	authority := body
	if i := strings.IndexAny(body, "/?#"); i >= 0 {
		authority = body[:i]
	}
	switch scheme {
	case "https":
		return !strings.Contains(authority, "@") && len(body) > len(authority)+1 && body[len(authority)] != '#'
	case "ss", "socks", "socks5", "vless", "trojan", "tuic", "hy2", "hysteria2", "anytls":
		return strings.Contains(authority, "@")
	}
	return false
}

func (w *profileWindow) replyWelcome(ctx context.Context, r welcomeReply) {
	a := &w.welcome
	if a.view == nil || a.view.Token != r.token {
		return
	}
	if r.op == "dismiss" || time.Now().After(a.expires) || !w.freshWelcome(ctx) || a.guard.closed.Load() {
		w.dismissWelcome()
		return
	}
	switch {
	case a.view.Stage == "wait" && r.op == "ready":
		a.move("read", 3*time.Second)
	case a.view.Stage == "read" && r.op == "text":
		// The unsolicited path is deliberately narrower than manual Paste.
		// Never salvage prose, nested actions, documents or a partial list.
		if !welcomeLink(r.text) {
			w.dismissWelcome()
			return
		}
		p := importplan.Classify(r.text, subscription.SourceText)
		switch p.Kind {
		case subscription.PlanSubscription:
			if !strings.HasPrefix(r.text, "https://") || p.URL != r.text || sourceHost(p.Host) == "" || !w.source.library.options.AllowURL(p.URL) {
				w.dismissWelcome()
				return
			}
		case subscription.PlanServers:
			if len(p.Entries) != 1 || p.Entries[0].Raw != r.text || importplan.Unavailable(p) != 0 {
				w.dismissWelcome()
				return
			}
		default:
			w.dismissWelcome()
			return
		}
		if a.guard.closed.Load() {
			w.dismissWelcome()
			return
		}
		w.queuePlan(p)
		if w.question == 0 {
			w.dismissWelcome()
			return
		}
		a.question = w.question
		a.move("question", 2*time.Minute)
	case a.view.Stage == "question" && r.op == "confirm" && r.question == a.question:
		// Compete with a new activation at the actual point of acceptance.
		if a.guard.closed.Swap(true) {
			w.dismissWelcome()
			return
		}
		a.guard.writer.Close()
		w.welcome = welcomeOffer{}
		w.answer(ctx, r.question, true)
	default:
		w.dismissWelcome()
	}
}
