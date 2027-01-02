package protectionrecovery

import (
	"context"
	"net"
	"testing"
	"time"
)

type fake struct {
	disk                                                                     *record
	snap                                                                     snapshot
	children                                                                 map[int]process
	mutations                                                                []int
	noOp, failWrite, probeFailed, ownerChanged, failInspect, unknownLiveness bool
	probes                                                                   int
}

func (f *fake) load() (*record, error) {
	if f.disk == nil {
		return nil, nil
	}
	r := *f.disk
	return &r, nil
}
func (f *fake) save(r record) error {
	if f.failWrite {
		return errUnsafe
	}
	f.disk = &r
	return nil
}
func (f *fake) clear() error { f.disk = nil; return nil }
func (f *fake) inspect(context.Context) (snapshot, error) {
	if f.failInspect {
		return snapshot{}, errUnsafe
	}
	return f.snap, nil
}
func (f *fake) alive(p process) (bool, error) {
	if f.unknownLiveness {
		return false, errUnsafe
	}
	a, ok := f.children[p.PID]
	if ok && p != a {
		return false, errUnsafe
	}
	return ok, nil
}
func (f *fake) child(pid int, guard bool) (process, error) {
	p, ok := f.children[pid]
	if !ok || (pid == 21) != guard {
		return process{}, errUnsafe
	}
	return p, nil
}
func (f *fake) ownsTun(p process, _ [2]uint16) bool { return !f.ownerChanged && p == f.children[22] }
func (f *fake) traffic(context.Context) error {
	f.probes++
	if f.probeFailed {
		return errUnsafe
	}
	return nil
}
func (f *fake) remove(_ context.Context, s snapshot, i int) error {
	if f.snap != s {
		return errUnsafe
	}
	f.mutations = append(f.mutations, i)
	if !f.noOp {
		if i == 8 {
			f.snap.Redirect = table{}
		} else {
			f.snap.Rules[i] = digest{}
		}
	}
	return nil
}

func setup(guard bool) (*transaction, *fake) {
	q := &qualification{Plan: Plan{MTU: 1500, Guard: guard}, Config: hash([]byte("config")), Routes: digest{2}, Redirect: digest{3}, Guard: digest{4}}
	for i := range 4 {
		q.Rules[i] = digest{byte(5 + i)}
	}
	f := &fake{snap: snapshot{Foreign: digest{1}}, children: map[int]process{20: {20, 100}, 21: {21, 200}, 22: {22, 300}}}
	t := &transaction{system: f, journal: f, q: q, current: record{Owner: f.children[20], UID: 1000, Boot: "boot", Namespace: "net"}}
	return t, f
}
func start(t *testing.T, guard bool) (*transaction, *fake) {
	t.Helper()
	x, f := setup(guard)
	ctx := t.Context()
	if x.prepare(ctx, x.q.Plan) != nil || f.disk == nil {
		t.Fatal("no durable baseline")
	}
	if guard {
		if x.bind(ctx, 21, true, digest{}) != nil {
			t.Fatal("guard")
		}
		f.snap.Guard = table{Handle: 7, Exact: digest{15}, Shape: x.q.Guard}
	}
	if x.bind(ctx, 22, false, x.q.Config) != nil {
		t.Fatal("core")
	}
	f.snap.Link = 12
	f.snap.Routes = x.q.Routes
	f.snap.DNS = true
	f.snap.Rules = x.q.Rules
	f.snap.Redirect = table{Handle: 8, Exact: digest{16}, Shape: x.q.Redirect}
	if x.capture(ctx) != nil {
		t.Fatal("capture")
	}
	return x, f
}

func (f *fake) crash() {
	delete(f.children, 22)
	f.snap.Link = 0
	f.snap.DNS = false
	f.snap.Routes = digest{}
}

func TestGuardedDisconnect(t *testing.T) {
	for _, fail := range []bool{false, true} {
		x, f := start(t, true)
		f.probeFailed = fail
		if (x.verify(t.Context()) != nil) != fail || f.probes != 1 {
			t.Fatal("traffic verification")
		}
		f.crash()
		if x.rollback(t.Context(), true) != nil || len(f.mutations) != 5 || f.snap.Guard.Handle != 7 || f.disk == nil {
			t.Fatal("lost guard or recovery")
		}
		delete(f.children, 21)
		f.snap.Guard = table{}
		if x.rollback(t.Context(), false) != nil || f.disk != nil {
			t.Fatal("final readback")
		}
	}
}

func TestOwnerEOFAndRestart(t *testing.T) {
	x, f := start(t, false)
	f.crash()
	delete(f.children, 20)
	client, server := net.Pipe()
	done := make(chan struct{})
	go func() { x.serve(server, func() bool { return false }); close(done) }()
	client.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("blocked on owner EOF")
	}
	if f.disk != nil || len(f.mutations) != 5 {
		t.Fatal("orphaned")
	}
	x, f = start(t, false)
	delete(f.children, 20)
	f.crash()
	// The helper stopped after removing redirect but before the rules.
	f.disk.Redirect = table{}
	f.snap.Redirect = table{}
	x.r = nil
	x.current.Owner = process{99, 999}
	if x.recover(t.Context()) != nil || len(f.mutations) != 4 || f.disk != nil {
		t.Fatal("restart")
	}
}

func TestRefuseUnownedOrModified(t *testing.T) {
	for name, tamper := range map[string]func(*transaction, *fake){
		"owner alive":     func(x *transaction, f *fake) { f.children[20] = x.current.Owner },
		"PID reused":      func(x *transaction, f *fake) { f.children[22] = process{22, 301} },
		"guard survived":  func(x *transaction, f *fake) { f.snap.Guard = table{Handle: 7} },
		"DNS":             func(x *transaction, f *fake) { f.snap.DNS = true },
		"interface":       func(x *transaction, f *fake) { f.snap.Link = 12 },
		"foreign":         func(x *transaction, f *fake) { f.snap.Foreign = digest{9} },
		"unobserved":      func(x *transaction, f *fake) { f.disk.Link = 0; f.disk.Redirect = table{}; f.disk.Rules = [8]digest{} },
		"handle":          func(x *transaction, f *fake) { f.snap.Redirect.Handle++ },
		"content":         func(x *transaction, f *fake) { f.snap.Redirect.Exact[2]++ },
		"modified rule":   func(x *transaction, f *fake) { f.snap.Rules[2][4]++ },
		"wrong UID":       func(x *transaction, f *fake) { f.disk.UID++ },
		"other namespace": func(x *transaction, f *fake) { f.disk.Namespace = "other" },
		"reboot":          func(x *transaction, f *fake) { f.disk.Boot = "other" },
		"invalid journal": func(x *transaction, f *fake) { f.disk.Version++ },
		"inspection":      func(x *transaction, f *fake) { f.failInspect = true },
	} {
		t.Run(name, func(t *testing.T) {
			x, f := start(t, false)
			f.crash()
			delete(f.children, 20)
			tamper(x, f)
			x.r = nil
			x.current.Owner = process{23, 400}
			if x.recover(t.Context()) == nil || len(f.mutations) > 0 || f.disk == nil {
				t.Fatal("unsafe cleanup")
			}
		})
	}
}

func TestFailureRetainsJournal(t *testing.T) {
	x, f := start(t, false)
	f.crash()
	f.noOp = true
	if x.rollback(t.Context(), false) == nil || f.disk == nil || len(f.mutations) != 1 {
		t.Fatal("missing readback")
	}
	x, f = start(t, false)
	f.crash()
	f.disk.Version = 9
	if x.rollback(t.Context(), false) == nil || len(f.mutations) != 0 {
		t.Fatal("journal changed")
	}
	x, f = setup(false)
	f.failWrite = true
	if x.prepare(t.Context(), x.q.Plan) == nil || x.r != nil {
		t.Fatal("prepare survived failed save")
	}
	f.failWrite = false
	f.snap.Rules[1] = digest{1}
	if x.prepare(t.Context(), x.q.Plan) == nil || f.disk != nil {
		t.Fatal("occupied baseline")
	}
}

func TestVerifyRequiresLiveIdentity(t *testing.T) {
	for _, change := range []func(*fake){
		func(f *fake) { f.ownerChanged = true },
		func(f *fake) { f.children[21] = process{21, 9} },
		func(f *fake) { f.snap.Guard.Handle++ },
		func(f *fake) { f.snap.Link++ },
		func(f *fake) { f.snap.DNS = false },
		func(f *fake) { f.snap.Routes = digest{} },
		func(f *fake) { f.snap.Rules[1] = digest{} },
	} {
		x, f := start(t, true)
		change(f)
		if x.verify(t.Context()) == nil || f.probes != 0 {
			t.Fatal("unsafe traffic probe")
		}
	}
}

func TestWatchProtocol(t *testing.T) {
	if Qualified() {
		t.Fatal("preview qualification")
	}
	x, f := setup(false)
	f.unknownLiveness = true
	c, s := net.Pipe()
	w := watch(c)
	done := make(chan struct{})
	go func() { x.serve(s, func() bool { return true }); close(done) }()
	ctx := t.Context()
	if w.call(ctx, prepareRequest(x.q.Plan)) != nil || w.BindGuard(ctx, 21) == nil ||
		w.BindCore(ctx, 22, []byte("other")) == nil || w.BindCore(ctx, 22, []byte("config")) != nil ||
		w.Verify(ctx) == nil || w.Capture(ctx) == nil {
		t.Fatal("protocol")
	}
	c.Close()
	select {
	case <-w.Done():
	case <-time.After(time.Second):
		t.Fatal("watch not cancelled")
	}
	// Unconfirmed exit must retain the record.
	<-done
	if f.disk == nil || len(f.mutations) > 0 {
		t.Fatal("live child")
	}
}

func TestBeforeStop(t *testing.T) {
	x, f := start(t, true)
	if x.readback(t.Context(), true) != nil {
		t.Fatal("verified guard")
	}
	delete(f.children, 21)
	f.snap.Guard = table{}
	if x.readback(t.Context(), true) != nil || x.verify(t.Context()) == nil {
		t.Fatal("guard loss")
	}
	f.snap.Rules[0] = digest{77}
	if x.readback(t.Context(), true) == nil || f.disk == nil {
		t.Fatal("externally changed rule")
	}
}

func TestRecordRoundTrip(t *testing.T) {
	_, f := start(t, true)
	raw, err := encodeRecord(*f.disk)
	if err != nil || len(raw) > 8192 {
		t.Fatal("encoding")
	}
	r, err := decodeRecord(raw)
	if err != nil || r == nil || *r != *f.disk {
		t.Fatal("cannot read own durable record")
	}
	raw[5] ^= 1
	for _, bad := range [][]byte{nil, raw[:10], raw, raw[32:], append(raw, ' ')} {
		if _, err := decodeRecord(bad); err == nil {
			t.Fatal("accepted corrupt record")
		}
	}
}
