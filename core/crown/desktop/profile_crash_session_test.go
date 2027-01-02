package desktop

import (
	"context"
	"testing"
	"time"

	"ThroneCore/crown/desktop/telemetryclient"
)

func watchSessionFixture(t *testing.T) (*profileWindow, *ownerPeer, *standCrashFolder) {
	t.Helper()
	w := clientFixture(t, telemetryOwnerDir(t))
	localSubscriptionFixture(t, w)
	writeStandSource(t, w)
	w.source.library.options.allowPlan = func(context.Context, []byte) bool { return false }
	q := &standCrashFolder{epoch: 88}
	p := attachStandPeer(t, w, q)
	q.files, q.group, q.revision = w.stand.files, w.stand.group, w.list.generation
	if w.crashSession(t.Context()) != t.Context() {
		t.Fatal("enabled before registration")
	}
	p.until(t, w, func(v telemetryclient.View) bool { return v.Runner && p.parked != 0 })
	return w, p, q
}

func TestStandWatchGates(t *testing.T) {
	w, p, q := watchSessionFixture(t)
	s := w.stand
	owner := w.source.library
	policy := owner.options.allowPlan
	check := func(label string) {
		t.Helper()
		ctx := t.Context()
		if w.crashSession(ctx) != ctx || profileCrashWatch(ctx, 1) != nil || q.done != nil {
			t.Fatal(label)
		}
	}
	w.stand = nil
	check("absent")
	w.stand = s
	s.crashes = nil
	check("unrequested")
	s.crashes = q
	w.list.system = true
	check("system proxy")
	w.list.system = false
	w.list.protection.Tun = true
	check("TUN")
	w.list.protection.Tun = false
	owner.options.allowPlan = nil
	check("ordinary profile")
	owner.options.allowPlan = policy
	w.peer = &profileTelemetryPeer{}
	check("ordinary peer")
	w.peer = nil
	q.withdrawn = true
	check("withdrawn")
	q.withdrawn = false
	q.group++
	check("different group")
	q.group--
	q.revision++
	check("different revision")
	q.revision--
	q.epoch = 0
	check("no epoch")
	closeStandOwner(t, w, p)
}

func TestStandWatchAttempts(t *testing.T) {
	w, p, q := watchSessionFixture(t)
	life, finish := context.WithCancel(t.Context())
	defer finish()
	op := w.crashSession(life)
	start, started := context.WithCancel(op)
	if profileCrashWatch(start, 0) != nil {
		t.Fatal("missing generation")
	}
	old := profileCrashWatch(start, 1)
	if old == nil {
		t.Fatal("missing first watch")
	}
	old.arm()
	watchTailWrite(t, old, []byte("panic: stale\n"))
	current := profileCrashWatch(start, 1)
	if current == nil || current == old {
		t.Fatal("retry reused observer")
	}
	started()
	checkWatchRetired(t, old)
	old.finish(2)
	if profileCrashWatch(start, 2) != nil {
		t.Fatal("cancelled start")
	}
	current.arm()
	watchTailWrite(t, current, []byte("panic: current\n"))
	current.mu.Lock()
	armed := current.armed
	current.mu.Unlock()
	if !armed {
		t.Fatal("short start context cancelled the session")
	}
	finish()
	current.finish(2)
	select {
	case <-q.done:
	case <-time.After(2 * time.Second):
		t.Fatal("session retained")
	}
	if rows, ok := q.read(time.Now()); !ok || len(rows) != 0 {
		t.Fatal("stale or cancelled termination captured")
	}
	closeStandOwner(t, w, p)
}

func TestStandWatchBacklog(t *testing.T) {
	for _, end := range []string{"cancel", "withdraw", "shutdown"} {
		t.Run(end, func(t *testing.T) {
			w, p, q := watchSessionFixture(t)
			life, cancel := context.WithCancel(t.Context())
			defer cancel()
			var last *coreCrashWatch
			for i := range standCrashCapacity {
				last = profileCrashWatch(w.crashSession(life), uint64(i+1))
				if last == nil {
					t.Fatal("missing watch", i)
				}
				last.arm()
			}
			if w.crashSession(life) != life {
				t.Fatal("unbounded backlog")
			}
			// This report waits behind an unfinished connection. Withdrawal
			// must retire the entire chain without waiting for another read.
			watchTailWrite(t, last, []byte("panic: deferred\n"))
			if end != "cancel" {
				last.finish(2)
			}
			switch end {
			case "withdraw":
				toggleStandGroup(t, w, true)
			case "shutdown":
				closeStandOwner(t, w, p)
			default:
				cancel()
			}
			select {
			case <-q.done:
			case <-time.After(2 * time.Second):
				t.Fatal("worker retained")
			}
			if rows, ok := q.read(time.Now()); !ok || len(rows) != 0 || len(q.slots) != 0 {
				t.Fatal("late handoff or leaked slot")
			}
			if end != "shutdown" {
				closeStandOwner(t, w, p)
			}
		})
	}
}
