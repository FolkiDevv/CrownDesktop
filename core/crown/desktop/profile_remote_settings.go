package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry/remote"
)

// Owned by the database worker until its result reaches the window.
// Only the committed preference and the skipped keys go back to the owner.
type standSettings struct {
	values     remote.Settings
	preference interfaceSettings
	records    [sha256.Size]byte
	skipped    []string
	reschedule bool
}

func (e *standSettings) skip(key string) {
	e.skipped = append(e.skipped, key+":"+remote.ResultUnavailable)
}

// A Simple stand cannot change DNS or routing. Keep the restrictions of
// the local plan, including when a change also has supported settings.
func (e *standSettings) protection(current protectionSettings) protectionSettings {
	next := current.defaults()
	v := e.values
	if v.TrafficMode != nil {
		e.skip("traffic_mode")
	}
	if v.RemoteDNS != nil {
		e.skip("remote_dns")
	}
	if v.DirectDNS != nil {
		e.skip("direct_dns")
	}
	if v.MTU != nil {
		next.MTU = uint16(*v.MTU)
	}
	if v.VPNIPv6 != nil {
		next.IPv6 = *v.VPNIPv6
	}
	return next
}

func (r *standRequest) writeSettings(ctx context.Context, src ProfileSource, before profileList) (profileList, error) {
	e, a := r.edit, r.binding
	if !src.supportsSelectors() || src.library.options.allowPlan == nil || src.library.options.AllowURL == nil ||
		!src.library.options.AllowURL(standSubscription) || a.consent.Err() != nil {
		return before, catalog.ErrUnsupported
	}
	conn, err := src.DB.Conn(ctx)
	if err != nil {
		return before, err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return before, err
	}
	defer tx.Rollback()
	var raw []byte
	var state subscription.State
	if tx.QueryRowContext(ctx, "SELECT records FROM crown_records JOIN groups g ON g.id=? AND g.url=? AND g.archive=0 WHERE crown_records.id=1", a.group, standSubscription).Scan(&raw) != nil ||
		sha256.Sum256(raw) != a.records || jsonv2.Unmarshal(raw, &state, jsonv2.RejectUnknownMembers(true)) != nil || !validLibrary(state) {
		return before, catalog.ErrChanged
	}
	g := state.Group(a.group)
	if g == nil || g.Own || g.URL != standSubscription {
		return before, catalog.ErrChanged
	}
	next, err := src.writeProtection(ctx, tx, before, e.protection(before.protection), true)
	if err != nil {
		return before, err
	}
	e.records = a.records
	if minutes := e.values.SubAutoUpdate; minutes != nil {
		if err = e.interval(ctx, tx, raw, &state, g, *minutes); err != nil {
			return before, err
		}
		if e.records != a.records {
			if next.generation == before.generation {
				if !changedOne(tx.ExecContext(ctx, "UPDATE crown_library SET revision=revision+1 WHERE id=1 AND revision=?", before.generation)) {
					return before, catalog.ErrChanged
				}
				next.generation++
			}
			next.requestIdentities = nil
		}
	}
	if a.consent.Err() != nil || commitRoute(ctx, tx, conn) != nil {
		return before, catalog.ErrChanged
	}
	return next, nil
}

// Qt's operator interval overrides the group's own value. Never silently
// round a signed minute count to a UI preset, drop the stored magnitude
// of a disabled interval, or change another provider's schedule.
func (e *standSettings) interval(ctx context.Context, tx *sql.Tx, raw []byte, state *subscription.State, g *subscription.Group, minutes int) error {
	if minutes <= 0 || minutes%60 != 0 || !validHours(minutes/60) || g.Info.IntervalHours != 0 {
		e.skip("sub_auto_update")
		return nil
	}
	for _, other := range state.Groups {
		if !other.Own && other.ID != g.ID {
			e.skip("sub_auto_update")
			return nil
		}
	}
	prev := e.preference
	var current interfaceSettings
	if tx.QueryRowContext(ctx, "SELECT language,theme,onboarded,refresh_hours FROM crown_interface WHERE id=1").Scan(&current.Language, &current.Theme, &current.Onboarded, &current.RefreshHours) != nil || current != prev || !current.valid() {
		return catalog.ErrChanged
	}
	e.preference.RefreshHours = minutes / 60
	if e.preference != prev {
		if !writeInterface(ctx, tx, prev, e.preference) {
			return catalog.ErrChanged
		}
		e.reschedule = true
	}
	if g.IntervalHours == 0 {
		return nil
	}
	// Re-encode only canonical records. Unknown data must survive any edit.
	canonical, err := json.Marshal(state)
	if err != nil || !bytes.Equal(canonical, raw) {
		return catalog.ErrChanged
	}
	g.IntervalHours = 0
	updated, err := json.Marshal(state)
	if err != nil || len(updated) > subscription.DefaultMaxBytes ||
		!changedOne(tx.ExecContext(ctx, "UPDATE crown_records SET records=? WHERE id=1 AND records=?", updated, raw)) {
		return catalog.ErrChanged
	}
	e.reschedule = true
	e.records = sha256.Sum256(updated)
	return nil
}
