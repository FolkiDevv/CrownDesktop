// Package protectionrecovery owns the independent Linux rollback transaction.
// The unprivileged client never supplies a path, rule, address or restore image.
package protectionrecovery

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"
)

var errUnsafe = errors.New("protection recovery could not be verified")

type digest = [32]byte

type Plan struct {
	MTU                 uint16
	IPv6, Strict, Guard bool
}

// A qualification is compiled into both ends for one measured installation,
// plan and traffic witness. No runtime setting can manufacture one.
type qualification struct {
	Crown, Core, Helper, Config, IP, NFT, Resolver digest
	Plan                                           Plan
	Routes, Redirect, Guard                        digest
	Rules                                          [8]digest
	Witness                                        witness
}

// No platform has passed the independent qualification matrix.
func approved() *qualification { return nil }

type process struct {
	PID   int
	Start uint64
}

type table struct {
	Handle       uint64
	Exact, Shape digest
	Ports        [2]uint16
}

type snapshot struct {
	Foreign         digest
	Link            int
	Routes          digest
	DNS             bool
	Guard, Redirect table
	Rules           [8]digest // 9000, 9001, 9002, 32768, first IPv4 then IPv6
}

type record struct {
	Version            int
	Boot, Namespace    string
	UID                uint32
	Owner, Guard, Core process
	Config, Foreign    digest
	Armed, Redirect    table
	Rules              [8]digest
	Link               int
}

type journal interface {
	load() (*record, error)
	save(record) error
	clear() error
}

type system interface {
	inspect(context.Context) (snapshot, error)
	child(int, bool) (process, error)
	alive(process) (bool, error)
	ownsTun(process, [2]uint16) bool
	remove(context.Context, snapshot, int) error
	traffic(context.Context) error
}

type transaction struct {
	system
	journal
	q       *qualification
	current record // boot, namespace and authenticated peer
	r       *record
}

func (t *transaction) prepare(ctx context.Context, p Plan) error {
	old, err := t.load()
	if err != nil || old != nil || t.r != nil || p != t.q.Plan {
		return errUnsafe
	}
	s, err := t.inspect(ctx)
	if err != nil || s.Foreign == (digest{}) || s != (snapshot{Foreign: s.Foreign}) {
		return errUnsafe
	}
	r := t.current
	r.Version = 1
	r.Config = t.q.Config
	r.Foreign = s.Foreign
	return t.commit(r)
}

func (t *transaction) commit(r record) error {
	old, err := t.load()
	if err != nil || (old == nil) != (t.r == nil) || old != nil && *old != *t.r || t.save(r) != nil {
		return errUnsafe
	}
	t.r = &r
	return nil
}

// Bind before the manager writes guard.Config or sends CheckConfig/Start.
// Refuse a second core attempt within this transaction.
func (t *transaction) bind(ctx context.Context, pid int, guard bool, config digest) error {
	if t.r == nil || t.r.Core.PID != 0 || guard && (!t.q.Plan.Guard || t.r.Guard.PID != 0) ||
		!guard && (config != t.q.Config || t.q.Plan.Guard != (t.r.Guard.PID != 0)) {
		return errUnsafe
	}
	r := *t.r
	child, err := t.child(pid, guard)
	if err != nil {
		return errUnsafe
	}
	s, err := t.inspect(ctx)
	if err != nil || s != (snapshot{Foreign: r.Foreign, Guard: s.Guard}) {
		return errUnsafe
	}
	if guard {
		if s.Guard != (table{}) {
			return errUnsafe
		}
		r.Guard = child
	} else {
		if t.q.Plan.Guard {
			g, err := t.child(r.Guard.PID, true)
			if err != nil || g != r.Guard || s.Guard.Handle == 0 || s.Guard.Shape != t.q.Guard {
				return errUnsafe
			}
		} else if s.Guard != (table{}) {
			return errUnsafe
		}
		r.Armed = s.Guard
		r.Core = child
	}
	return t.commit(r)
}

// Save the exact observed handles and content before any traffic probe.
// No name-only cleanup is permitted, even when Start raced a crash.
func (t *transaction) capture(ctx context.Context) error { return t.readback(ctx, false) }

// sing-tun tears down its own policy rules during Stop. Re-check the live
// configuration before that RPC. A guard already known to have exited
// cannot prevent explicit disconnect of an otherwise verified tunnel.
func (t *transaction) readback(ctx context.Context, stopping bool) error {
	if t.r == nil || t.r.Core.PID == 0 {
		return errUnsafe
	}
	r := *t.r
	armed := r.Armed
	if stopping {
		if r.Link == 0 {
			return errUnsafe
		}
		if live, err := t.alive(r.Core); err != nil {
			return errUnsafe
		} else if !live {
			return nil
		}
		if live, err := t.alive(r.Guard); err != nil {
			return errUnsafe
		} else if !live {
			armed = table{}
		}
	}
	s, err := t.inspect(ctx)
	if err != nil || s.Foreign != r.Foreign || s.Link <= 0 || s.Guard != armed ||
		!s.DNS || s.Rules != t.q.Rules || s.Routes != t.q.Routes || s.Redirect.Handle == 0 ||
		s.Redirect.Shape != t.q.Redirect || !t.ownsTun(r.Core, s.Redirect.Ports) {
		return errUnsafe
	}
	if armed != (table{}) {
		g, err := t.child(r.Guard.PID, true)
		if err != nil || g != r.Guard {
			return errUnsafe
		}
	}
	if r.Link != 0 {
		if r.Link != s.Link || r.Redirect != s.Redirect {
			return errUnsafe
		}
		return nil
	}
	r.Link, r.Redirect, r.Rules = s.Link, s.Redirect, s.Rules
	return t.commit(r)
}

func (t *transaction) verify(ctx context.Context) error {
	if t.r == nil || t.r.Link == 0 || t.capture(ctx) != nil || t.traffic(ctx) != nil || ctx.Err() != nil {
		return errUnsafe
	}
	return t.capture(ctx)
}

func (t *transaction) recover(ctx context.Context) error {
	r, err := t.load()
	if err != nil || t.r != nil {
		return errUnsafe
	}
	if r == nil {
		s, err := t.inspect(ctx)
		if err != nil || s.Foreign == (digest{}) || s != (snapshot{Foreign: s.Foreign}) {
			return errUnsafe
		}
		return nil
	}
	if r.Owner != t.current.Owner {
		if live, err := t.alive(r.Owner); err != nil || live {
			return errUnsafe
		}
	}
	t.r = r
	return t.rollback(ctx, false)
}

func (t *transaction) valid(r record) bool {
	validPID := func(p process) bool { return p.PID > 1 && p.Start != 0 }
	if r.Version != 1 || r.Boot != t.current.Boot || r.Namespace != t.current.Namespace ||
		r.UID != t.current.UID || r.Config != t.q.Config || r.Foreign == (digest{}) || !validPID(r.Owner) ||
		r.Guard != (process{}) && (!t.q.Plan.Guard || !validPID(r.Guard)) ||
		r.Core != (process{}) && (!validPID(r.Core) || t.q.Plan.Guard != (r.Guard.PID != 0)) {
		return false
	}
	if r.Core.PID != 0 && t.q.Plan.Guard {
		if r.Armed.Handle == 0 || r.Armed.Shape != t.q.Guard {
			return false
		}
	} else if r.Armed != (table{}) {
		return false
	}
	if r.Link == 0 {
		return r.Redirect == (table{}) && r.Rules == ([8]digest{})
	}
	for i, rule := range r.Rules {
		if rule != (digest{}) && rule != t.q.Rules[i] {
			return false
		}
	}
	return r.Link > 0 && r.Core.PID != 0 && (r.Redirect == (table{}) || r.Redirect.Handle != 0 && r.Redirect.Shape == t.q.Redirect && r.Redirect.Exact != (digest{}))
}

// Drain while the manager still holds guard stdin. Final rollback (also on
// owner EOF) waits for both children. Never signal a PID, revert global DNS,
// remove a link by name or remove the guard's socket-owned table.
func (t *transaction) rollback(ctx context.Context, drain bool) error {
	if t.r == nil || !t.valid(*t.r) {
		return errUnsafe
	}
	r := *t.r
	for {
		if ctx.Err() != nil {
			return errUnsafe
		}
		live, err := t.alive(r.Core)
		if err != nil {
			return errUnsafe
		}
		g, err := t.alive(r.Guard)
		if err != nil {
			return errUnsafe
		}
		if live || g && !drain {
			select {
			case <-ctx.Done():
				return errUnsafe
			case <-time.After(50 * time.Millisecond):
				continue
			}
		}
		s, err := t.inspect(ctx)
		if err != nil || s.Foreign != r.Foreign || s.Link != 0 || s.DNS || s.Routes != (digest{}) {
			return errUnsafe
		}
		if s.Guard != (table{}) {
			if !drain || !g || s.Guard != r.Armed {
				return errUnsafe
			}
			child, err := t.child(r.Guard.PID, true)
			if err != nil || child != r.Guard {
				return errUnsafe
			}
		} else if drain && g && r.Armed != (table{}) {
			return errUnsafe
		}
		// Validate the entire residual set before the first deletion. Never
		// infer ownership from a vacant baseline alone.
		next := -1
		for i, d := range s.Rules {
			if d != (digest{}) {
				if d != r.Rules[i] {
					return errUnsafe
				}
				if next < 0 {
					next = i
				}
			}
		}
		if s.Redirect != (table{}) {
			if s.Redirect != r.Redirect {
				return errUnsafe
			}
			next = len(s.Rules)
		}
		disk, err := t.load()
		if err != nil || disk == nil || *disk != r {
			return errUnsafe
		}
		if next < 0 {
			if drain {
				if r.Link != 0 {
					r.Link = 0
					r.Redirect = table{}
					r.Rules = [8]digest{}
					return t.commit(r)
				}
				return nil
			}
			if ctx.Err() != nil || t.clear() != nil {
				return errUnsafe
			}
			t.r = nil
			return nil
		}
		// Revalidate the durable image, then compare again in the backend.
		if t.remove(ctx, s, next) != nil {
			return errUnsafe
		}
		after, err := t.inspect(ctx)
		if next == len(s.Rules) {
			s.Redirect = table{}
		} else {
			s.Rules[next] = digest{}
		}
		if err != nil || after != s {
			return errUnsafe
		}
		// Do not reclaim an object recreated between two successful deletes.
		r.Rules, r.Redirect = s.Rules, s.Redirect
		if s.Rules == ([8]digest{}) && s.Redirect == (table{}) {
			r.Link = 0
		}
		if t.commit(r) != nil {
			return errUnsafe
		}
	}
}

func hash(b []byte) digest { return sha256.Sum256(b) }

// Qualified is false in every preview, including private test stands.
func Qualified() bool { return approved() != nil }
