package crash

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
)

// The original id distinguishes exits whose private values differ. Only
// use it to suppress replay of an already queued pre-migration crash.
// The receiver still computes the actual event id from the entire tail.
const priorPrefix = "crown-exit-v1 "

var priorLine = regexp.MustCompile("^crown-exit-v1 ([a-f0-9]{32})$")

func (f Fields) LegacyID() string { return f.legacyID }

func coreID(tail []byte, code int, uptime int64) string {
	return exitID(ProcessCore, strconv.Itoa(code), strconv.FormatInt(uptime, 10), string(tail))
}

// SafeCoreTail projects stderr onto a minimal traceback that the existing
// core reader can symbolize. A free-form value, even a plausible runtime
// diagnostic, can contain arbitrary input. Only keep fixed classifications.
func SafeCoreTail(tail []byte, code int, uptime int64) []byte {
	if len(tail) == 0 || len(tail) > MaxRecordBytes || code == 0 || uptime < 0 {
		return nil
	}
	lines, start, kind := panicLines(tail)
	if start < 0 {
		return nil
	}
	line := lines[start]
	switch line {
	case "panic: runtime error: invalid memory address or nil pointer dereference",
		"panic: runtime error: integer divide by zero",
		"panic: runtime error: makeslice: len out of range",
		"panic: assignment to entry in nil map",
		"panic: close of closed channel",
		"panic: send on closed channel",
		"fatal error: concurrent map writes",
		"fatal error: concurrent map read and map write",
		"fatal error: concurrent map iteration and map write",
		"fatal error: stack overflow",
		"fatal error: out of memory",
		"fatal error: unexpected signal during runtime execution":
	default:
		switch {
		case kind == KindGoFatal:
			line = "fatal error: <redacted>"
		case strings.HasPrefix(line, "panic: runtime error: "):
			line = "panic: runtime error: <redacted>"
		default:
			line = "panic: <redacted>"
		}
	}
	body := "\n" + line + "\n" + safeTraceback(lines[start+1:])
	if len(body)+len(priorPrefix)+32 > MaxRecordBytes {
		return nil
	}
	if start == 1 && priorLine.MatchString(lines[0]) && bytes.Equal(tail, []byte(lines[0]+body)) {
		return bytes.Clone(tail)
	}
	return []byte(priorPrefix + coreID(tail, code, uptime) + body)
}
