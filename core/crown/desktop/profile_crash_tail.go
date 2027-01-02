package desktop

import (
	"bytes"
	"regexp"
	"time"

	"ThroneCore/crown/api"
)

const (
	coreCrashLineLimit = 4096
	coreCrashTailLimit = 64 << 10
	coreCrashWindow    = 10 * time.Second
)

// Crashes.cpp recognizes exactly one optional Go log stamp. Keep the
// original bytes only in memory. The folder reduces the tail to a safe
// traceback before writing a file or delivering a report.
var coreCrashPrefix = regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}(\.\d+)? )?(panic:|fatal error:|Core panicked:)`)

// Single owner, one explicitly started generation. Unlike Qt, a read
// cannot create a generation or replace the current one. The owner must
// exclude deliberate kills and failed starts before reporting an exit.
type coreCrashTail struct {
	gen                    uint64
	started, last, panicAt time.Time
	line                   [coreCrashLineLimit]byte
	n                      int
	matched                bool
	skip                   bool // the stream is inside a discarded line or an open trace line
	tail                   []byte
}

func (t *coreCrashTail) start(gen uint64, now time.Time) {
	*t = coreCrashTail{gen: gen, started: now, last: now}
}

func (t *coreCrashTail) feed(gen uint64, chunk []byte, now time.Time) {
	if gen == 0 || gen != t.gen {
		return
	}
	if now.Before(t.last) {
		*t = coreCrashTail{}
		return
	}
	t.last = now
	if t.matched && now.Sub(t.panicAt) > coreCrashWindow {
		// Expiry, even at the capture limit, is not a line boundary.
		t.skip = t.skip || t.tail == nil
		t.matched = false
		t.tail = nil
		t.clearLine()
	}

	for len(chunk) > 0 {
		if t.tail != nil {
			t.skip = chunk[len(chunk)-1] != '\n'
			t.tail = append(t.tail, chunk[:min(len(chunk), coreCrashTailLimit-len(t.tail))]...)
			return
		}
		end := bytes.IndexByte(chunk, '\n')
		complete := end >= 0
		if !complete {
			end = len(chunk)
		}
		part := chunk[:end]
		chunk = chunk[end:]
		if complete {
			chunk = chunk[1:]
		}

		// Discard the whole physical line, even when it arrived in one
		// large read or its last chunk starts with a valid-looking marker.
		if t.skip || len(part) > len(t.line)-t.n {
			t.skip = !complete
			t.matched = false
			t.clearLine()
			continue
		}
		t.n += copy(t.line[t.n:], part)
		// Qt can first recognize an unterminated line on exit. Start the
		// deadline when the prefix is visible, so a delayed LF or EOF
		// cannot revive an old panic. All accepted prefixes end in ':'.
		if !t.matched && bytes.IndexByte(part, ':') >= 0 && coreCrashPrefix.Match(t.line[:t.n]) {
			t.matched = true
			t.panicAt = now
		}
		if !complete {
			return
		}
		if t.matched {
			t.tail = make([]byte, 0, coreCrashTailLimit)
			t.tail = append(t.tail, t.line[:t.n]...)
			t.tail = append(t.tail, '\n')
		}
		t.clearLine()
	}
}

func (t *coreCrashTail) clearLine() {
	clear(t.line[:t.n])
	t.n = 0
}

// Consume the matching exit exactly once. Never return storage shared
// with an input chunk or with the next process.
func (t *coreCrashTail) exit(gen uint64, code int32, now time.Time) *api.TelemetryReportCrashRequest {
	if gen == 0 || gen != t.gen {
		return nil
	}
	defer func() { *t = coreCrashTail{} }()
	if code == 0 || !t.matched || now.Before(t.last) || now.Sub(t.panicAt) > coreCrashWindow {
		return nil
	}
	payload := t.tail
	if payload == nil {
		payload = bytes.Clone(t.line[:t.n])
	}
	return &api.TelemetryReportCrashRequest{Source: "core_stderr", Payload: payload, ExitCode: code, UptimeS: int64(now.Sub(t.started) / time.Second)}
}
