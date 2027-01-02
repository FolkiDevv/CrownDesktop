package telemetry

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// The pure rules of an own subscription (GLOSSARY «Своя подписка», Crown OwnSubscriptions.kt, telemetry D11): its host
// matched against the build's host hashes, its shortUuid and hash, and the identity pairs.

const (
	subHashPrefix = "crown-telemetry:"
	// MaxIdentities caps the identity pairs of a batch (contract BatchHeader.identities).
	MaxIdentities = 16
)

// clientTypes are the last path segments of a Remnawave subscription URL that name a client format, not the user:
// `/<shortUuid>/<client type>`.
var clientTypes = map[string]bool{
	"json": true, "v2ray-json": true, "xray-json": true, "mihomo": true, "clash": true, "stash": true, "singbox": true,
	"singbox-legacy": true, "info": true,
}

var shortUUIDRe = regexp.MustCompile(`^[A-Za-z0-9._~-]{1,128}$`)

// Identity is one identity pair of telemetry: Sub is sha256("crown-telemetry:" + shortUuid) in hex, HWID the effective
// HWID of that own subscription, the one its requests send in x-hwid.
type Identity struct {
	Sub  string `json:"sub"`
	HWID string `json:"hwid"`
}

// Subscription is one subscription of the client with its effective HWID (CrownTelemetrySetDevice).
type Subscription struct {
	URL  string
	HWID string
}

// HostOf is the host a request to rawURL goes to, as NormalizeHost gives it; "" for anything but an http(s) URL with a
// host (a local file is never own).
func HostOf(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Opaque != "" {
		return ""
	}
	return NormalizeHost(u.Hostname())
}

// hostMatches: host is exactly one of the hosts behind hashes; its subdomains and parents are not.
func hostMatches(host string, hashes []string) bool {
	return host != "" && len(hashes) > 0 && slices.Contains(hashes, DomainHash(host))
}

// IsOwn: the host of rawURL is one of the own subscription hosts.
func IsOwn(rawURL string, hashes []string) bool { return hostMatches(HostOf(rawURL), hashes) }

// ShortUUID of a Remnawave subscription URL: its last path segment, or the one before a client type; "" for none.
func ShortUUID(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	var segments []string
	for _, segment := range strings.Split(u.Path, "/") {
		if segment != "" {
			segments = append(segments, segment)
		}
	}
	if len(segments) == 0 {
		return ""
	}
	candidate := segments[len(segments)-1]
	if clientTypes[strings.ToLower(candidate)] && len(segments) >= 2 {
		candidate = segments[len(segments)-2]
	}
	if !shortUUIDRe.MatchString(candidate) {
		return ""
	}
	return candidate
}

// SubHash is sha256("crown-telemetry:" + shortUuid), 64 lowercase hex digits.
func SubHash(shortUUID string) string { return sha256Hex(subHashPrefix + shortUUID) }

// ValidHWID reports whether the value is a HWID the backend takes in a pair, the contract's Identity.hwid. Stricter than Crown's
// RequestIdentity.usableHeaderValue: the desktop lets the user set any HWID of a group, and a pair the contract refuses
// would fail every batch (422).
func ValidHWID(value string) bool { return hwidRe.MatchString(value) }

var hwidRe = regexp.MustCompile(`^[a-zA-Z0-9=-]{10,64}$`)

// Identities are the identity pairs of the own subscriptions among subs, in their order, without repeats, at most
// MaxIdentities. An own subscription without a shortUuid or a usable HWID has no pair; foreign ones never appear.
func Identities(subs []Subscription, hashes []string) []Identity {
	var out []Identity
	for _, sub := range subs {
		if !IsOwn(sub.URL, hashes) {
			continue
		}
		shortUUID := ShortUUID(sub.URL)
		if shortUUID == "" || !ValidHWID(sub.HWID) {
			continue
		}
		identity := Identity{Sub: SubHash(shortUUID), HWID: sub.HWID}
		if !slices.Contains(out, identity) {
			out = append(out, identity)
		}
		if len(out) == MaxIdentities {
			break
		}
	}
	return out
}

// anyOwn: one of subs is own, whether or not it has a shortUuid for a pair (Crown TelemetrySwitch.OwnState).
func anyOwn(subs []Subscription, hashes []string) bool {
	for _, sub := range subs {
		if IsOwn(sub.URL, hashes) {
			return true
		}
	}
	return false
}
