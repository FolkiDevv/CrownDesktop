package crash

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSafeTraceCoreImages(t *testing.T) {
	for _, tc := range []struct {
		name             string
		self             image
		rawPC, wantFault string
	}{
		{"windows_nil.stderr", generatorImage, "0x7ff7c9a57343", "0xa7343"},
		{"linux_nil.stderr", image{module: "ThroneCore", anchored: true, goexitRel: 0x7f120, buildID: generatorImage.buildID}, "0x49f563", "0x9f563"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.ReplaceAll(string(readTestdata(t, tc.name)), "\r\n", "\n")
			lines := strings.Split(raw, "\n")
			// The coordinator cannot use its own executable to interpret the core.
			useImage(t, image{})
			clean := safeTraceback(lines[1:])
			if clean == "" || safeTraceback(strings.Split(clean, "\n")) != clean || strings.Count(clean, "goroutine ") != 1 {
				t.Fatal("unstable or missing traceback")
			}
			for _, forbidden := range []string{"panic:", "fatal error:", tc.rawPC, "/", "gp=", "fp=", "sp=", ".go:", "code=", "addr=", "created by", "runtime.gopark"} {
				if strings.Contains(clean, forbidden) {
					t.Fatal("unfiltered trace field", forbidden)
				}
			}
			useImage(t, tc.self)
			before, ok := FromCoreStderr([]byte(raw), 2, time.Second)
			after, valid := FromCoreStderr([]byte(lines[0]+"\n"+clean), 2, time.Second)
			if !ok || !valid || before.Fields.FaultRelPC != tc.wantFault || after.Fields.FaultRelPC != tc.wantFault ||
				len(before.Fields.Frames) != 6 || !reflect.DeepEqual(before.Fields.Frames, after.Fields.Frames) {
				t.Fatal("core lost a function, location or fault offset")
			}
		})
	}
}

func TestSafeTraceHiddenSymbolsAndExternalAnchor(t *testing.T) {
	useImage(t, generatorImage)
	// A later goroutine supplies only the anchor. Its other frames are
	// private, even when their names are on the allowlist.
	makeTrace := func(base uint64) string {
		var b strings.Builder
		fmt.Fprintf(&b, "[signal CANARY addr=0x1234 pc=0x%x]\n\ngoroutine 87 gp=CANARY [running]:\n", base+0x98765)
		for i, label := range []string{"runtime.sigpanic", "main.CANARY", "runtime.CANARY", "CANARY.example", "example.org/CANARY.run", "main.main"} {
			fmt.Fprintf(&b, "%s(CANARY, 0x1234)\n\t/home/CANARY/profile.go:911 +0x%X sp=0x1234 pc=0x%X\n", label, i+1, base+0x98765+uint64(i))
		}
		fmt.Fprintf(&b, "goroutine 11 [CANARY]:\nmain.serve(CANARY)\n\tCANARY:9 +0x1 pc=0x%x\nruntime.goexit({})\n\tCANARY:1 +0x1 pc=0x%x\n", base+1234, base+generatorImage.goexitRel+1)
		return safeTraceback(strings.Split(b.String(), "\n"))
	}
	clean := makeTrace(0x700000000000)
	if clean == "" || clean != makeTrace(0x400000) || clean != safeTraceback(strings.Split(clean, "\n")) {
		t.Fatal("trace depends on load address or pass number")
	}
	for _, s := range []string{"CANARY", "example", "/", "0x1234", "main.serve", "87 ", "11 ", "sp=", "gp="} {
		if strings.Contains(clean, s) {
			t.Fatal("private value escaped")
		}
	}
	if strings.Count(clean, "goroutine ") != 1 || strings.Count(clean, "runtime.goexit()") != 1 || strings.Count(clean, "?()") != 4 {
		t.Fatal("unexpected symbol or goroutine")
	}
	raw := firstGoroutine(strings.Split(clean, "\n"))
	c, ok := FromCoreStderr([]byte("panic: synthetic\n"+clean), 2, time.Second)
	if !ok || len(c.Fields.Frames) != 6 || len(raw) != 6 || c.Fields.FaultRelPC != "0x98765" {
		t.Fatal("lost synthetic frame or fault")
	}
	for i, frame := range c.Fields.Frames {
		if raw[i].offset != uint64(i+1) || frame.RelPC != hexPC(0x98765+uint64(i)) {
			t.Fatal("lost hidden frame location")
		}
		if i > 0 && i < 5 && (frame.Function != "" || frame.Offset != nil) {
			t.Fatal("unknown label became a function")
		}
	}
}

func TestSafeTraceLimit(t *testing.T) {
	useImage(t, generatorImage)
	var b strings.Builder
	b.WriteString("goroutine 3 [running]:\n")
	for i := 0; i < MaxFrames+5; i++ {
		fmt.Fprintf(&b, "main.serve()\n\tfile.go:40 +0x2 pc=0x%x\n", 0x490000+i)
	}
	b.WriteString("runtime.goexit({})\n\tasm.s:4 +0x1 pc=0x47e6c1\n")
	clean := safeTraceback(strings.Split(b.String(), "\n"))
	if clean != safeTraceback(strings.Split(clean, "\n")) || len(clean) > 4096 || strings.Count(clean, "main.serve()") != MaxFrames {
		t.Fatal("trace exceeded frame limit or lost anchor")
	}
	c, ok := FromCoreStderr([]byte("fatal error: synthetic\n"+clean), 2, time.Second)
	if !ok || len(c.Fields.Frames) != MaxFrames || c.Fields.Frames[MaxFrames-1].RelPC != hexPC(0x90000+MaxFrames-1) {
		t.Fatal("receiver cannot recover capped trace")
	}
}

func TestSafeTraceMalformed(t *testing.T) {
	const header = "goroutine 1 [running]:\n"
	const frame = "main.main()\n\tf.go:4 +0x2 pc=0x490000\n"
	const anchor = "runtime.goexit({})\n\tasm.s:1 +0x1 pc=0x47e6c1\n"
	for i, trace := range []string{
		"", frame + anchor, header + frame, anchor + header + frame,
		header + frame + strings.Replace(anchor, "0x47e6c1", "0x0", 1),
		header + frame + strings.Replace(anchor, "0x47e6c1", "0x2", 1),
		header + frame + strings.Replace(anchor, "0x47e6c1", "0xffffffffffffffff", 1),
		header + frame + strings.Replace(anchor, "0x47e6c1", "0x10000000000000000", 1),
		header + frame + strings.Replace(anchor, "+0x1", "+0x10000000000000000", 1),
		header + frame + anchor + "\n" + header + strings.Replace(anchor, "0x47e6c1", "0x47e6c2", 1),
	} {
		if safeTraceback(strings.Split(trace, "\n")) != "" {
			t.Fatalf("untrusted anchor %d", i)
		}
	}
	signal := "[signal fault pc=0x12345678901234567]\n"
	bad := signal + header + strings.Replace(frame, "0x490000", "0x10000000000000000", 1) +
		strings.Replace(frame, "0x490000", "0x700000000001", 1) + strings.Replace(frame, "+0x2", "+0xffffffffffffffff", 1) + anchor
	if clean := safeTraceback(strings.Split(bad, "\n")); clean != safeTraceback(strings.Split(header+anchor, "\n")) || clean == "" {
		t.Fatal("malformed fault or frame affected the retained anchor")
	}
}
