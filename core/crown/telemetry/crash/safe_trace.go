package crash

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// A partial match of an oversized hex number would create a different PC.
var traceSignal = regexp.MustCompile(`^\[signal .*\bpc=0x([0-9a-fA-F]{1,16})\]$`)

// safeTraceback takes the lines immediately following the panic. Only the
// receiving core knows its own goexitRel. Translating every PC by the same
// multiple of 64 KiB preserves both the relative PCs and its alignment check.
func safeTraceback(rest []string) string {
	first := 0
	for first < len(rest) && !goroutineRe.MatchString(rest[first]) {
		first++
	}
	if first == len(rest) {
		return ""
	}
	stack := rest[first+1:]
	var anchor goFrame
	for i, line := range stack {
		if i+1 == len(stack) || !strings.HasPrefix(line, "runtime.goexit(") {
			continue
		}
		f, ok := traceFrame(line, stack[i+1])
		if !ok || f.function != "runtime.goexit" {
			continue
		}
		if anchor.hasPC && f.pc-f.offset != anchor.pc-anchor.offset {
			return ""
		}
		if !anchor.hasPC {
			anchor = f
		}
	}
	if !anchor.hasPC {
		return ""
	}
	origin := (anchor.pc - anchor.offset) &^ uint64(0xffff)
	var out strings.Builder
	for _, line := range rest[:first] {
		if line == "" {
			break
		}
		if m := traceSignal.FindStringSubmatch(line); m != nil {
			pc, err := strconv.ParseUint(m[1], 16, 64)
			if adjusted := tracePC(pc, origin); err == nil && adjusted != 0 {
				fmt.Fprintf(&out, "[signal pc=0x%x]\n", adjusted)
			}
			break
		}
	}
	haveSignal := out.Len() != 0
	out.WriteString("goroutine 1 [running]:\n")
	count := 0
	included := false
	for i, line := range stack {
		if i+1 == len(stack) || line == "" || goroutineRe.MatchString(line) || count == MaxFrames {
			break
		}
		f, ok := traceFrame(line, stack[i+1])
		if !ok || tracePC(f.pc, origin) == 0 {
			continue
		}
		writeTraceFrame(&out, f, origin)
		included = included || f.function == "runtime.goexit"
		count++
	}
	if !included {
		if count == 0 && !haveSignal {
			return ""
		}
		// baseOf scans beyond the first blank line. Keep the anchor out
		// of firstGoroutine when it came from another stack or past the cap.
		out.WriteByte('\n')
		writeTraceFrame(&out, anchor, origin)
	}
	return out.String()
}

// A fixed synthetic page makes the translation idempotent. Reject distant
// addresses rather than mapping a heap or stack pointer into the image.
func tracePC(pc, origin uint64) uint64 {
	if pc < 1<<16 || pc >= 1<<57 {
		return 0
	}
	delta := int64(pc) - int64(origin)
	if delta < -(1<<28) || delta >= 1<<28 {
		return 0
	}
	return uint64(0x40000000 + delta)
}

func traceFrame(line, location string) (goFrame, bool) {
	if !strings.HasSuffix(line, ")") || !strings.Contains(line, "(") || strings.TrimSpace(line) != line ||
		strings.HasPrefix(line, "created by ") || strings.HasPrefix(line, "...") {
		return goFrame{}, false
	}
	m := locationRe.FindStringSubmatch(location)
	if m == nil || len(m[1]) > 16 || len(m[2]) > 16 {
		return goFrame{}, false
	}
	offset, offsetErr := strconv.ParseUint(m[1], 16, 64)
	pc, pcErr := strconv.ParseUint(m[2], 16, 64)
	if pcErr != nil || offsetErr != nil || offset > 1<<20 || pc >= 1<<57 || pc < offset+(1<<16) {
		return goFrame{}, false
	}
	return goFrame{function: functionName(line), offset: offset, pc: pc, hasPC: true}, true
}

func writeTraceFrame(out *strings.Builder, f goFrame, origin uint64) {
	// Even a syntactically valid Go symbol can be a host, path or token.
	// Keep only known labels. '?' deliberately fails the receiver's symbolRe
	// while retaining the frame location and its numeric offset here.
	name := f.function
	switch name {
	case "panic", "runtime.goexit", "runtime.main", "runtime.fatal", "runtime.throw",
		"runtime.gopanic", "runtime.sigpanic", "runtime.panicmem", "runtime.panicIndex",
		"runtime.mapassign_fast64", "runtime.gopark", "runtime.chanrecv", "runtime.chanrecv1",
		"main.main", "main.main.func1", "main.RunCore", "main.runCore", "main.runAttached",
		"main.watchParent", "main.watchMemory", "main.releaseOnSignal", "main.writeHeapProfile",
		"main.serve", "main.(*conn).handle", "main.badValue", "main.mapWriter",
		"sync.(*WaitGroup).Wait", "sync.(*Mutex).Lock", "sync.(*Once).Do", "fmt.Sprintf", "fmt.Errorf":
	default:
		name = "?"
	}
	fmt.Fprintf(out, "%s()\n\t?:1 +0x%x pc=0x%x\n", name, f.offset, tracePC(f.pc, origin))
}
