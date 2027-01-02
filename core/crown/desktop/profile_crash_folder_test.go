package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"ThroneCore/crown/api"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/crash"
)

type interruptedCrashStore struct{ store.Files }

func (s interruptedCrashStore) Save(string, []byte) error {
	return errors.New("synthetic retirement failed")
}

func TestStandCrashFolder(t *testing.T) {
	now := time.Now()
	req := &api.TelemetryReportCrashRequest{Source: "core_stderr", ExitCode: 2, Payload: []byte("panic: synthetic\n")}
	fresh := func() *standCrashFolder {
		return &standCrashFolder{files: store.Dir(telemetryOwnerDir(t)), epoch: 1, group: 1, revision: 1}
	}
	t.Run("limit", func(t *testing.T) {
		q := fresh()
		for i := range 11 {
			req.UptimeS = int64(i)
			if q.record(now, req) != (i < 10) {
				t.Fatal("capacity")
			}
		}
		n := 0
		q.drain(now.Add(7*24*time.Hour), func(r *api.TelemetryReportCrashRequest) bool {
			if r.UptimeS != int64(n) {
				t.Fatal("order")
			}
			n++
			return n < 3
		})
		rows, ok := q.read(now)
		if !ok || n != 3 || len(rows) != 8 {
			t.Fatal("unconfirmed entry lost")
		}
		q.drain(now.Add(7*24*time.Hour+time.Millisecond), func(*api.TelemetryReportCrashRequest) bool { t.Fatal("expired"); return true })
		if rows, ok = q.read(now); !ok || len(rows) != 0 {
			t.Fatal("pruning")
		}
	})
	t.Run("binding", func(t *testing.T) {
		q := fresh()
		if !q.record(now, req) {
			t.Fatal("fixture")
		}
		for _, other := range []*standCrashFolder{{files: q.files, epoch: 2, group: 1, revision: 1}, {files: q.files, epoch: 1, group: 2, revision: 1}, {files: q.files, epoch: 1, group: 1, revision: 2}} {
			other.drain(now, func(*api.TelemetryReportCrashRequest) bool { t.Fatal("crossed owners"); return false })
			if other.record(now, req) {
				t.Fatal("overwritten")
			}
		}
		if _, ok := q.read(now.Add(-time.Millisecond)); ok {
			t.Fatal("future")
		}
		if rows, ok := q.read(now); !ok || len(rows) != 1 {
			t.Fatal("original")
		}
	})
	t.Run("invalid", func(t *testing.T) {
		q := fresh()
		if q.record(now, nil) || !q.record(now, req) || !q.record(now, req) {
			t.Fatal("fixture")
		}
		raw, err := q.files.Load(standCrashFile)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range []int{0, 23, 25, len(raw) - 1} {
			if q.files.Save(standCrashFile, raw[:n]) != nil || q.record(now, req) {
				t.Fatal("invalid framing")
			}
		}
		raw[36] = 0
		if q.files.Save(standCrashFile, raw) != nil {
			t.Fatal("fixture")
		}
		seen := 0
		q.drain(now, func(*api.TelemetryReportCrashRequest) bool { seen++; return true })
		if rows, ok := q.read(now); seen != 1 || !ok || len(rows) != 0 {
			t.Fatal("broken payload did not retire separately")
		}
	})
}

// Mirror the two branches of api.TelemetryReportCrash against the
// fixture's own device. Never switch on or mutate the process singleton.
func acceptSyntheticCrash(t *testing.T, p *ownerPeer, r *api.TelemetryReportCrashRequest) string {
	t.Helper()
	var event crash.Crash
	switch r.Source {
	case "core_stderr":
		var ok bool
		event, ok = crash.FromCoreStderr(r.Payload, int(r.ExitCode), time.Duration(r.UptimeS)*time.Second)
		if !ok || r.ExitCode != 2 || r.UptimeS != 25 || bytes.Contains(r.Payload, []byte("before panic")) {
			t.Fatal("core tail")
		}
	case "native_record":
		var err error
		event, err = crash.FromNativeRecord(r.Payload)
		if err != nil || event.Fields.UptimeS != r.UptimeS {
			t.Fatal("UI record")
		}
	default:
		t.Fatal("source")
	}
	if p.registrations != 1 || !p.device.Enabled() {
		t.Fatal("before registration")
	}
	ver := event.Version
	if ver == "" {
		ver = p.device.Device().AppVersion
	}
	event.Fields.VC = telemetry.VersionCode(ver)
	event.Fields.Core = ver
	queued, err := p.device.EmitRecorded(event.ID, event.Process, "crash", event.Fields, event.Happened)
	if err != nil {
		t.Fatal(err)
	}
	if !queued {
		return ""
	}
	return event.ID
}

func TestStandCrashRestart(t *testing.T) {
	dir := telemetryOwnerDir(t)
	var pairs []telemetry.Identity
	var seen []string
	var first string
	for round := range 2 {
		w := clientFixture(t, dir)
		if round == 0 {
			localSubscriptionFixture(t, w)
			writeStandSource(t, w)
		}
		q := &standCrashFolder{epoch: 42}
		p := attachStandPeer(t, w, q)
		q.files, q.group, q.revision = w.stand.files, w.stand.group, w.list.generation
		now := time.Now()
		if round == 0 {
			var tail coreCrashTail
			tail.start(1, now.Add(-25*time.Second))
			tail.feed(1, []byte("before panic\npan"), now)
			tail.feed(1, []byte("ic: https://canary.invalid/example?token=CANARY\n"), now)
			core := tail.exit(1, 2, now)
			// Timestamp after first device registration for a synthetic UI record.
			native := &api.TelemetryReportCrashRequest{Source: "native_record", UptimeS: 17, Payload: []byte(fmt.Sprintf(
				"{\"v\":1,\"id\":\"00000000-0000-4000-8000-000000000123\",\"t\":%d,\"vn\":\"1.0.0-pre.3\",\"uptime_s\":17,\"signal\":11,\"message\":\"CANARY\"}", now.Add(time.Hour).UnixMilli()))}
			if !q.record(now, core) || !q.record(now, native) {
				t.Fatal("record")
			}
			q.files = interruptedCrashStore{q.files}
		} else if rows, ok := q.read(now); !ok || len(rows) != 2 {
			t.Fatal("restart lost pending reports")
		}
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		wg.Go(func() { w.serve(ctx, nil, nil, nil, 3) })
		stop := func() { cancel(); wg.Wait() }
		defer stop()
		var done <-chan struct{}
		limit := time.After(5 * time.Second)
		exports := 0
		waiting := false
	drain:
		for {
			select {
			case <-limit:
				t.Fatal("no crash completion")
			case <-done:
				break drain
			case f, ok := <-p.frames:
				if !ok {
					t.Fatal("closed early")
				}
				if r, isCrash := f.in.(*api.TelemetryReportCrashRequest); isCrash {
					if exports == 0 || waiting {
						t.Fatal("missing export barrier")
					}
					done = q.done
					seen = append(seen, r.Source)
					id := acceptSyntheticCrash(t, p, r)
					if len(seen) == 1 {
						first = id
					}
					if (len(seen) == 2) != (id == "") {
						t.Fatal("duplicate not absorbed or fresh record refused")
					}
					waiting = true
					p.reply(t, f.id, &api.TelemetryReportCrashResponse{EventId: id})
				} else {
					if e, ok := f.in.(*api.TelemetryExportStateRequest); ok && e.KnownRevision == -1 && e.WaitMs == 0 && p.device.Enabled() {
						exports++
						waiting = false
					}
					p.respond(t, f)
				}
			}
		}
		stop()
		if waiting || exports < 2+round {
			t.Fatal("early retirement")
		}
		if round == 0 {
			pairs = p.device.Pairs()
		} else if len(pairs) != 1 || !slices.Equal(p.restored, pairs) {
			t.Fatal("identity changed")
		}
		rows, ok := q.read(time.Now())
		if !ok || len(rows) != 2-2*round {
			t.Fatal("incorrect retirement")
		}
		data, err := w.stand.files.Load(store.StateFile)
		if err != nil || bytes.Contains(data, []byte("CANARY")) || bytes.Contains(data, []byte("canary.invalid")) {
			t.Fatal("unredacted state")
		}
		var kinds []string
		for _, e := range p.device.Pending(64, 1<<20) {
			var event struct{ Type, Kind, Process string }
			if json.Unmarshal(e.Body, &event) != nil {
				t.Fatal("bad event")
			}
			if event.Type != "crash" {
				continue
			}
			if bytes.Contains(e.Body, []byte("CANARY")) || bytes.Contains(e.Body, []byte("canary.invalid")) || len(kinds) == 0 && e.ID != first {
				t.Fatal("unredacted or changed event")
			}
			kinds = append(kinds, event.Process+"/"+event.Kind)
		}
		if !slices.Equal(kinds, []string{"core/go_panic", "ui/native"}[:1+round]) || p.uploads != 0 || w.telemetry.View().Alert != nil {
			t.Fatal("wrong events", kinds)
		}
		closeStandOwner(t, w, p)
	}
	if !slices.Equal(seen, []string{"core_stderr", "core_stderr", "native_record"}) {
		t.Fatal("wrong order")
	}
}

func TestStandCrashWithdrawal(t *testing.T) {
	w := clientFixture(t, telemetryOwnerDir(t))
	localSubscriptionFixture(t, w)
	writeStandSource(t, w)
	q := &standCrashFolder{epoch: 11}
	p := attachStandPeer(t, w, q)
	q.files, q.group, q.revision = w.stand.files, w.stand.group, w.list.generation
	if !q.record(time.Now(), &api.TelemetryReportCrashRequest{Source: "core_stderr", ExitCode: 2, Payload: []byte("panic: synthetic")}) {
		t.Fatal("fixture")
	}
	w.offerStandCrashes()
	if q.done != nil {
		t.Fatal("before registration")
	}
	p.until(t, w, func(v telemetryclient.View) bool { return v.Runner && p.parked != 0 })
	toggleStandGroup(t, w, true)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Mode == "farewell" })
	w.offerStandCrashes()
	if !q.withdrawn || q.done != nil || w.telemetry.CrashGrant() != nil {
		t.Fatal("drain after withdrawal")
	}
	toggleStandGroup(t, w, false)
	p.until(t, w, func(v telemetryclient.View) bool { return v.Runner })
	if w.telemetry.CrashGrant() == nil {
		t.Fatal("missing fresh consent")
	}
	w.offerStandCrashes()
	if rows, ok := q.read(time.Now()); !ok || len(rows) != 1 || q.done != nil {
		t.Fatal("rejoined subscription inherited batch")
	}
}
