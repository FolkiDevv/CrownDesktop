package desktop

import (
	"bytes"
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"ThroneCore/crown/api"
)

func watchTailWrite(t *testing.T, w *coreCrashWatch, data []byte) {
	t.Helper()
	if n, err := w.Write(data); err != nil || n != len(data) {
		t.Fatal("stderr was not drained")
	}
}

func checkWatchRetired(t *testing.T, w *coreCrashWatch) {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.gen != 0 || w.armed || w.session != nil || w.consent != nil || w.now != nil || w.report != nil || w.unwatch[0] != nil || w.unwatch[1] != nil ||
		w.tail.gen != 0 || w.tail.tail != nil || w.tail.n != 0 || w.tail.line != [coreCrashLineLimit]byte{} {
		t.Fatal("terminal writer retained a grant, callback, or stderr")
	}
}

func TestStandWatchTailInvalid(t *testing.T) {
	live := t.Context()
	retired, cancel := context.WithCancel(live)
	cancel()
	report := func(*api.TelemetryReportCrashRequest) { t.Fatal("invalid watcher reported") }
	now := func() time.Time { return time.Time{} }
	for i, w := range []*coreCrashWatch{
		newCoreCrashWatch(0, live, live, report, now),
		newCoreCrashWatch(1, nil, live, report, now),
		newCoreCrashWatch(1, live, nil, report, now),
		newCoreCrashWatch(1, retired, live, report, now),
		newCoreCrashWatch(1, live, retired, report, now),
		newCoreCrashWatch(1, live, live, nil, now),
		newCoreCrashWatch(1, live, live, report, nil),
	} {
		if w != nil {
			t.Fatalf("invalid watcher accepted at %d", i)
		}
		w.arm()
		watchTailWrite(t, w, []byte("panic: unavailable\n"))
		w.stop()
		w.finish(-1)
	}
}

func TestStandWatchTailArm(t *testing.T) {
	now := time.Time{}
	var reports []*api.TelemetryReportCrashRequest
	var w *coreCrashWatch
	w = newCoreCrashWatch(8, t.Context(), t.Context(), func(r *api.TelemetryReportCrashRequest) {
		// The owner can retire the child synchronously during handoff.
		checkWatchRetired(t, w)
		w.stop()
		w.finish(-1)
		reports = append(reports, r)
	}, func() time.Time { return now })
	if w == nil {
		t.Fatal("missing watch")
	}
	watchTailWrite(t, w, []byte("panic: before probe\nunverified prefix "))
	watchTailWrite(t, w, nil)
	if w.tail.n != 0 || w.tail.tail != nil || w.tail.line != [coreCrashLineLimit]byte{} {
		t.Fatal("pre-arm bytes retained")
	}
	now = now.Add(6 * time.Second)
	w.arm()
	watchTailWrite(t, w, []byte("panic: suffix\nprivate\npa"))
	w.arm()
	body := []byte("nic: verified\r\nframe")
	watchTailWrite(t, w, body)
	clear(body)
	now = now.Add(1900 * time.Millisecond)
	w.finish(-1)
	w.arm()
	watchTailWrite(t, w, []byte("panic: duplicate\n"))
	w.finish(2)
	if len(reports) != 1 || reports[0].Source != "core_stderr" || reports[0].ExitCode != -1 || reports[0].UptimeS != 7 ||
		string(reports[0].Payload) != "panic: verified\r\nframe" {
		t.Fatal("incorrect report provenance, boundary or process uptime")
	}
	checkWatchRetired(t, w)
}

func TestStandWatchTailDiscard(t *testing.T) {
	for _, name := range []string{"unverified", "intentional", "clean", "expired", "ordinary", "partial_prefix"} {
		t.Run(name, func(t *testing.T) {
			now := time.Time{}
			w := newCoreCrashWatch(2, t.Context(), t.Context(), func(*api.TelemetryReportCrashRequest) {
				t.Fatal("unexpected crash handoff")
			}, func() time.Time { return now })
			if w == nil {
				t.Fatal("missing watch")
			}
			if name == "partial_prefix" {
				watchTailWrite(t, w, []byte("pan"))
			}
			if name != "unverified" {
				w.arm()
			}
			code := int32(2)
			switch name {
			case "ordinary":
				watchTailWrite(t, w, []byte("ordinary stderr\n"))
			case "partial_prefix":
				watchTailWrite(t, w, []byte("ic: split at authorization\n"))
			default:
				watchTailWrite(t, w, []byte("fatal error: synthetic\ntrace\n"))
			}
			switch name {
			case "intentional":
				w.stop()
				w.arm()
				watchTailWrite(t, w, []byte("panic: after kill\n"))
			case "clean":
				code = 0
			case "expired":
				now = now.Add(coreCrashWindow + time.Nanosecond)
			}
			w.finish(code)
			w.finish(-1)
			checkWatchRetired(t, w)
		})
	}
}

func TestStandWatchTailRevocation(t *testing.T) {
	for _, name := range []string{"session", "consent", "before_arm", "during_finish"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				session, end := context.WithCancel(t.Context())
				defer end()
				consent, revoke := context.WithCancel(t.Context())
				defer revoke()
				var finishing bool
				w := newCoreCrashWatch(7, session, consent, func(*api.TelemetryReportCrashRequest) {
					t.Fatal("revoked writer reported")
				}, func() time.Time {
					if finishing {
						revoke()
					}
					return time.Time{}
				})
				if w == nil {
					t.Fatal("missing watch")
				}
				if name != "before_arm" {
					w.arm()
					watchTailWrite(t, w, []byte("panic: transient\ntrace"))
				}
				switch name {
				case "session":
					end()
				case "during_finish":
					finishing = true
					w.finish(-1)
				default:
					revoke()
				}
				// Idle children must release their trace without another write.
				synctest.Wait()
				checkWatchRetired(t, w)
				w.arm()
				watchTailWrite(t, w, []byte("panic: stale\n"))
				w.finish(2)
			})
		})
	}
}

func TestStandWatchTailConcurrent(t *testing.T) {
	var count atomic.Int32
	w := newCoreCrashWatch(12, t.Context(), t.Context(), func(r *api.TelemetryReportCrashRequest) {
		count.Add(1)
		if r.ExitCode != 2 || !bytes.HasPrefix(r.Payload, []byte("panic: owner\n")) || len(r.Payload) > coreCrashTailLimit {
			t.Error("invalid concurrent handoff")
		}
	}, func() time.Time { return time.Time{} })
	if w == nil {
		t.Fatal("missing watch")
	}
	w.arm()
	watchTailWrite(t, w, []byte("panic: owner\n"))
	start := make(chan struct{})
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			<-start
			w.arm()
			if n, err := w.Write([]byte("frame\n")); n != 6 || err != nil {
				t.Error("short concurrent write")
			}
			w.finish(2)
		})
	}
	close(start)
	group.Wait()
	if count.Load() != 1 {
		t.Fatal("expected exactly one handoff")
	}
	checkWatchRetired(t, w)
}
