package crash

import (
	"regexp"
	"strings"
	"unicode"
)

// Redact hides what an own panic value may carry about the user (ReportRedactor for free text, telemetry D12): URLs,
// e-mails, paths, UUIDs, IP addresses, memory addresses, host names, the values after secret keys and long tokens
// become placeholders. It errs on the side of hiding: a Go selector ("sync.WaitGroup") reads as a host too.
func Redact(text string) string {
	for _, rule := range redactions {
		if rule.fn != nil {
			text = rule.re.ReplaceAllStringFunc(text, rule.fn)
		} else {
			text = rule.re.ReplaceAllString(text, rule.with)
		}
	}
	return text
}

type redaction struct {
	re   *regexp.Regexp
	with string
	fn   func(string) string
}

// redactions run in order: a URL before its host and path, a path before the host names in it, IPv4 before IPv6 (the
// port after an IPv4 address looks like an IPv6 group).
var redactions = []redaction{
	{re: regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://\S+`), with: "<url>"},
	{re: regexp.MustCompile(`[\p{L}\p{N}._%+-]+@[\p{L}\p{N}.-]+\.\p{L}{2,}`), with: "<email>"},
	{re: regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`), with: "<uuid>"},
	// The value after a key that names a secret, in any spelling of sing-box and Xray: "password hunter2",
	// "pbk=…", "short_id: …", "pre_shared_key …", "apiKey=…", "auth_str …", JSON's "password":"…" with a quoted value.
	{re: regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}])([\w-]*(?:password|passwd|pass|secret|token|key|psk|pbk|sid|short_?id|uuid|auth(?:_str)?))["']?[\s=:]+(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*')?[^\s,;)\]}]*`), with: "$1$2 <redacted>"},
	// A word of three parts and more joined by slashes, or of two with a file's extension: a relative path.
	{re: regexp.MustCompile(`[^\s/:"',]+/[^\s/:"',]+/[^\s:"',]*`), with: "<path>"},
	{re: regexp.MustCompile(`[^\s/:"',]+/[^\s/:"',]*\.[A-Za-z0-9]{1,8}\b`), with: "<path>"},
	// Windows paths (C:\…, C:/…, \\server\…), then POSIX ones (/…, ~/…, ./…, ../…) at the start of a word; any word with
	// a backslash.
	{re: regexp.MustCompile(`(?i)\b[a-z]:[\\/][^\s:"',]*`), with: "<path>"},
	{re: regexp.MustCompile(`\\\\\S+`), with: "<path>"},
	{re: regexp.MustCompile(`(^|[\s"'=:(\[,])(?:~|\.{1,2})?/[^\s:"')\],]*`), with: "$1<path>"},
	{re: regexp.MustCompile(`\S*\\\S*`), with: "<path>"},
	{re: regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?\b`), with: "<ip>"},
	// IPv6: two groups and more, not inside a word or right after a dot or a placeholder; with a zone and a port.
	{re: regexp.MustCompile(`(^|[^\w.<>])\[?(?i:[0-9a-f]{0,4}:){2,7}[0-9a-f]{0,4}(?:%\w+)?\]?(?::\d{1,5})?`), with: "$1<ip>"},
	{re: regexp.MustCompile(`(?i)\b0x[0-9a-f]+\b`), with: "<addr>"},
	// Host names in any case and script, with a port (\b is ASCII only: the edges are spelled out).
	{re: regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}.-])(?:[\p{L}\p{N}_](?:[\p{L}\p{N}_-]{0,61}[\p{L}\p{N}_])?\.)+(?:xn--[a-z0-9-]+|\p{L}{2,24})(?::\d{1,5})?`), with: "$1<host>"},
	// Keys, ids and passwords without a shape of their own: a token of 12 and more letters, digits and base64 marks
	// with both letters and digits.
	{re: regexp.MustCompile(`[A-Za-z0-9+/=_-]{12,}`), fn: func(token string) string {
		if strings.IndexFunc(token, unicode.IsLetter) >= 0 && strings.IndexFunc(token, unicode.IsDigit) >= 0 {
			return "<token>"
		}
		return token
	}},
}
