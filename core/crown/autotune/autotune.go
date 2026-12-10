// Package autotune tunes the managed auto-selectors («Авто» and «Авто · белые списки») of a config at Start, the way
// Crown sets them up (ADR 0003): a shorter check timeout, a fast watch of the selected server, a network check that
// answers in a whitelisted network, and no server results from another physical network.
//
// The behavior follows ManagedAuto.kt and WarmCutoff.kt of FolkiDevv/Crown (Crown#140, Crown#142 for Crown#126).
// Other selectors and other fields of the managed ones are left as the client built them.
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

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"
)

const (
	// ProbeTimeout is how long one check of a server (both of its requests) may take before it is given up: shorter
	// than the core's 5 s, so a server that accepts the connection and stays silent costs less in each failover step.
	// A working server's whole check took up to 2.84 s on a modelled `edge` link (p99, Crown#124). The direct network
	// check keeps its own 5 s (core-patches/sing-box/0002).
	ProbeTimeout = 3500 * time.Millisecond
	// WatchInterval is how often the selected server alone is checked: the lowest the selector takes, instead of 15 s.
	WatchInterval = 5 * time.Second
	// FallbackConnectivityURL is the network check when no allowed probe passes the selector's URL check (never with
	// the bundled config.json).
	FallbackConnectivityURL = "https://ya.ru/"

	// defaultInterval is the core's interval of an auto-selector without one (protocol/group/autoselector.go).
	defaultInterval = time.Minute
)

// Params are the inputs of one Start.
type Params struct {
	// ManagedTags are the tags of the managed auto-selectors in the config. A tag missing from the config is skipped.
	ManagedTags []string
	// Config is the check configuration in effect; its allowed probes give the network check.
	Config checkconfig.Config
	// NetworkSince is when the session first saw the physical network the device is in now. Zero: the network is new
	// or unknown, and no stored server result counts.
	NetworkSince time.Time
	// Now is the time of the Start.
	Now time.Time
}

// Apply tunes the managed auto-selectors of options in place. It fails when a managed tag names an outbound that is
// not an auto-selector, which is a bug of the client.
func Apply(options *option.Options, p Params) error {
	connectivityURL := ConnectivityURL(p.Config)
	cutoff := warmCutoff(p.NetworkSince, p.Now)
	for i := range options.Outbounds {
		outbound := &options.Outbounds[i]
		if !slices.Contains(p.ManagedTags, outbound.Tag) {
			continue
		}
		selector, ok := outbound.Options.(*option.AutoSelectorOutboundOptions)
		if outbound.Type != C.TypeAutoSelector || !ok {
			return fmt.Errorf("managed selector %q is a %q outbound, not an %s", outbound.Tag, outbound.Type, C.TypeAutoSelector)
		}
		tune(selector, connectivityURL, cutoff, p.Now.Unix())
	}
	return nil
}

func tune(selector *option.AutoSelectorOutboundOptions, connectivityURL string, cutoff, nowSec int64) {
	selector.Timeout = badoption.Duration(ProbeTimeout)
	interval := time.Duration(selector.Interval)
	if interval <= 0 {
		interval = defaultInterval
	}
	selector.WatchInterval = badoption.Duration(min(WatchInterval, interval))
	selector.ConnectivityURL = connectivityURL

	warm := selector.Warm[:0:0]
	dropped := false
	for _, entry := range selector.Warm {
		// Results are compared in whole seconds, like the stored ones of Crown.
		if nowSec-int64(entry.Age) >= cutoff {
			warm = append(warm, entry)
		} else {
			dropped = true
		}
	}
	if !dropped {
		return
	}
	if len(warm) == 0 {
		warm = nil
	}
	selector.Warm = warm
	// The cache file's last pick is a result of the other network as well: a cold start begins from the first member.
	selector.RestoreSelected = new(false)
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
