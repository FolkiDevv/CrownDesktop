package crash

import "regexp"

// Redact hides what an own panic value may carry about the user (ReportRedactor for free text, telemetry D12): URLs,
// e-mails, paths, UUIDs, IP addresses, memory addresses and host names become placeholders. It errs on the side of
// hiding: a Go selector in lower case ("config.json") reads as a host too.
func Redact(text string) string {
	for _, rule := range redactions {
		text = rule.re.ReplaceAllString(text, rule.with)
	}
	return text
}

type redaction struct {
	re   *regexp.Regexp
	with string
}

// redactions run in order: a URL before its host and path, a path before the host names in it.
var redactions = []redaction{
	{regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://\S+`), "<url>"},
	{regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`), "<email>"},
	{regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`), "<uuid>"},
	// Windows paths (C:\…, C:/…, \\server\…), then POSIX ones (/…, ~/…, ./…, ../…) at the start of a word; any word with
	// a backslash.
	{regexp.MustCompile(`(?i)\b[a-z]:[\\/][^\s:"',]*`), "<path>"},
	{regexp.MustCompile(`\\\\\S+`), "<path>"},
	{regexp.MustCompile(`(^|[\s"'=(\[,])(?:~|\.{1,2})?/[^\s:"')\],]*`), "$1<path>"},
	{regexp.MustCompile(`\S*\\\S*`), "<path>"},
	// IPv6 (two groups and more, with :: or full), IPv4, each with a port.
	{regexp.MustCompile(`\[?(?i:[0-9a-f]{0,4}:){2,7}[0-9a-f]{0,4}(?:%\w+)?\]?(?::\d{1,5})?`), "<ip>"},
	{regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?\b`), "<ip>"},
	{regexp.MustCompile(`(?i)\b0x[0-9a-f]+\b`), "<addr>"},
	// Host names: lower-case labels with a lower-case top-level domain, with a port.
	{regexp.MustCompile(`\b(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,24}\b(?::\d{1,5})?`), "<host>"},
}
