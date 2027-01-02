package desktop

import (
	"net/url"
	"regexp"
	"strings"

	"ThroneCore/crown/subscription"
)

type cardLinks struct{ account, support string }

// Only ordinary, same-origin public landing pages can be handed to the
// default browser. A provider URL may itself be a bearer credential. Do not
// try to redact or reassemble it, allow only whole canonical public paths.
var cardHost = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func publicPage(source, raw string) string {
	if raw == "" || len(raw) > 300 || subscription.ProviderURL(raw) != raw {
		return ""
	}
	page, err := url.Parse(raw)
	if err != nil || page.Scheme != "https" || len(page.Host) > 253 || !cardHost.MatchString(page.Host) {
		return ""
	}
	for _, suffix := range []string{".local", ".localhost", ".internal", ".home", ".lan", ".onion", ".arpa"} {
		if strings.HasSuffix(page.Host, suffix) {
			return ""
		}
	}
	base, err := url.Parse(source)
	if err != nil || base.Scheme != "https" || base.User != nil || base.Host != page.Host || strings.TrimRight(base.Path, "/") == strings.TrimRight(page.Path, "/") {
		return ""
	}
	switch strings.TrimSuffix(page.Path, "/") {
	case "", "/cabinet", "/account", "/login", "/support", "/help", "/dashboard", "/panel":
		if raw == "https://"+page.Host+page.Path {
			return raw
		}
	}
	return ""
}
