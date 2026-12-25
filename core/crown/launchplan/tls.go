package launchplan

import (
	"encoding/base64"
	"strings"
)

// TLS is the TLS of an outbound (include/configs/common/TLS.h), the fields links and subscriptions carry. A nil
// *TLS is no TLS. Certificates, ECH, fragments and spoofing come with the settings migration.
type TLS struct {
	ServerName string
	DisableSNI bool
	Insecure   bool
	ALPN       []string
	// MinVersion and MaxVersion are "1.0" to "1.3"; empty is the core's default.
	MinVersion string
	MaxVersion string
	// Fingerprint turns uTLS on with that browser's fingerprint.
	Fingerprint string
	Reality     *Reality
}

// Reality is the REALITY part of TLS. It needs uTLS; without a fingerprint the plan takes chrome, as Qt does.
type Reality struct {
	PublicKey string
	ShortID   string
}

type tlsOptions struct {
	Enabled    bool            `json:"enabled"`
	DisableSNI bool            `json:"disable_sni,omitempty"`
	ServerName string          `json:"server_name,omitempty"`
	Insecure   bool            `json:"insecure,omitempty"`
	ALPN       []string        `json:"alpn,omitempty"`
	MinVersion string          `json:"min_version,omitempty"`
	MaxVersion string          `json:"max_version,omitempty"`
	UTLS       *utlsOptions    `json:"utls,omitempty"`
	Reality    *realityOptions `json:"reality,omitempty"`
}

type utlsOptions struct {
	Enabled     bool   `json:"enabled"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

type realityOptions struct {
	Enabled   bool   `json:"enabled"`
	PublicKey string `json:"public_key"`
	ShortID   string `json:"short_id,omitempty"`
}

// The fingerprints of the core's uTLS (common/tls/utls_client.go).
var tlsFingerprints = []string{"chrome", "firefox", "edge", "safari", "360", "qq", "ios", "android", "random", "randomized"}

var tlsVersions = []string{"", "1.0", "1.1", "1.2", "1.3"}

// tlsCarrier says what the TLS runs over.
type tlsCarrier int

const (
	// tlsTCP: a TCP stream, with every option.
	tlsTCP tlsCarrier = iota
	// tlsQUICTransport: the V2Ray QUIC transport. TlsForTransport of Qt drops uTLS there; REALITY cannot run.
	tlsQUICTransport
	// tlsQUIC: a QUIC protocol (Hysteria2, TUIC). TLS is required, REALITY and uTLS cannot run.
	tlsQUIC
)

// build checks the TLS and returns its options; nil TLS gives nil options.
func (t *TLS) build(carrier tlsCarrier) (*tlsOptions, error) {
	if t == nil {
		if carrier == tlsQUIC || carrier == tlsQUICTransport {
			return nil, refuse(CodeConflict, "tls", "QUIC needs TLS")
		}
		return nil, nil
	}
	out := &tlsOptions{Enabled: true, DisableSNI: t.DisableSNI, Insecure: t.Insecure}
	if name := strings.TrimSuffix(strings.TrimSpace(t.ServerName), "."); name != "" {
		if err := checkHost(name); err != nil {
			return nil, refuse(CodeOption, "tls.server_name", "not a host name; give an IDN in its xn-- form")
		}
		out.ServerName = name
	}
	for i, protocol := range t.ALPN {
		if protocol == "" || len(protocol) > 255 || strings.ContainsFunc(protocol, isSpaceOrControl) || strings.Contains(protocol, ",") {
			return nil, refuse(CodeOption, "tls.alpn", "item %d is not a protocol name", i+1)
		}
	}
	if len(t.ALPN) > 0 {
		out.ALPN = append([]string(nil), t.ALPN...)
	}
	if err := oneOf("tls.min_version", t.MinVersion, tlsVersions...); err != nil {
		return nil, err
	}
	if err := oneOf("tls.max_version", t.MaxVersion, tlsVersions...); err != nil {
		return nil, err
	}
	if t.MinVersion != "" && t.MaxVersion != "" && t.MinVersion > t.MaxVersion {
		return nil, refuse(CodeConflict, "tls.min_version", "above max_version")
	}
	out.MinVersion, out.MaxVersion = t.MinVersion, t.MaxVersion
	fingerprint := strings.ToLower(strings.TrimSpace(t.Fingerprint))
	if fingerprint != "" {
		if err := oneOf("tls.utls.fingerprint", fingerprint, tlsFingerprints...); err != nil {
			return nil, err
		}
	}
	if t.Reality != nil {
		if carrier != tlsTCP {
			return nil, refuse(CodeConflict, "tls.reality", "REALITY cannot run over QUIC")
		}
		if t.DisableSNI {
			return nil, refuse(CodeConflict, "tls.disable_sni", "REALITY sends the server name")
		}
		reality, err := t.Reality.build()
		if err != nil {
			return nil, err
		}
		out.Reality = reality
		if fingerprint == "" {
			fingerprint = "chrome"
		}
	}
	switch {
	case fingerprint == "":
	case carrier == tlsQUIC:
		return nil, refuse(CodeConflict, "tls.utls.fingerprint", "uTLS cannot run over QUIC")
	case carrier == tlsQUICTransport:
		// TlsForTransport: the QUIC transport dials with the core's own TLS; the fingerprint has no effect.
	default:
		out.UTLS = &utlsOptions{Enabled: true, Fingerprint: fingerprint}
	}
	return out, nil
}

// build checks the REALITY key (X25519, 32 bytes in unpadded URL-safe base64) and the short ID (up to 8 bytes in
// hex, even length).
func (r *Reality) build() (*realityOptions, error) {
	key := strings.TrimSpace(r.PublicKey)
	if decoded, err := base64.RawURLEncoding.Strict().DecodeString(key); err != nil || len(decoded) != 32 {
		return nil, refuse(CodeOption, "tls.reality.public_key", "not an X25519 key in URL-safe base64")
	}
	shortID := strings.ToLower(strings.TrimSpace(r.ShortID))
	if len(shortID) > 16 || len(shortID)%2 != 0 || strings.ContainsFunc(shortID, func(c rune) bool {
		return !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f')
	}) {
		return nil, refuse(CodeOption, "tls.reality.short_id", "not up to 16 hex digits of even length")
	}
	return &realityOptions{Enabled: true, PublicKey: key, ShortID: shortID}, nil
}
