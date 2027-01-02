package desktop

import (
	"bytes"
	"testing"
	"time"
)

func TestStandCrashTailMarkers(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	for _, tc := range []struct{ name, tail string }{
		{"panic", "panic: synthetic\n\ngoroutine 1 [running]:\n"},
		{"fatal", "fatal error: synthetic\r\nsecond\r\n"},
		{"wrapper", "Core panicked: synthetic\npanic: runtime\n"},
		{"stamp", "2026/06/08 15:06:01 panic: stamped\r\n"},
		{"fraction", "2026/06/08 15:06:01.123456789 fatal error: stamped\n"},
		{"no_lf", "2026/06/08 15:06:01.1 Core panicked: incomplete"},
		{"marker_only", "panic:"},
		{"binary", "panic: x\x00y\xff\n\xfeunterminated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := []byte("ordinary private stderr\r\n\nprefix panic: unrelated\n" + tc.tail)
			for split := 0; split <= len(input); split++ {
				var tail coreCrashTail
				tail.start(1, now)
				tail.feed(1, input[:split], now)
				tail.feed(1, input[split:], now.Add(time.Second))
				got := tail.exit(1, -1, now.Add(2900*time.Millisecond))
				if got == nil || got.Source != "core_stderr" || got.ExitCode != -1 || got.UptimeS != 2 || string(got.Payload) != tc.tail {
					t.Fatalf("incorrect provenance or bytes at split %d", split)
				}
			}
		})
	}
}

func TestStandCrashTailReject(t *testing.T) {
	now := time.Time{}
	for i, line := range []string{
		"", "exit status 2\n", "SIGABRT\n", "goroutine 1 [running]:\n", "prefix panic: x\n",
		" panic: x\n", "panic : x\n", "PANIC: x\n", "panic", "fatal error", "Core panic:",
		"pan\nic: x\n", "fatal er\r\nror: x", "Core panicked\n: x", "plain\rpanic: suffix\n",
		"2026/06/08 15:06:01. panic: x", "2026/06/08 15:06:01  panic: x",
		"2026/06/08 15:06:01\tx panic: x", "2026/06/08 15:06:01 pan\nic: x",
		"2026-06-08 15:06:01 panic: x", "2026/06/08 15:06:01 2026/06/08 15:06:01 panic: x",
	} {
		var tail coreCrashTail
		tail.start(8, now)
		data := []byte(line)
		for j := range data {
			tail.feed(8, data[j:j+1], now)
		}
		if tail.exit(8, 3, now) != nil {
			t.Fatalf("false marker in case %d", i)
		}
	}
}

func TestStandCrashTailGeneration(t *testing.T) {
	var tail coreCrashTail
	now := time.Unix(123, 0)
	bad := []byte("panic: unrelated\n")
	tail.feed(3, bad, now)
	if tail.exit(3, 3, now) != nil {
		t.Fatal("pre-start data accepted")
	}
	tail.start(0, now)
	tail.feed(0, bad, now)
	if tail.exit(0, 3, now) != nil {
		t.Fatal("zero generation accepted")
	}
	tail.start(3, now)
	tail.feed(3, bad, now)
	tail.start(4, now.Add(time.Second))
	tail.feed(4, []byte("pan"), now.Add(time.Second))
	tail.feed(3, bad, now.Add(90*time.Second))
	if tail.exit(3, 2, now) != nil {
		t.Fatal("stale exit accepted")
	}
	tail.feed(4, []byte("ic: owner\n"), now.Add(2*time.Second))
	got := tail.exit(4, 3, now.Add(3*time.Second))
	if got == nil || got.ExitCode != 3 || got.UptimeS != 2 || string(got.Payload) != "panic: owner\n" {
		t.Fatal("lost generation binding")
	}
	tail.feed(4, bad, now)
	if tail.exit(4, 3, now) != nil {
		t.Fatal("replayed exit")
	}
	tail.start(5, now)
	tail.feed(5, bad, now)
	if tail.exit(5, 0, now) != nil || tail.exit(5, -1, now) != nil {
		t.Fatal("clean exit did not consume trace")
	}
}

func TestStandCrashTailWindow(t *testing.T) {
	start := time.Unix(1, 0)
	at := start.Add(time.Hour)
	for _, line := range []string{"panic: incomplete", "fatal error: full\n"} {
		for _, age := range []time.Duration{0, 10 * time.Second, 10*time.Second + time.Nanosecond} {
			var tail coreCrashTail
			tail.start(1, start)
			tail.feed(1, []byte(line), at)
			tail.feed(1, []byte("more"), at.Add(age/2))
			got := tail.exit(1, 2, at.Add(age))
			if age > 10*time.Second {
				if got != nil {
					t.Fatal("late exit accepted")
				}
			} else if got == nil || string(got.Payload) != line+"more" || got.UptimeS != 3600+int64(age/time.Second) {
				t.Fatal("deadline or uptime mismatch")
			}
		}
	}
	var tail coreCrashTail
	tail.start(1, start)
	tail.feed(1, []byte("panic: expired\ntrace\n"), at)
	tail.feed(1, []byte("ordinary\npanic: new\n"), at.Add(11*time.Second))
	got := tail.exit(1, 2, at.Add(12*time.Second))
	if got == nil || string(got.Payload) != "panic: new\n" {
		t.Fatal("new crash not isolated after expiry")
	}
	for _, line := range []string{"panic: stale", "panic: stale\npartial frame"} {
		tail.start(1, start)
		tail.feed(1, []byte(line), at)
		tail.feed(1, []byte("panic: suffix\n"), at.Add(11*time.Second))
		if tail.exit(1, 2, at.Add(12*time.Second)) != nil {
			t.Fatal("expiry created a line boundary")
		}
	}
	tail.start(1, start)
	tail.feed(1, []byte("panic: clock\n"), at)
	if tail.exit(1, 2, start) != nil {
		t.Fatal("backdated exit")
	}
	tail.start(1, start)
	tail.feed(1, []byte("panic: clock\n"), at)
	tail.feed(1, []byte("frame\n"), start)
	if tail.exit(1, 2, at) != nil {
		t.Fatal("backdated read retained report")
	}
}

func TestStandCrashTailBounds(t *testing.T) {
	now := time.Time{}
	exact := append([]byte("panic:"), bytes.Repeat([]byte{'a'}, 4096-len("panic:"))...)
	large := append(bytes.Clone(exact), 'x')
	for _, lf := range [][]byte{nil, []byte("\n")} {
		for _, test := range []struct {
			line []byte
			want bool
		}{{exact, true}, {large, false}} {
			data := append(bytes.Clone(test.line), lf...)
			for _, split := range []int{0, 1, 6, 4096, len(data)} {
				var tail coreCrashTail
				tail.start(1, now)
				tail.feed(1, data[:split], now)
				tail.feed(1, data[split:], now)
				got := tail.exit(1, 2, now)
				if (got != nil) != test.want || got != nil && !bytes.Equal(got.Payload, data) {
					t.Fatalf("line limit at split %d", split)
				}
			}
		}
	}
	var tail coreCrashTail
	fill := bytes.Repeat([]byte{'z'}, 1<<20)
	tail.start(1, now)
	tail.feed(1, fill, now)
	tail.feed(1, []byte("panic: oversize suffix\npanic: actual\n"), now)
	tail.feed(1, fill, now)
	tail.feed(1, []byte("panic: later\n"), now)
	if len(tail.tail) != 64<<10 || cap(tail.tail) > 64<<10 {
		t.Fatal("unbounded retained trace")
	}
	got := tail.exit(1, -1, now)
	want := append([]byte("panic: actual\n"), fill[:(64<<10)-len("panic: actual\n")]...)
	if got == nil || !bytes.Equal(got.Payload, want) {
		t.Fatal("wrong 64 KiB trace prefix")
	}

	// Track the real line boundary even after the retained bytes fill up.
	tail.start(2, now)
	tail.feed(2, []byte("panic: old\n"), now)
	tail.feed(2, fill, now)
	tail.feed(2, []byte("panic: suffix\n"), now.Add(11*time.Second))
	if tail.exit(2, 2, now.Add(11*time.Second)) != nil {
		t.Fatal("capture cap created a line boundary")
	}
}

func TestStandCrashTailOwnership(t *testing.T) {
	now := time.Time{}
	for _, text := range []string{"panic: short", "panic: trace\nframe\n"} {
		var tail coreCrashTail
		data := []byte(text)
		tail.start(1, now)
		for i := range data {
			tail.feed(1, data[i:i+1], now)
			data[i] = '?'
		}
		got := tail.exit(1, 2, now)
		tail.start(2, now)
		tail.feed(2, []byte("fatal error: next\n"), now)
		if got == nil || string(got.Payload) != text || got.UptimeS != 0 {
			t.Fatal("aliased payload")
		}
	}
}
