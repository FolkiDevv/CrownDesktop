package crash

import (
	"fmt"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// The core's stderr after a Go panic or a fatal error, the core run with GOTRACEBACK=crash (TelemetryExits.nativeFields
// and legacyCrash read the same lines from logcat):
//
//	panic: runtime error: invalid memory address or nil pointer dereference
//	[signal 0xc0000005 code=0x0 addr=0x8 pc=0x7ff7c9a57343]
//
//	goroutine 5 gp=0x20d17e7270e0 m=0 mp=0x7ff7c9b41f60 [running]:
//	main.(*conn).handle(0x0?)
//		crown.example/throne/main.go:15 +0x3 fp=0x20d17e78ff90 sp=0x20d17e78ff88 pc=0x7ff7c9a57343
//	…
//	runtime.goexit({})
//		runtime/asm_amd64.s:1264 +0x1 fp=0x20d17e78ffe8 sp=0x20d17e78ffe0 pc=0x7ff7c9a2e6c1
//
// The panicking goroutine is the first one after the panic line. The traceback has absolute pcs; the module's base is
// found through runtime.goexit, which ends every goroutine's stack: its entry in the crashed core minus its offset in
// this binary (selfImage). The crashed core is this core's binary: the client restarts the same file.

// imageAlign is the alignment of an executable's load address: 64 KiB on Windows, a page elsewhere.
var imageAlign = map[bool]uint64{true: 64 << 10, false: 4 << 10}[runtime.GOOS == "windows"]

var (
	signalRe    = regexp.MustCompile(`^\[signal .*\bpc=0x([0-9a-fA-F]{1,16})\]?`)
	goroutineRe = regexp.MustCompile(`^goroutine \d+ .*\[.*\]:\s*$`)
	// locationRe is the second line of a frame: the file and line, then with GOTRACEBACK=crash the offset in the
	// function and the frame's pc.
	locationRe = regexp.MustCompile(`^\t\S.*:\d+(?: \+0x([0-9a-fA-F]+))?(?: .*\bpc=0x([0-9a-fA-F]+))?\s*$`)
	// recoveredRe is the mark of a panic that was recovered and panicked again.
	recoveredRe = regexp.MustCompile(`\s*\[recovered[^\]]*\]\s*$`)
	// symbolRe is a Go function's name as the traceback prints it.
	symbolRe = regexp.MustCompile(`^[\p{L}\p{N}_.*()\[\]{},/:%-]+$`)
	// conversionRe is the runtime's text of a failed type assertion, with Go type names only.
	conversionRe = regexp.MustCompile(`^interface conversion: (?:[\w.*\[\]/%]|interface \{\}|func\([\w.*\[\]/, ]*\))+ is (?:not (?:[\w.*\[\]/%]|interface \{\}|func\([\w.*\[\]/, ]*\))+: missing method \w+|(?:[\w.*\[\]/%]|interface \{\}|func\([\w.*\[\]/, ]*\))+(?:, not (?:[\w.*\[\]/%]|interface \{\}|func\([\w.*\[\]/, ]*\))+)?)(?: \(types from different (?:packages|scopes)\))?$`)
)

type goFrame struct {
	function string
	offset   uint64
	pc       uint64
	hasPC    bool
}

func panicLines(tail []byte) ([]string, int, string) {
	lines := strings.Split(strings.ReplaceAll(string(tail), "\r\n", "\n"), "\n")
	start := -1
	kind := ""
	for i, line := range lines {
		if strings.HasPrefix(line, "panic: ") {
			start, kind = i, KindGoPanic
		} else if strings.HasPrefix(line, "fatal error: ") {
			start, kind = i, KindGoFatal
		} else if start >= 0 && goroutineRe.MatchString(line) {
			break
		}
	}
	return lines, start, kind
}

// FromCoreStderr is the crash event of a crashed core from the tail of its stderr: go_panic for a "panic:" line,
// go_fatal for a "fatal error:" line. The runtime's line is the last such line before the traceback's first goroutine:
// a log line before it that starts the same way does not count. A tail with neither is not a crash (false).
func FromCoreStderr(tail []byte, exitCode int, uptime time.Duration) (Crash, bool) {
	lines, start, kind := panicLines(tail)
	if start < 0 {
		return Crash{}, false
	}
	happened := now()
	uptimeS := int64(uptime / time.Second)
	fields := Fields{
		ExitProcess: ProcessCore,
		ExitT:       happened.UnixMilli(),
		ABI:         abi(),
		Kind:        kind,
	}
	if uptimeS > 0 {
		fields.UptimeS = uptimeS
	}
	if kind == KindGoPanic {
		fields.Panic = PanicText(lines[start])
	} else {
		// The runtime's text is fixed, but "panic while printing panic value: …" carries a value: redacted too.
		fields.Panic = cut(Redact(strings.TrimSpace(lines[start])), maxPanicLine)
	}

	rest := lines[start+1:]
	self := selfImage()
	fields.BuildID = self.buildID
	base, haveBase := baseOf(rest, self)
	if haveBase {
		// The [signal … pc=…] line follows a nil dereference's panic and an "unexpected signal" fatal error alike.
		for _, line := range rest {
			if line == "" {
				break
			}
			if m := signalRe.FindStringSubmatch(line); m != nil {
				if pc, err := strconv.ParseUint(m[1], 16, 64); err == nil && pc >= base {
					fields.FaultRelPC = hexPC(pc - base)
				}
				break
			}
		}
		for _, frame := range firstGoroutine(rest) {
			if len(fields.Frames) == MaxFrames {
				break
			}
			if !frame.hasPC || frame.pc < base {
				continue
			}
			out := Frame{Module: self.module, RelPC: hexPC(frame.pc - base)}
			// A line another thread wrote between the function and its location is no Go symbol: no function then.
			if symbolRe.MatchString(frame.function) {
				offset := int64(frame.offset)
				out.Function, out.Offset = cut(frame.function, maxFunction), &offset
			}
			fields.Frames = append(fields.Frames, out)
		}
	}
	if start == 1 && priorLine.MatchString(lines[0]) && string(SafeCoreTail(tail, exitCode, uptimeS)) == string(tail) {
		fields.legacyID = strings.TrimPrefix(lines[0], priorPrefix)
	}
	id := coreID(tail, exitCode, uptimeS)
	return Crash{ID: id, Process: ProcessCore, Happened: happened, Fields: fields}, true
}

// PanicText keeps the runtime's longer diagnostic limit. Any panic value
// can start with "runtime error: ", so redact free text before cutting it.
func PanicText(line string) string {
	value := strings.TrimPrefix(strings.TrimSpace(line), "panic: ")
	value = recoveredRe.ReplaceAllString(value, "")
	// A failed type assertion is the runtime's text too, when it has Go type names only: they are no hosts.
	if conversionRe.MatchString(value) {
		return cut(value, maxPanicLine)
	}
	limit := maxPanicValue
	if strings.HasPrefix(value, "runtime error: ") {
		limit = maxPanicLine
	}
	return cut(Redact(value), limit)
}

// baseOf is the crashed core's module base: the entry of runtime.goexit in the traceback minus its offset in this
// binary. False when the traceback has no runtime.goexit with its pc (GOTRACEBACK below crash) or the binary's offset
// is unknown.
func baseOf(lines []string, self image) (uint64, bool) {
	if !self.anchored {
		return 0, false
	}
	for _, frame := range frames(lines, false) {
		if frame.function == "runtime.goexit" && frame.hasPC && frame.pc >= frame.offset {
			entry := frame.pc - frame.offset
			if entry < self.goexitRel {
				return 0, false
			}
			// An image starts on a page: another base is another binary's traceback (the core was updated since).
			base := entry - self.goexitRel
			return base, base%imageAlign == 0
		}
	}
	return 0, false
}

// firstGoroutine is the frames of the first goroutine in lines: the panicking one.
func firstGoroutine(lines []string) []goFrame {
	for i, line := range lines {
		if goroutineRe.MatchString(line) {
			return frames(lines[i+1:], true)
		}
	}
	return nil
}

// frames reads "function(args)" + "\tfile:line +0xoff … pc=0x…" pairs; with one, up to the end of the goroutine.
func frames(lines []string, one bool) []goFrame {
	var out []goFrame
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if line == "" {
			if one {
				break
			}
			continue
		}
		if strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "created by ") || strings.HasPrefix(line, "...") ||
			goroutineRe.MatchString(line) || i+1 == len(lines) {
			continue
		}
		m := locationRe.FindStringSubmatch(lines[i+1])
		if m == nil {
			continue
		}
		i++
		frame := goFrame{function: functionName(line)}
		if m[1] != "" {
			frame.offset, _ = strconv.ParseUint(m[1], 16, 64)
		}
		if m[2] != "" {
			if pc, err := strconv.ParseUint(m[2], 16, 64); err == nil {
				frame.pc, frame.hasPC = pc, true
			}
		}
		out = append(out, frame)
	}
	return out
}

// functionName drops the arguments: "main.(*conn).handle(0x0?)" → "main.(*conn).handle".
func functionName(line string) string {
	line = strings.TrimSpace(line)
	if !strings.HasSuffix(line, ")") {
		return line
	}
	depth := 0
	for i := len(line) - 1; i >= 0; i-- {
		switch line[i] {
		case ')':
			depth++
		case '(':
			depth--
			if depth == 0 {
				return line[:i]
			}
		}
	}
	return line
}

func hexPC(pc uint64) string { return fmt.Sprintf("0x%x", pc) }
