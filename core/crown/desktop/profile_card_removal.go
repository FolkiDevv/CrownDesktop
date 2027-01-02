package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/storage"
	"ThroneCore/crown/subscription"
)

// Only the owner holds the one deleted record. Never send it in a snapshot,
// journal an undo operation, or retain an entire prior subscription state.
type cardRemoval struct {
	token                      string
	expires                    time.Time
	expiry                     <-chan time.Time
	session, generation, group int64
	records                    [sha256.Size]byte
	position                   int
	record                     subscription.Record
	alias                      string
	chosen, groupSelected      bool
}

var (
	errRemovalDependency = errors.New("desktop: cannot establish independent personal profile ownership")
	errRemovalStartup    = errors.New("desktop: startup uses the selected profile")
	errRemovalExpired    = errors.New("desktop: personal profile undo expired")
)

func (r cardRemoval) current(generation, session int64) bool {
	return r.token != "" && r.generation == generation && r.session == session && time.Now().Before(r.expires)
}

func (w *profileWindow) removalExpiry() <-chan time.Time { return w.cards.removal.expiry }

func (w *profileWindow) invalidateRemoval() {
	if !w.state.Visible || !w.cards.removal.current(w.list.generation, w.cards.session) {
		w.cards.removal = cardRemoval{}
	}
}

func (w *profileWindow) removalView(v *cardView) {
	if !v.Edit || !w.source.supportsSelectors() || w.list.generation <= 0 || !w.state.Visible ||
		w.lockedRows() || w.choiceDone != nil || w.routeJob != nil || w.startupDone != nil || w.startupPending ||
		w.browser.open || w.browser.running != 0 || w.browser.unavailable || w.state.Error == "restore_required" {
		return
	}
	switch w.state.Phase {
	case "ready", "empty", "failed":
	default:
		return
	}
	v.Remove = w.cards.builtinOwn > 0 && len(w.list.view.Servers.Own) > 0
	if r := w.cards.removal; r.current(w.list.generation, w.cards.session) {
		v.Undo = r.token
	}
}

func (w *profileWindow) removeCard(ctx context.Context, c cardChange) {
	v := w.cardView()
	if ctx.Err() != nil || v == nil || !v.Edit || c.Revision != v.Revision || c.ID == "" || c.Name != "" {
		return
	}
	var undo cardRemoval
	switch c.Action {
	case "remove":
		if !v.Remove || !w.personalCard(c.ID) ||
			!v.RemoveSelected && w.list.view.Selection.Stored == routing.ServerChoice(w.list.ids[c.ID]) {
			return
		}
	case "undo":
		if v.Undo != c.ID || w.cards.removal.chosen && w.startupState.Connect {
			return
		}
		undo = w.cards.removal
		// Transfer the one-use offer to the serialized worker. A stale
		// database must not leave the renderer offering another attempt.
		w.cards.removal = cardRemoval{}
	default:
		return
	}
	op, cancel := context.WithCancel(ctx)
	done := make(chan choiceResult, 1)
	w.choiceDone, w.cancelChoice = done, cancel
	src, prior, session := w.source, w.list, w.cards.session
	var roster *refreshRoster
	if p := w.peer; p != nil && p.active && p.ctx.Err() == nil && p.revision == prior.generation {
		roster = w.batch.roster
	}
	go func() {
		next, offer, err := src.changePersonal(op, prior, session, c, undo, roster)
		if err != nil {
			done <- choiceResult{err: err}
			return
		}
		done <- choiceResult{list: next, removal: &offer, sourcesChanged: true}
	}()
}

// Deletion and Undo use one transaction each. A new copy on Undo gets a
// new ID, as in ServersPage::deleteServer. An old card can never target it.
func (src ProfileSource) changePersonal(ctx context.Context, prior profileList, session int64, c cardChange, undo cardRemoval, roster *refreshRoster) (profileList, cardRemoval, error) {
	fail := func(e error) (profileList, cardRemoval, error) { return profileList{}, cardRemoval{}, e }
	if !src.supportsSelectors() || src.DB == nil || prior.generation <= 0 || c.Revision != strconv.FormatInt(prior.generation+session, 10) ||
		c.ID == "" || c.Name != "" || (c.Action != "remove" && c.Action != "undo") {
		return fail(catalog.ErrChanged)
	}
	restore := c.Action == "undo"
	if restore && (c.ID != undo.token || !undo.current(prior.generation, session)) {
		return fail(errRemovalExpired)
	}
	tx, err := src.DB.BeginTx(ctx, nil)
	if err != nil {
		return fail(errProfileData)
	}
	defer tx.Rollback()
	var rev int64
	var prefs, raw []byte
	if tx.QueryRowContext(ctx, readLibrary).Scan(&rev, &prefs, &raw) != nil ||
		rev != prior.generation || sha256.Sum256(prefs) != prior.settings || restore && sha256.Sum256(raw) != undo.records {
		return fail(catalog.ErrChanged)
	}
	var state subscription.State
	if len(raw) > subscription.DefaultMaxBytes || jsonv2.Unmarshal(raw, &state, jsonv2.RejectUnknownMembers(true)) != nil ||
		!validLibrary(state) || state.NextID >= 1<<31 || !independentLibrary(ctx, tx, &state, prefs) {
		return fail(errRemovalDependency)
	}
	g := state.OwnGroup()
	if g == nil || g.Host != "" || g.Name != subscription.OwnGroupName || restore && g.ID != undo.group {
		return fail(errRemovalDependency)
	}
	// Detect changes to the projected rows and aliases even if the private
	// revision was not advanced with them.
	before, err := catalog.FromQt(ctx, tx, prefs, nil)
	if err != nil || !reflect.DeepEqual(before, prior.view) ||
		before.Selection.Stored.Server >= state.NextID || before.Selection.Stored.Group >= state.NextID {
		return fail(catalog.ErrChanged)
	}
	current, err := src.rows(ctx, tx, before)
	if err != nil || !slices.Equal(current.rows, prior.rows) || !reflect.DeepEqual(current.groups, prior.groups) {
		return fail(catalog.ErrChanged)
	}
	choice := before.Selection.Stored
	nextChoice := choice
	var offer cardRemoval
	if restore {
		if undo.position < 0 || undo.position > len(g.Records) || undo.chosen && choice != routing.AutoChoice() ||
			undo.groupSelected && g.Selected != 0 {
			return fail(catalog.ErrChanged)
		}
		record := undo.record
		record.ID = state.NextID
		state.NextID++
		if !restorePersonalRow(ctx, tx, g.ID, record, undo.alias) {
			return fail(errProfileData)
		}
		g.Records = slices.Insert(g.Records, undo.position, record)
		if undo.groupSelected {
			g.Selected = record.ID
		}
		if undo.chosen {
			nextChoice = routing.ServerChoice(record.ID)
		}
	} else {
		id := prior.ids[c.ID]
		pos := slices.IndexFunc(g.Records, func(r subscription.Record) bool { return r.ID == id })
		s, ok := before.Servers.Find(id)
		if !ok || id <= 0 || pos < 0 || s.Group != g.ID || c.ID != personalHandle(id) {
			return fail(errRemovalDependency)
		}
		offer = cardRemoval{generation: rev + 1, session: session, group: g.ID, position: pos, record: g.Records[pos],
			chosen: choice == routing.ServerChoice(id), groupSelected: g.Selected == id}
		offer.alias, err = deletePersonalRow(ctx, tx, g.ID, offer.record)
		if err != nil {
			return fail(err)
		}
		g.Records = slices.Delete(g.Records, pos, pos+1)
		if offer.groupSelected {
			g.Selected = 0
		}
		if offer.chosen {
			nextChoice = routing.AutoChoice()
		}
	}

	nextPrefs := prefs
	if nextChoice != choice {
		if !startupDisconnected(ctx, tx) {
			return fail(errRemovalStartup)
		}
		delta, _ := json.Marshal(map[string]string{"server_choice": nextChoice.Encode()})
		nextPrefs, err = storage.MergeCrownJSON(prefs, delta)
		if err != nil {
			return fail(errProfileData)
		}
	}
	order := make([]int64, len(g.Records))
	for i := range g.Records {
		order[i] = g.Records[i].ID
	}
	ids, _ := json.Marshal(order)
	data, err := json.Marshal(state)
	if err != nil || len(data) > subscription.DefaultMaxBytes || !validLibrary(state) ||
		!changedOne(tx.ExecContext(ctx, "UPDATE groups SET profiles_json=? WHERE id=? AND url='' AND archive=0", string(ids), g.ID)) ||
		!changedOne(tx.ExecContext(ctx, "UPDATE crown_records SET records=? WHERE id=1 AND records=?", data, raw)) ||
		updateLibrarySettings(ctx, tx, rev, prefs, nextPrefs) != nil {
		return fail(errProfileData)
	}
	view, err := catalog.FromQt(ctx, tx, nextPrefs, nil)
	if err != nil || view.Selection.Stored != nextChoice || restore && undo.chosen && view.Selection.Lost != "" {
		return fail(catalog.ErrChanged)
	}
	next, err := src.rows(ctx, tx, view)
	if err != nil || len(next.rows) > profileMaxRows {
		return fail(errProfileData)
	}
	next.generation, next.settings = rev+1, sha256.Sum256(nextPrefs)
	next.system, next.protection, err = src.protectionMethod(nextPrefs)
	if err != nil || next.system != prior.system || next.protection != prior.protection {
		return fail(errProfileData)
	}
	if next.label != "" {
		req, err := src.listener(ctx, tx, nextPrefs, view)
		if err != nil {
			return fail(errProfileData)
		}
		next.port = req.Listener.Port
	}
	if restore && !undo.current(rev, session) {
		return fail(errRemovalExpired)
	}
	if !restore {
		var nonce [8]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return fail(errProfileData)
		}
		offer.token, offer.records = hex.EncodeToString(nonce[:]), sha256.Sum256(data)
	}
	if ctx.Err() != nil || tx.Commit() != nil {
		return fail(errProfileData)
	}
	// Only the personal group changed in this transaction. Carry request
	// evidence from the exact previous roster. scheduleRefresh still needs
	// an independent decision for every provider at the new revision.
	if roster != nil && ctx.Err() == nil && sha256.Sum256(raw) == roster.records {
		next.requestIdentities = committedRequests(prior, state, subscription.Report{}, acceptedRequestIdentity{})
	}
	if !restore {
		offer.expires = time.Now().Add(10 * time.Second)
		offer.expiry = time.After(time.Until(offer.expires))
	}
	return next, offer, nil
}
