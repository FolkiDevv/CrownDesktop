package telemetry

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// The build values of telemetry (Crown TelemetryBuildValues.kt, telemetry D2): the backend's address
// `https://host[:port]`, the hashes of the own subscription hosts and up to two Ed25519 public keys `kid:base64url`.
// script/build_go.sh checks and normalizes CROWN_TELEMETRY_URL, CROWN_TELEMETRY_DOMAINS and CROWN_TELEMETRY_KEYS with
// ParseBuildValues (cmd/ldflags) and links the result into these with -ldflags -X; a bad value fails the build.
var (
	buildURL     string
	buildDomains string
	buildKeys    string
)

const (
	urlName     = "CROWN_TELEMETRY_URL"
	domainsName = "CROWN_TELEMETRY_DOMAINS"
	keysName    = "CROWN_TELEMETRY_KEYS"
	// MaxKeys and KeyBytes bound CROWN_TELEMETRY_KEYS.
	MaxKeys  = 2
	KeyBytes = 32
	// domainHashPrefix: a host is stored as sha256("crown-domain:" + host), so the build never names it.
	domainHashPrefix = "crown-domain:"
)

var (
	label    = `[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?`
	hostname = regexp.MustCompile(`^` + label + `(\.` + label + `)*$`)
	ipv4     = regexp.MustCompile(`^((25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])\.){3}(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])$`)
	kidRe    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	// hashRe: 64 hex digits, never a host name (a label is at most 63 characters).
	hashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// BuildValues are the build values as the build links them: URL "" is a build without telemetry.
type BuildValues struct {
	URL     string
	Domains string
	Keys    string
}

// ParseBuildValues checks and normalizes the values as given; a blank one is not set. Without an address the keys are
// dropped and telemetry is off, but the domains still count: CrownTelemetryIsOwn answers from them (#103). The error
// names the bad value and never repeats it.
func ParseBuildValues(rawURL, domains, keys string) (BuildValues, error) {
	rawURL = strings.TrimSpace(rawURL)
	domains = strings.TrimSpace(domains)
	if rawURL == "" {
		if domains == "" {
			return BuildValues{}, nil
		}
		normalized, err := normalizeDomains(domains)
		return BuildValues{Domains: normalized}, err
	}
	var values BuildValues
	var err error
	if values.URL, err = normalizeURL(rawURL); err != nil {
		return BuildValues{}, err
	}
	if domains == "" {
		return BuildValues{}, errors.New(domainsName + " is empty while " + urlName + " is set")
	}
	if values.Domains, err = normalizeDomains(domains); err != nil {
		return BuildValues{}, err
	}
	if values.Keys, err = normalizeKeys(strings.TrimSpace(keys)); err != nil {
		return BuildValues{}, err
	}
	return values, nil
}

// normalizeURL gives `https://host[:port]`: a lowercase host, no trailing dot or slash.
func normalizeURL(raw string) (string, error) {
	if len(raw) < len("https://") || !strings.EqualFold(raw[:len("https://")], "https://") {
		return "", errors.New(urlName + " must start with https://")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New(urlName + " is not a valid URL")
	}
	if u.User != nil {
		return "", errors.New(urlName + " must not carry user:password@")
	}
	if u.Hostname() == "" {
		return "", errors.New(urlName + " has no host")
	}
	host := NormalizeHost(u.Hostname())
	if host == "" {
		return "", errors.New(urlName + " has a bad host")
	}
	if u.Path != "" && u.Path != "/" {
		return "", errors.New(urlName + " must have no path, only https://host[:port]")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New(urlName + " must have no query or fragment")
	}
	port := ""
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return "", errors.New(urlName + " has a bad port")
		}
		port = ":" + strconv.Itoa(n)
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return "https://" + host + port, nil
}

// normalizeDomains gives the lowercase hashes, without repeats, of the comma separated own subscription hosts: each is
// its hash or the host itself (a host name or an IP literal), which is hashed here. Only the exact host counts, never
// its subdomains, so a wildcard fails.
func normalizeDomains(raw string) (string, error) {
	var out []string
	seen := map[string]bool{}
	for index, item := range strings.Split(raw, ",") {
		entry := strings.ToLower(strings.TrimSpace(item))
		if entry == "" {
			continue
		}
		hash := entry
		if !hashRe.MatchString(entry) {
			host := NormalizeHost(entry)
			if host == "" {
				return "", errors.New(domainsName + ": entry " + strconv.Itoa(index+1) + " is not a SHA-256 hash, a host name" +
					" or an IP address (use punycode for IDN; no wildcards: only the exact host counts)")
			}
			hash = DomainHash(host)
		}
		if !seen[hash] {
			seen[hash] = true
			out = append(out, hash)
		}
	}
	if len(out) == 0 {
		return "", errors.New(domainsName + " is empty while " + urlName + " is set")
	}
	return strings.Join(out, ","), nil
}

// NormalizeHost gives a host as the client's subscription request goes to it: lowercase, no trailing dot, an IPv6
// literal in its canonical form without brackets (an IPv4-mapped one as dotted IPv4); "" for anything else.
func NormalizeHost(entry string) string {
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(entry)), ".")
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	switch {
	case strings.Contains(host, ":"):
		addr, err := netip.ParseAddr(host)
		if err != nil || addr.Zone() != "" || !addr.Is6() {
			return ""
		}
		return addr.Unmap().String()
	case ipv4.MatchString(host):
		return host
	case len(host) <= 253 && hostname.MatchString(host):
		return host
	}
	return ""
}

// DomainHash is sha256("crown-domain:" + host) in 64 lowercase hex digits, host as NormalizeHost gives it.
func DomainHash(host string) string { return sha256Hex(domainHashPrefix + host) }

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// normalizeKeys checks up to MaxKeys comma separated `kid:base64url` keys of KeyBytes bytes, with distinct kids.
func normalizeKeys(raw string) (string, error) {
	var out []string
	kids := map[string]bool{}
	for index, item := range strings.Split(raw, ",") {
		entry := strings.TrimSpace(item)
		if entry == "" {
			continue
		}
		number := strconv.Itoa(index + 1)
		colon := strings.IndexByte(entry, ':')
		if colon <= 0 {
			return "", errors.New(keysName + ": key " + number + " must be kid:base64url")
		}
		kid := strings.TrimSpace(entry[:colon])
		if !kidRe.MatchString(kid) {
			return "", errors.New(keysName + ": key " + number + " has a bad kid (letters, digits, . _ -, up to 64)")
		}
		if kids[kid] {
			return "", errors.New(keysName + ": key " + number + " repeats a kid")
		}
		kids[kid] = true
		key, ok := decodeKey(strings.TrimSpace(entry[colon+1:]))
		if !ok {
			return "", errors.New(keysName + ": key " + number + " is not base64url")
		}
		if len(key) != KeyBytes {
			return "", errors.New(keysName + ": key " + number + " must decode to " + strconv.Itoa(KeyBytes) + " bytes, got " +
				strconv.Itoa(len(key)))
		}
		out = append(out, kid+":"+base64.RawURLEncoding.EncodeToString(key))
	}
	if len(out) > MaxKeys {
		return "", errors.New(keysName + ": at most " + strconv.Itoa(MaxKeys) + " keys, got " + strconv.Itoa(len(out)))
	}
	return strings.Join(out, ","), nil
}

// decodeKey reads base64url with or without padding, as java.util.Base64's URL decoder.
func decodeKey(text string) ([]byte, bool) {
	key, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(text, "="))
	return key, err == nil
}

// Key is a public Ed25519 key of remote changes (telemetry D7): its kid and the raw 32 bytes.
type Key struct {
	Kid string
	Key []byte
}

// Config is the build values as the core uses them (Crown TelemetryConfig). Configured is false without an address:
// then telemetry is off, though DomainHashes still answer CrownTelemetryIsOwn.
type Config struct {
	// URL is `https://host[:port]`, "" for no telemetry.
	URL          string
	DomainHashes []string
	Keys         []Key
}

// Configured: the build has the backend's address.
func (c Config) Configured() bool { return c.URL != "" }

// ParseConfig reads the linked build values. It never fails: an address that does not parse turns telemetry off, a
// hash or a key that does not parse is skipped (the build only ever links checked values).
func ParseConfig(rawURL, domains, keys string) Config {
	var config Config
	if normalized, err := normalizeURL(strings.TrimSpace(rawURL)); err == nil {
		config.URL = normalized
	}
	seen := map[string]bool{}
	for _, item := range strings.Split(domains, ",") {
		hash := strings.ToLower(strings.TrimSpace(item))
		if hashRe.MatchString(hash) && !seen[hash] {
			seen[hash] = true
			config.DomainHashes = append(config.DomainHashes, hash)
		}
	}
	if config.URL == "" {
		return config
	}
	for _, item := range strings.Split(keys, ",") {
		colon := strings.IndexByte(item, ':')
		if colon <= 0 {
			continue
		}
		if key, ok := decodeKey(strings.TrimSpace(item[colon+1:])); ok && len(key) == KeyBytes {
			config.Keys = append(config.Keys, Key{Kid: strings.TrimSpace(item[:colon]), Key: key})
		}
	}
	return config
}
