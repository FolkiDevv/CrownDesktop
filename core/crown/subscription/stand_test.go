package subscription

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// A copy of script/crown/test-subscription.py in Go: the same names, cipher, modes and headers. Synthetic data only:
// the working servers are on a private address, the dead ones on TEST-NET-3, the password is made up per test.

const (
	standMethod   = "aes-128-gcm"
	standPassword = "synthetic-test-password"
	standHost     = "192.168.1.5"
	standBase     = 18400
	standToken    = "tok3n-s3cret"
	gib           = int64(1) << 30
)

type standServer struct {
	name    string
	working bool
}

var standVariants = map[int][]standServer{
	1: {{"🇩🇪 Germany 1", true}, {"🇩🇪 Германия 2", true}, {"DE-3 Frankfurt", true}, {"🇳🇱 Amsterdam 1", true},
		{"Нидерланды 2", true}, {"🇳🇱 Amsterdam 3", false}, {"🇫🇮 Helsinki", true}, {"🇺🇸 США New York", true},
		{"Japan Tokyo", false}, {"RU LTE обход БС", true}, {"🇷🇺 Москва Белые списки", true}, {"Node A", true},
		{"Node B", false}},
	2: {{"🇩🇪 Germany 1", true}, {"DE-3 Frankfurt", true}, {"🇳🇱 Amsterdam 1", true}, {"Нидерланды 2", true},
		{"🇳🇱 Amsterdam 3", false}, {"🇫🇮 Helsinki 2", true}, {"🇺🇸 США New York", true}, {"🇸🇪 Sweden Stockholm", true},
		{"Japan Tokyo", false}, {"RU LTE обход БС", true}, {"🇷🇺 Москва Белые списки", true}, {"Node A", true},
		{"Node B", false}},
	// A dead server first: the first usable one is the second line.
	3: {{"Dead first", false}, {"🇩🇪 Germany 1", true}},
}

// standWorking is every working name of any variant in a fixed order: its port is standBase + its place, as in the
// script, so a renamed server ("Helsinki" -> "Helsinki 2") moves to another port.
var standWorking = func() []string {
	seen := map[string]bool{}
	var out []string
	for v := 1; v <= 3; v++ {
		for _, s := range standVariants[v] {
			if s.working && !seen[s.name] {
				seen[s.name] = true
				out = append(out, s.name)
			}
		}
	}
	return out
}()

func standLink(host string, port int, name string) string {
	user := base64.RawURLEncoding.EncodeToString([]byte(standMethod + ":" + standPassword))
	return fmt.Sprintf("ss://%s@%s:%d#%s", user, host, port, url.PathEscape(name))
}

func standPort(name string) int {
	for i, n := range standWorking {
		if n == name {
			return standBase + i
		}
	}
	return -1
}

func standBody(variant int, mode string) string {
	switch mode {
	case "devicelimit-empty", "refused":
		return ""
	case "placeholders":
		return standLink("0.0.0.0", 1, "⛔ Подписка истекла") + "\n" + standLink("127.0.0.1", 1, "Продлите в боте")
	}
	var lines []string
	dead := 0
	for _, s := range standVariants[variant] {
		if s.working {
			lines = append(lines, standLink(standHost, standPort(s.name), s.name))
		} else {
			dead++
			lines = append(lines, standLink(fmt.Sprintf("203.0.113.%d", dead), 8388, s.name))
		}
	}
	return strings.Join(lines, "\n")
}

func b64Header(text string) string {
	return "base64:" + base64.StdEncoding.EncodeToString([]byte(text))
}

// stand serves /<token>/sub[/<mode>] like the script, plus failure modes the script does not have.
type stand struct {
	*httptest.Server
	mu       sync.Mutex
	variant  int
	requests []http.Header
	// override answers /sub with something else when set: a status, a broken body, a slow answer.
	override func(w http.ResponseWriter, r *http.Request) bool
}

func newStand(t *testing.T) *stand {
	t.Helper()
	s := &stand{variant: 1}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *stand) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.Header.Clone())
	override, variant := s.override, s.variant
	s.mu.Unlock()
	if override != nil && override(w, r) {
		return
	}
	prefix := "/" + standToken + "/sub"
	if r.URL.Path != prefix && !strings.HasPrefix(r.URL.Path, prefix+"/") {
		http.NotFound(w, r)
		return
	}
	mode := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, prefix), "/")
	if mode == "" {
		mode = "normal"
	}
	text := standBody(variant, mode)
	var data []byte
	if text != "" {
		data = []byte(base64.StdEncoding.EncodeToString([]byte(text)))
	}
	now := time.Now().Unix()
	expire := now + 34*86400
	if mode == "expired" {
		expire = now - 2*86400
	}
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Subscription-Userinfo", fmt.Sprintf("upload=%d; download=%d; total=%d; expire=%d", 2*gib, 32*gib, 120*gib, expire))
	h.Set("Profile-Title", b64Header("Crown "+mode))
	h.Set("Profile-Web-Page-Url", s.URL+"/cabinet")
	h.Set("Support-Url", s.URL+"/support")
	if mode == "normal" || mode == "announce" || mode == "refused" {
		h.Set("Announce", b64Header("Плановые работы. Статус: https://status.example.com/crown"))
	}
	switch mode {
	case "devicelimit":
		h.Set("x-hwid-max-devices-reached", "true")
	case "devicelimit-empty":
		h.Set("x-hwid-limit", "true")
	}
	h.Set("profile-update-interval", "12")
	h.Set("Content-Length", fmt.Sprint(len(data)))
	_, _ = w.Write(data)
}

func (s *stand) sub(mode string) string {
	if mode == "" {
		return s.URL + "/" + standToken + "/sub"
	}
	return s.URL + "/" + standToken + "/sub/" + mode
}

func (s *stand) setVariant(v int) {
	s.mu.Lock()
	s.variant = v
	s.mu.Unlock()
}

func (s *stand) setOverride(f func(w http.ResponseWriter, r *http.Request) bool) {
	s.mu.Lock()
	s.override = f
	s.mu.Unlock()
}

func (s *stand) seen() []http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]http.Header(nil), s.requests...)
}

// noSecret fails if text carries the subscription token or a server password.
func noSecret(t *testing.T, text string) {
	t.Helper()
	for _, secret := range []string{standToken, standPassword} {
		if strings.Contains(text, secret) {
			t.Fatalf("a secret leaked into %q", text)
		}
	}
}
