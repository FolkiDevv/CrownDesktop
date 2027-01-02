// Package importplan plans one user-supplied desktop import. The result belongs
// to the owner's confirmation queue. It can contain credentials and must never
// be logged or sent back to the renderer.
package importplan

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/launchplan"
	"ThroneCore/crown/subscription"
)

// Unavailable counts records that will only be stored. Use the same projection
// as the owner, since a checked subscription entry may lose options in Qt.
func Unavailable(p subscription.Plan) int {
	n := 0
	for _, e := range p.Entries {
		if _, _, ok := catalog.ImportedOutbound(e); !ok {
			n++
		}
	}
	return n
}

func reject(source subscription.Source, reason string) subscription.Plan {
	return subscription.Plan{Kind: subscription.PlanRejected, Source: source, Reason: reason}
}

func validText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsFunc(text, func(r rune) bool {
		return unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t'
	})
}

// Classify reads text, never a path. A file or QR image is decoded by the
// renderer. Only a single, explicit subscription target may cause a fetch
// after confirmation. Embedded links never become separate network actions.
func Classify(raw string, source subscription.Source) subscription.Plan {
	if len(raw) > subscription.MaxTextBytes {
		return reject(source, subscription.ReasonTooLarge)
	}
	if !validText(raw) {
		return reject(source, subscription.ReasonMalformed)
	}
	switch source {
	case subscription.SourceLink:
		// Mirror desktop.validAction. Control words are never import text.
		if len(raw) > 4095 || !strings.HasPrefix(raw, "crown://") || strings.ContainsAny(raw, "\r\n") {
			return reject(source, subscription.ReasonCommand)
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || u.User != nil || u.Port() != "" {
			return reject(source, subscription.ReasonBadLink)
		}
		return subscription.Classify(raw, source)
	case subscription.SourceText, subscription.SourceFile, subscription.SourceDrop, subscription.SourceQR:
	default:
		return reject(source, subscription.ReasonCommand)
	}
	text := clean(raw)
	if text == "" {
		return subscription.Plan{Kind: subscription.PlanEmpty, Source: source}
	}
	if !strings.ContainsAny(text, "\r\n") {
		scheme, tail, _ := strings.Cut(text, "://")
		switch strings.ToLower(scheme) {
		case "crown", "throne":
			if !strings.HasPrefix(strings.ToLower(tail), "add/") {
				return subscription.Classify(text, source)
			}
		case "clash", "warp":
			return subscription.Classify(text, source)
		case "http", "https":
			if !proxyURL(text) {
				return subscription.Classify(text, source)
			}
		default:
			if p, ok := wrapped(text, source); ok {
				return p
			}
		}
	}
	entries, reason := document(text)
	if reason != "" {
		return reject(source, reason)
	}
	if len(entries) == 0 {
		return subscription.Plan{Kind: subscription.PlanNotRecognized, Source: source}
	}
	return subscription.Plan{Kind: subscription.PlanServers, Source: source, Entries: entries}
}

func clean(s string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "\ufeff"))
}

// A credentialed proxy authority without a provider path is local input.
// Explicit addsub always takes precedence, including for a bare authority.
func proxyURL(text string) bool {
	u, err := url.Parse(text)
	return err == nil && u.User != nil && u.Port() != "" && (u.Path == "" || u.Path == "/") && u.RawQuery == ""
}

// Match the manual subscription wrappers from SubscriptionParser. Only the
// nested HTTP(S) URL is relevant. Never dispatch the outer app or treat an
// existing server scheme (e.g. socks://import) as a wrapper.
func wrapped(text string, source subscription.Source) (subscription.Plan, bool) {
	scheme, rest, ok := strings.Cut(text, "://")
	if !ok || scheme == "" {
		return subscription.Plan{}, false
	}
	if _, err := launchplan.SchemeType(scheme); err == nil {
		return subscription.Plan{}, false
	}
	switch strings.ToLower(scheme) {
	case "json", "vpn", "file", "data", "javascript":
		return subscription.Plan{}, false
	}
	u, err := url.Parse(text)
	if err != nil || u.User != nil || u.Port() != "" {
		return subscription.Plan{}, false
	}
	body, fragment, _ := strings.Cut(rest, "#")
	tail, ok := strings.CutPrefix(body, u.Host)
	if !ok {
		return reject(source, subscription.ReasonBadLink), true
	}
	tail = strings.TrimPrefix(tail, "/")
	switch strings.ToLower(u.Host) {
	case "add", "import":
	case "install-config", "import-remote-profile", "subscription":
		if !strings.HasPrefix(tail, "?") {
			return reject(source, subscription.ReasonBadLink), true
		}
	default:
		return subscription.Plan{}, false
	}
	if strings.HasPrefix(tail, "?") {
		if fragment != "" {
			// A fragment is a label, never another query parameter.
			tail += "&name=" + strings.ReplaceAll(fragment, "&", "%26")
		}
		return subscription.Classify("clash://install-config"+tail, source), true
	}
	if !strings.HasPrefix(strings.ToLower(tail), "https://") && !strings.HasPrefix(strings.ToLower(tail), "http://") {
		tail, err = url.PathUnescape(tail)
		if err != nil {
			return reject(source, subscription.ReasonBadLink), true
		}
	}
	if _, err := subscription.Preview(tail); err != nil {
		return reject(source, subscription.ReasonBadLink), true
	}
	return subscription.Classify("crown://addsub/"+tail+"#"+fragment, source), true
}
