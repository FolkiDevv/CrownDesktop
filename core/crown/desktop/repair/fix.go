package repair

import (
	"context"
	"errors"

	shared "ThroneCore/crown/repair"
)

// Fix is one reversible automatic fix (S/repair/RepairFixes.kt RepairFix): a change that may help, checked again, and
// put back when the check still fails or the user stops «Починка». The value to put back is read when the fix is made,
// before Apply, so Restore works even after an Apply that did not finish.
type Fix interface {
	Kind() shared.Fix
	// Change is the setting the fix changes with its values before and after (the report and the journal file); nil
	// when it changes no setting.
	Change() *shared.FixChange
	// Apply makes the change and lets the running connection take it up.
	Apply(ctx context.Context) error
	// Restore puts the value read before Apply back; quick, never waiting.
	Restore() error
	// StillApplied is the compare of compare-and-set: whether the value this fix wrote is still in place. An error is
	// no answer, and nothing is written then.
	StillApplied() (bool, error)
	// Reversible: Restore reverses the fix's effect (false for provider content).
	Reversible() bool
}

// SettingFix changes one client setting from the value it has now to After (direct DNS, remote DNS, the MTU, the
// server, the local port).
type SettingFix struct {
	kind     shared.Fix
	settings Settings
	key      string
	before   string
	after    string
	// TakeUp lets the running connection take the value up (a restart); nil: nothing to do.
	TakeUp func(ctx context.Context) error
}

// ErrNoChange: the setting holds the value already; there is no fix to make.
var ErrNoChange = errors.New("repair: setting holds the value already")

// NewSettingFix reads key now; ErrNoChange when it is after already, ErrUnknownSetting (or the read error) when it
// cannot be read: a fix whose old value is unknown could not be put back, so it is not made.
func NewSettingFix(kind shared.Fix, settings Settings, key, after string) (*SettingFix, error) {
	before, err := settings.Read(key)
	if err != nil {
		return nil, err
	}
	if before == after {
		return nil, ErrNoChange
	}
	return &SettingFix{kind: kind, settings: settings, key: key, before: before, after: after}, nil
}

func (f *SettingFix) Kind() shared.Fix { return f.kind }

func (f *SettingFix) Change() *shared.FixChange {
	return &shared.FixChange{Setting: f.key, Before: f.before, After: f.after}
}

func (f *SettingFix) Apply(ctx context.Context) error {
	if err := f.settings.Write(f.key, f.after); err != nil {
		return err
	}
	if f.TakeUp != nil {
		return f.TakeUp(ctx)
	}
	return nil
}

func (f *SettingFix) Restore() error { return f.settings.Write(f.key, f.before) }

func (f *SettingFix) StillApplied() (bool, error) {
	now, err := f.settings.Read(f.key)
	if err != nil {
		return false, err
	}
	return now == f.after, nil
}

func (f *SettingFix) Reversible() bool { return true }

// record writes fix to the journal before it is applied; persisted when it changes a setting and is reversible.
func recordFix(j *Journal, step shared.Step, fix Fix) (*Entry, error) {
	opts := RecordOptions{StillOurs: fix.StillApplied, Irreversible: !fix.Reversible()}
	if c := fix.Change(); c != nil && fix.Reversible() {
		opts.Persist = &Persist{Setting: c.Setting, Before: c.Before, After: c.After}
	}
	return j.Record(step, fix.Kind(), opts, fix.Restore)
}
