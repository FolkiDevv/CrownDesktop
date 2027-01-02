package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"reflect"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/subscription"
)

// Only the fresh Simple schema has one authoritative, editable group
// override. In particular a copied sub_options_json can supersede it.
// Bind inheritance to the actual default without disclosing it.
func parameterPolicy(ctx context.Context, db requestReader) ([sha256.Size]byte, bool) {
	var agent string
	var ok bool
	err := db.QueryRowContext(ctx, `SELECT
 coalesce((SELECT value FROM settings WHERE key='user_agent2'),''),
 (SELECT application_id FROM pragma_application_id)=0x43524e31
 AND (SELECT user_version FROM pragma_user_version)=1
 AND (SELECT count(*) FROM sqlite_schema WHERE type='table' AND name IN ('settings','groups') AND instr(?,sql||';')>0)=2
 AND NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='trigger' AND tbl_name IN ('crown_library','crown_records'))
 AND NOT EXISTS(SELECT 1 FROM sqlite_temp_schema WHERE type='trigger')
 AND NOT EXISTS(SELECT 1 FROM settings WHERE key='sub_send_hwid' AND value NOT IN ('','0','1','false','true'))`, freshSchema).Scan(&agent, &ok)
	return sha256.Sum256([]byte(agent)), err == nil && ok && (agent == "" || requestValue(agent))
}

// Capture only display-safe values during the existing committed roster
// read. Building a page never waits for the database or a fetch.
func (w *profileWindow) parameterRoster(ctx context.Context, s subscription.State, raw []byte) {
	r := w.batch.roster
	if r == nil || r.eligibility == nil || len(r.ids) == 0 || len(raw) > subscription.DefaultMaxBytes {
		return
	}
	policy, ok := parameterPolicy(ctx, w.source.DB)
	if !ok {
		return
	}
	// Reject future/unknown record formats rather than normalizing them away.
	data, err := json.Marshal(s)
	if err != nil || !bytes.Equal(data, raw) {
		return
	}
	r.agentDefault = policy
	r.parameters = make(map[int64]parameterView)
	for _, g := range s.Groups {
		if g.Own || w.browser.disabled[g.ID] || g.IntervalHours < 0 || g.IntervalHours > maxParameterHours ||
			g.Info.IntervalHours < 0 || g.Info.IntervalHours > 24*366 || g.UserAgent != "" && !requestValue(g.UserAgent) {
			continue
		}
		r.parameters[g.ID] = parameterView{Custom: g.UserAgent != "", Hours: g.IntervalHours, Provider: g.Info.IntervalHours}
	}
}

func (src ProfileSource) writeParameters(ctx context.Context, prior profileList, offer *parameterOffer, e parameterEdit) (profileList, error) {
	fail := func() (profileList, error) { return profileList{}, catalog.ErrChanged }
	if !src.supportsSelectors() || src.DB == nil || src.library.options.AllowURL == nil || !e.valid() ||
		offer == nil || offer.roster == nil || offer.source == nil || offer.source.revision != prior.generation ||
		offer.view.Token != e.Token || offer.source.Action != "refresh" {
		return fail()
	}
	conn, err := src.DB.Conn(ctx)
	if err != nil {
		return fail()
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fail()
	}
	defer tx.Rollback()
	var revision int64
	var prefs, raw []byte
	if tx.QueryRowContext(ctx, readLibrary).Scan(&revision, &prefs, &raw) != nil ||
		revision != prior.generation || sha256.Sum256(prefs) != prior.settings || sha256.Sum256(raw) != offer.roster.records {
		return fail()
	}
	policy, ok := parameterPolicy(ctx, tx)
	if !ok || policy != offer.roster.agentDefault {
		return fail()
	}
	var s subscription.State
	if jsonv2.Unmarshal(raw, &s, jsonv2.RejectUnknownMembers(true)) != nil || !validLibrary(s) {
		return fail()
	}
	g := s.Group(offer.source.group)
	if g == nil || g.Own || !src.library.options.AllowURL(g.URL) || sourceHost(g.Host) != offer.source.Host || len(g.Records) != offer.source.Records {
		return fail()
	}
	var active bool
	if tx.QueryRowContext(ctx, "SELECT archive=0 FROM groups WHERE id=? AND url=?", g.ID, g.URL).Scan(&active) != nil || !active {
		return fail()
	}
	view, err := catalog.FromQt(ctx, tx, prefs, nil)
	if err != nil || !reflect.DeepEqual(view, prior.view) {
		return fail()
	}
	switch e.Mode {
	case "inherit":
		g.UserAgent = ""
	case "set":
		g.UserAgent = e.Agent
	}
	g.IntervalHours = e.Hours
	request, ok := effectiveRequest(ctx, tx, g, true)
	if !ok || g.UserAgent != "" && request.agent != g.UserAgent {
		return fail()
	}
	data, err := json.Marshal(s)
	if err != nil || len(data) > subscription.DefaultMaxBytes || bytes.Equal(data, raw) ||
		!changedOne(tx.ExecContext(ctx, "UPDATE crown_records SET records=? WHERE id=1 AND records=?", data, raw)) ||
		!changedOne(tx.ExecContext(ctx, "UPDATE crown_library SET revision=revision+1 WHERE id=1 AND revision=? AND prefs=?", revision, prefs)) ||
		commitRoute(ctx, tx, conn) != nil {
		return fail()
	}
	// No catalog row, selector, request timestamp or preference changed.
	prior.generation++
	prior.requestIdentities = nil
	return prior, nil
}
