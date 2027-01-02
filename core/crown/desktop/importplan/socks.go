package importplan

import (
	"bytes"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Normalize two Qt spellings before the shared parser checks the link
// again. Preserve the rest of the authority, query and fragment verbatim.
func localSOCKSLink(raw string) (string, bool) {
	scheme, body, _ := strings.Cut(raw, "://")
	address, _, _ := strings.Cut(body, "#")
	path, query, _ := strings.Cut(address, "?")
	authority, _, _ := strings.Cut(path, "/")

	// socks::ParseFromLink also tries standard base64 user:password
	// when the password delimiter is present but the password is empty.
	if at := strings.LastIndexByte(authority, '@'); at > 0 && authority[at-1] == ':' {
		token, err := url.PathUnescape(authority[:at-1])
		if pair := decode(token); err == nil && !strings.ContainsAny(token, "-_\r\n") && bytes.IndexByte(pair, ':') >= 0 {
			if !utf8.Valid(pair) {
				return "", false
			}
			raw = scheme + "://" + body[:at-1] + body[at:]
		}
	}

	// Qt reads uot as a switch. Every positive integer enables it. The
	// shared parser only recognizes 1 and true, so e.g. 2 would silently
	// produce an ordinary SOCKS row instead of a storage-only UoT row.
	if query == "" {
		return raw, true
	}
	start := strings.IndexByte(raw, '?') + 1
	for field := range strings.SplitSeq(query, "&") {
		key, value, _ := strings.Cut(field, "=")
		if name, err := url.PathUnescape(key); err == nil && name == "uot" {
			text, _ := url.PathUnescape(value)
			if n, err := strconv.ParseInt(strings.TrimSpace(text), 10, 32); err == nil && n > 0 && text != "1" {
				return raw[:start+len(key)+1] + "1" + raw[start+len(field):], true
			}
			break
		}
		start += len(field) + 1
	}
	return raw, true
}
