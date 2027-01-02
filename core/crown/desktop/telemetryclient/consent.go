package telemetryclient

import (
	"context"
	"errors"
	"io/fs"
	"slices"

	desktop "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
)

// The core can queue and deliver a new farewell inside SetDevice. Until
// a subsequent export has been saved, restoring the old enabled blob and
// repeating SetDevice could mint a different event ID. This private file
// records the dispatch boundary, never a claim of delivery.
const (
	consentFile = "consent.intent"
	active      = "v1 active"
	revoking    = "v1 revoking"
	inactive    = "v1 inactive"
)

// Accessed serially by the first registration, then by the client loop
// after ready. The background long poll never clears a pending intent.
type consentJournal struct {
	files  desktop.Files
	hashes []string
	phase  string
}

func (j *consentJournal) open() error {
	raw, err := j.files.Load(consentFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	state, stateErr := j.files.Load(desktop.StateFile)
	if err != nil && errors.Is(stateErr, fs.ErrNotExist) {
		return nil // New, empty private stand.
	}
	// Missing, unreadable or legacy evidence cannot establish whether a
	// previous process dispatched the removal. Preserve both files as-is.
	if err != nil || stateErr != nil || len(state) == 0 {
		return errBlocked
	}
	switch string(raw) {
	case active, inactive:
		j.phase = string(raw)
		return nil
	default:
		return errBlocked
	}
}

func (j *consentJournal) write(phase string) error {
	if j.phase == phase {
		return nil
	}
	if err := j.files.Save(consentFile, []byte(phase)); err != nil {
		return err
	}
	j.phase = phase
	return nil
}

func (j *consentJournal) before(ctx context.Context, subs []telemetry.Subscription) error {
	if ctx.Err() != nil || j.phase == revoking {
		return errBlocked
	}
	if slices.ContainsFunc(subs, func(s telemetry.Subscription) bool { return telemetry.IsOwn(s.URL, j.hashes) }) {
		return j.write(active)
	}
	if j.phase != active {
		return j.write(inactive)
	}
	if err := j.write(revoking); err != nil {
		return err
	}
	if ctx.Err() != nil {
		// Still before the call. Once dispatched even a lost reply must
		// leave the fence in place.
		_ = j.write(active)
		return ctx.Err()
	}
	return nil
}

func (j *consentJournal) saved(mode string) error {
	if j.phase != revoking {
		return nil
	}
	if mode != "off" && mode != "farewell" {
		return errBlocked
	}
	return j.write(inactive)
}
