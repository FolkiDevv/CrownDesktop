// Package autotune tunes the auto-selectors Crown builds («Авто», «Авто · белые списки», the country) at Start, the
// way Crown sets them up (ADR 0003): no server results from another physical network. They run on crown-auto-selector
// (ADR 0013, core/crown/selector/crownauto), whose checks, intervals and network input are the model's own, so the
// results of the last run are all there is to tune.
//
// The behavior follows WarmCutoff.kt of FolkiDevv/Crown (Crown#142 for Crown#126). Other selectors and other fields of
// the tuned ones are left as the client built them. ConnectivityURL is the network check of the check configuration
// the client reads (CrownGetCheckConfig).
package autotune

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"ThroneCore/crown/checkconfig"
	"ThroneCore/crown/selector/crownauto"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
)

// FallbackConnectivityURL is the network check when no allowed probe passes the selector's URL check (never with the
// bundled config.json).
const FallbackConnectivityURL = "https://ya.ru/"

// Params are the inputs of one Start.
type Params struct {
	// Tags are the tags of the auto-selectors Crown built in the config. A tag missing from the config is skipped.
	Tags []string
	// NetworkSince is when the session first saw the physical network the device is in now. Zero: the network is new
	// or unknown, and no stored server result counts.
	NetworkSince time.Time
	// Now is the time of the Start.
	Now time.Time
}

// Apply tunes the auto-selectors of options named by p.Tags in place, after crownauto.Convert moved them onto
// crown-auto-selector. One Convert left on auto-selector (a balancer, or one behind a hop: never one Crown builds)
// loses its results of another network too. It fails when a tag names an outbound of another type, which is a bug of
// the client.
func Apply(options *option.Options, p Params) error {
	cutoff := warmCutoff(p.NetworkSince, p.Now)
	for i := range options.Outbounds {
		outbound := &options.Outbounds[i]
		if !slices.Contains(p.Tags, outbound.Tag) {
			continue
		}
		switch selector := outbound.Options.(type) {
		case *crownauto.Options:
			if warm, dropped := cut(selector.Warm, cutoff, p.Now.Unix()); dropped {
				selector.Warm = warm
				// The cache file's last pick is a result of the other network as well: a cold start begins from the
				// order of the build.
				selector.RestoreSelected = new(false)
			}
		case *option.AutoSelectorOutboundOptions:
			if outbound.Type != C.TypeAutoSelector {
				return fmt.Errorf("selector %q is a %q outbound", outbound.Tag, outbound.Type)
			}
			if warm, dropped := cut(selector.Warm, cutoff, p.Now.Unix()); dropped {
				selector.Warm = warm
			}
		default:
			return fmt.Errorf("selector %q is a %q outbound, not an auto-selector", outbound.Tag, outbound.Type)
		}
	}
	return nil
}

// cut keeps the results of warm taken at cutoff or later (nil when none is left); dropped says whether any was not.
func cut(warm []option.AutoSelectorWarmEntry, cutoff, nowSec int64) (kept []option.AutoSelectorWarmEntry, dropped bool) {
	for _, entry := range warm {
		// Results are compared in whole seconds, like the stored ones of Crown.
		if nowSec-int64(entry.Age) >= cutoff {
			kept = append(kept, entry)
		} else {
			dropped = true
		}
	}
	if !dropped {
		return warm, false
	}
	return kept, true
}

// warmCutoff returns the unix second before which a server result was taken in another network: NetworkSince, never
// past now. A zero NetworkSince counts no result at all.
func warmCutoff(networkSince, now time.Time) int64 {
	if networkSince.IsZero() {
		// After every result, even one of this very second.
		return now.Unix() + 1
	}
	return min(networkSince.Unix(), now.Unix())
}

// ConnectivityURL returns the network check of the managed selectors: the first allowed probe (it answers in a
// whitelisted network) that passes the selector's URL check, otherwise FallbackConnectivityURL. Never empty, which
// would leave the core with the global direct test URL that the whitelists may close.
func ConnectivityURL(config checkconfig.Config) string {
	for _, probe := range config.ProbesAllowed {
		if IsAutoSelectorURL(probe) {
			return probe
		}
	}
	return FallbackConnectivityURL
}

// IsAutoSelectorURL reports whether text is a URL the auto-selector takes, as Checks::AutoSelectorUrl of the desktop
// (Validation::Url with http and https) and AutoSelectorChecks.autoSelectorUrl of Crown: http or https, a host, and a
// port, when given, from 1 to 65535. Like there the text is trimmed and must hold no whitespace; unlike there it must
// also parse with net/url, as the core reads it.
func IsAutoSelectorURL(text string) bool {
	t := strings.TrimFunc(text, isSpace)
	if t == "" || strings.ContainsFunc(t, isSpace) {
		return false
	}
	scheme, rest, found := strings.Cut(t, "://")
	if !found || !strings.EqualFold(scheme, "http") && !strings.EqualFold(scheme, "https") {
		return false
	}
	authority := rest
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		authority = rest[:end]
	}
	hostPort := authority[strings.LastIndexByte(authority, '@')+1:]
	host, port := hostPort, ""
	if strings.HasPrefix(hostPort, "[") {
		closing := strings.IndexByte(hostPort, ']')
		if closing < 0 {
			return false
		}
		host = hostPort[1:closing]
		if tail := hostPort[closing+1:]; tail != "" {
			if tail[0] != ':' {
				return false
			}
			port = tail[1:]
		}
	} else if colon := strings.LastIndexByte(hostPort, ':'); colon >= 0 {
		host, port = hostPort[:colon], hostPort[colon+1:]
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	if host == "" || strings.ContainsAny(host, "<>\"\\^`{|}%") {
		return false
	}
	// The core fetches the address with net/url: one it cannot parse (a control byte, a broken %-escape, a signed
	// port) would fail every network check, so it is refused even where the tolerant QUrl takes it.
	_, err := url.Parse(t)
	return err == nil
}

// isSpace is QChar::isSpace: the separator categories (Zs, Zl, Zp) and the controls 9–13 and 0x85.
func isSpace(r rune) bool {
	return r >= '\t' && r <= '\r' || r == 0x85 || unicode.In(r, unicode.Zs, unicode.Zl, unicode.Zp)
}
