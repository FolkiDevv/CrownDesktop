package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/storage"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry"
)

// LibraryOptions applies to a single Go-owned desktop copy. The data owner
// supplies the network policy. A renderer cannot select proxy or redirect
// policy, choose a path, override identity headers or disable the guard.
type LibraryOptions struct {
	Fetcher  subscription.Fetcher
	AllowURL func(string) bool
	Probe    ProfileProbe
	// A zero interval disables automatic refresh. An explicit provider or
	// group interval still takes precedence over a positive default.
	RefreshInterval time.Duration
	allowPlan       func(context.Context, []byte) bool
	check           profileCheck
	// Only the private package can supply this authority. Never derive it
	// from the profile, renderer, environment or a stand connection.
	peer    *telemetryPeerPolicy
	upgrade *QtReturn
	system  *systemDevicePolicy
}

type profileLibrary struct {
	firstWelcome bool
	options      LibraryOptions
	// In-package lab harness only. All shipped constructors leave this nil.
	telemetryStand func(context.Context) (*telemetryStandBinding, error)
	// Separate grant for a verified private peer that checks signed changes.
	// An ordinary stand or UI action cannot enable this capability.
	standChangeKey *telemetry.Key
	// Nonzero only in the private crash fixture. Change on withdrawal
	// even across restarts. Never derived from the renderer or roster.
	standCrashEpoch uint64
	// No public, renderer or environment configuration. Shipped owners have
	// neither an attested offline peer nor an effective request identity.
	peer *telemetryPeerPolicy
	// Explicitly authorized subscription settings for this exact input revision,
	// group and URL. No default. This is independent of telemetry consent.
	identity func(revision, group int64, rawURL string) http.Header
}

const readLibrarySettings = "SELECT revision,prefs FROM crown_library WHERE id=1"
const readLibrary = "SELECT revision,prefs,records FROM crown_library JOIN crown_records USING(id) WHERE id=1"

var errSubscription = errors.New("desktop: cannot apply the subscription")

// NewLibrarySource attaches subscription storage to a validated, writable,
// private Go copy of a profile database. Never pass the installed Qt database.
// The caller owns db and must serialize access through RunProfileWindow.
// Existing Qt groups remain intact and cannot be adopted by a pasted URL.
// Initial preferences are used only on first attachment. Updates, opaque raw
// entries and the explicit choice share a single SQLite commit.
func NewLibrarySource(ctx context.Context, db *sql.DB, initial []byte, options LibraryOptions) (ProfileSource, error) {
	var zero ProfileSource
	if db == nil || options.Probe == nil || options.AllowURL == nil || options.RefreshInterval < 0 {
		return zero, errProfileData
	}
	peer, err := options.libraryPeer(ctx)
	if err != nil {
		return zero, err
	}
	options.peer, options.upgrade, options.system = nil, nil, nil
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return zero, errProfileData
	}
	defer tx.Rollback()
	// SQLite stores large values on overflow pages. Keep the settings row
	// small so a selection never rewrites all subscriptions in the journal.
	_, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS crown_library (
 id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL CHECK(revision>0),
 prefs BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS crown_records (
 id INTEGER PRIMARY KEY CHECK(id=1) REFERENCES crown_library(id), records BLOB NOT NULL)`)
	if err != nil {
		return zero, errProfileData
	}
	var rev int64
	var prefs, raw []byte
	err = tx.QueryRowContext(ctx, readLibrary).Scan(&rev, &prefs, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		var maxID int64
		if tx.QueryRowContext(ctx, `SELECT max(coalesce((SELECT max(id) FROM groups),0),
        coalesce((SELECT max(id) FROM profiles),0))`).Scan(&maxID) != nil || maxID >= 1<<31-1 {
			return zero, errProfileData
		}
		v, e := catalog.FromQt(ctx, tx, initial, nil)
		if e != nil {
			return zero, errProfileData
		}
		// Never allocate an orphaned choice to a new subscription.
		maxID = max(maxID, v.Selection.Stored.Server, v.Selection.Stored.Group, v.State.Registry.Group)
		state := subscription.State{Version: subscription.StateVersion, NextID: maxID + 1}
		raw, err = json.Marshal(state)
		if err != nil || len(initial) == 0 {
			return zero, errProfileData
		}
		if !changedOne(tx.ExecContext(ctx, "INSERT INTO crown_library VALUES(1,1,?)", initial)) ||
			!changedOne(tx.ExecContext(ctx, "INSERT INTO crown_records VALUES(1,?)", raw)) {
			return zero, errProfileData
		}
		// Detached Qt copies skip openClient. Only seed the interface here
		// when the copy carries a language setting.
		var hasLanguage bool
		if tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM settings WHERE key='language')").Scan(&hasLanguage) != nil ||
			hasLanguage && ensureInterfaceSettings(ctx, tx) != nil {
			return zero, errProfileData
		}
	} else if err == nil {
		if _, e := catalog.FromQt(ctx, tx, prefs, nil); e != nil {
			return zero, errProfileData
		}
	}
	var state subscription.State
	if err != nil || jsonv2.Unmarshal(raw, &state) != nil || !validLibrary(state) || tx.Commit() != nil {
		return zero, errProfileData
	}
	return ProfileSource{DB: db, Probe: options.Probe, library: &profileLibrary{options: options, peer: peer}}, nil
}

func validLibrary(state subscription.State) bool {
	if state.Version != subscription.StateVersion || state.NextID < 1 || state.NextID > 1<<31 {
		return false
	}
	ids := make(map[int64]bool)
	claim := func(id int64) bool {
		if id <= 0 || id >= state.NextID || ids[id] {
			return false
		}
		ids[id] = true
		return true
	}
	n := 0
	own := false
	seen := map[string]bool{}
	for _, g := range state.Groups {
		if !claim(g.ID) {
			return false
		}
		if g.Own {
			if own || g.URL != "" {
				return false
			}
			own = true
		} else {
			host, err := subscription.Preview(g.URL)
			key := subscription.Normalize(g.URL)
			if err != nil || host != g.Host || seen[key] {
				return false
			}
			seen[key] = true
		}
		for _, r := range g.Records {
			if !claim(r.ID) {
				return false
			}
		}
		n += len(g.Records)
	}
	return n <= profileMaxRows
}

func changedOne(r sql.Result, err error) bool {
	if err != nil {
		return false
	}
	n, e := r.RowsAffected()
	return e == nil && n == 1
}

func updateLibrarySettings(ctx context.Context, tx *sql.Tx, rev int64, before, next []byte) error {
	if !changedOne(tx.ExecContext(ctx, "UPDATE crown_library SET revision=revision+1,prefs=? WHERE id=1 AND revision=? AND prefs=?", next, rev, before)) {
		return catalog.ErrChanged
	}
	return nil
}

func (src ProfileSource) canSave() bool { return src.Replace != nil || src.library != nil }

// Do not contact a copied provider with the default headers and route of
// a new group. A copied URL may have a different identity or proxy policy.
func unusedLibraryURL(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, raw string) bool {
	rows, err := db.QueryContext(ctx, "SELECT url FROM groups WHERE url IS NOT NULL AND url<>''")
	if err != nil {
		return false
	}
	defer rows.Close()
	key := subscription.Normalize(raw)
	for rows.Next() {
		var existing string
		if rows.Scan(&existing) != nil || subscription.Normalize(existing) == key {
			return false
		}
	}
	return rows.Err() == nil
}

// Only fixed labels may leave the owner. A panel can report a device
// limit in the very same 403 response as a generic refusal.
func addFailureReason(report subscription.Report) string {
	switch {
	case report.Notice == subscription.NoticeDeviceLimit:
		return "limit"
	case report.Failure == subscription.FailStatus && report.Status == http.StatusForbidden:
		return "forbidden"
	case report.Failure == subscription.FailTimeout:
		return "timeout"
	case report.Failure == subscription.FailIncomplete:
		return "incomplete"
	}
	return ""
}

// Fetch and reconcile outside the database transaction. All intermediary
// updates stay in memory, including the empty group created by Add.
func (src ProfileSource) importProfiles(ctx context.Context, previous profileList, plan subscription.Plan, due int64) (profileList, string, error) {
	return src.importBound(ctx, previous, plan, due, nil, nil)
}

func (src ProfileSource) importBound(ctx context.Context, previous profileList, plan subscription.Plan, due int64, guard *batchGuard, run *requestRun) (profileList, string, error) {
	fail := func() (profileList, string, error) { return profileList{}, "", errSubscription }
	if src.library == nil {
		return fail()
	}
	var rev int64
	var prefs, raw []byte
	if src.DB.QueryRowContext(ctx, readLibrary).Scan(&rev, &prefs, &raw) != nil || rev != previous.generation || sha256.Sum256(prefs) != previous.settings {
		return fail()
	}
	var state subscription.State
	if jsonv2.Unmarshal(raw, &state) != nil || !validLibrary(state) {
		return fail()
	}
	var refresh *standRefresh
	if run != nil && (run.origin == remoteRefresh || run.refresh != nil) {
		refresh = run.refresh
		if run.origin != remoteRefresh || guard != nil || refresh == nil || !refresh.permits(ctx, src, due, state.Group(due)) {
			return fail()
		}
	}
	if guard == nil && run != nil && run.origin != 0 && src.supportsSelectors() {
		// An owner refresh must refer to the displayed or scheduled roster.
		// A first approved import may precede the initial roster read.
		if run.roster == nil && due > 0 || run.roster != nil && run.roster.records != sha256.Sum256(raw) {
			return fail()
		}
	}
	if guard != nil && (due <= 0 || guard.records != sha256.Sum256(raw)) {
		return fail()
	}
	store := new(subscription.MemoryStore)
	if store.Save(ctx, state) != nil {
		return fail()
	}
	options := src.library.options
	fetcher := options.Fetcher
	var commentHours int
	var commentInfo *subscription.Info
	if src.supportsSelectors() {
		// Scope the effective agent to this subscription's host. Do not
		// change the shared fetcher or its redirect and identity policies.
		fetcher.RestrictUserAgent = true
		fetcher.OnIntervalComment = func(hours int) { commentHours = hours }
		fetcher.OnUserInfoComment = func(info subscription.Info) { commentInfo = &info }
	}
	var binding acceptedRequestIdentity
	var settings requestSettings
	var strippedHost string
	var originalAgent string
	var resolved bool
	redirect := fetcher.AllowRedirect
	fetcher.AllowRedirect = func(from, to *url.URL) bool {
		// The fetcher strips identity for the rest of the chain. The owner
		// also rejects a return to the host that received that identity.
		if strippedHost != "" && strings.EqualFold(strippedHost, to.Hostname()) {
			return false
		}
		// A bound request must keep the same scheme and authority on this host.
		if binding.source != nil && strings.EqualFold(from.Hostname(), to.Hostname()) &&
			(!strings.EqualFold(from.Host, to.Host) || from.Scheme != to.Scheme) {
			return false
		}
		if binding.request.HWID != "" && !strings.EqualFold(from.Hostname(), to.Hostname()) {
			strippedHost = from.Hostname()
			binding = acceptedRequestIdentity{}
		}
		return options.AllowURL(to.String()) && (redirect == nil || redirect(from, to))
	}
	if refresh != nil {
		fetcher = refresh.fetcher(ctx, fetcher)
	}
	u := subscription.Updater{Store: store, Fetcher: &fetcher}
	var id int64
	var err error
	var report subscription.Report
	switch {
	case due != 0:
		id = due
	case plan.Kind == subscription.PlanServers:
		id, _, err = u.AddServers(ctx, plan)
		report.Applied = err == nil
	case plan.Kind == subscription.PlanSubscription:
		id, err = u.Add(ctx, plan)
	default:
		return fail()
	}
	if err != nil {
		return fail()
	}
	if plan.Kind == subscription.PlanSubscription && state.Group(id) == nil && !unusedLibraryURL(ctx, src.DB, plan.URL) {
		return fail()
	}
	if due != 0 || plan.Kind == subscription.PlanSubscription {
		pending, e := store.Load(ctx)
		if e != nil {
			return fail()
		}
		g := pending.Group(id)
		if g == nil || g.Own || !options.AllowURL(g.URL) {
			return fail()
		}
		if state.Group(id) != nil {
			// A repeated paste and an overdue timer must both respect a
			// disabled source before the first network request.
			var active bool
			if src.DB.QueryRowContext(ctx, "SELECT archive=0 FROM groups WHERE id=? AND url=?", id, g.URL).Scan(&active) != nil || !active {
				return fail()
			}
		}
		if src.supportsSelectors() {
			originalAgent = g.UserAgent
			settings, resolved = effectiveRequest(ctx, src.DB, g, state.Group(id) != nil)
			if !resolved {
				return fail()
			}
			// Give the updater the effective agent for this fetch only. Preserve
			// the original per-group value when persisting the result.
			if settings.agent != g.UserAgent {
				g.UserAgent = settings.agent
				if store.Save(ctx, pending) != nil {
					return fail()
				}
			}
		}
		if resolved && options.allowPlan == nil && src.library.telemetryStand == nil && src.library.hasIdentity() && settings.allows(*g) {
			u.Identity = func(current subscription.Group) http.Header {
				if ctx.Err() != nil || current.ID != id || current.URL != g.URL {
					return nil
				}
				return src.library.requestHeaders(rev, current, settings, &binding)
			}
		}
		if refresh != nil && (!resolved || g.URL != standSubscription || !refresh.preflight(ctx, src, &previous, state.Group(id), settings)) {
			return fail()
		}
		report, err = u.Update(ctx, id)
		// Recheck the device after the response, before taking a SQLite write lock.
		if err != nil || (binding.source != nil && binding.source.checkFile != nil && !binding.source.checkFile()) {
			return fail()
		}
		if refresh != nil {
			refresh.request.event.observe(report)
		}
	}
	old := state.Group(id)
	if old == nil && !report.Applied {
		// Only a failed provider request for a new group. Local refusals,
		// cancellations and successful responses with no entries are distinct.
		if run != nil && run.origin == confirmedImport && src.supportsSelectors() {
			switch report.Notice {
			case subscription.NoticeDeviceBlocked, subscription.NoticeDeviceRequired:
				// Bind the refusal to the unchanged roster. There is no
				// committed source to carry it after a first import.
				run.addition = &importAddition{revision: rev, records: sha256.Sum256(raw), failed: true}
				return profileList{}, report.Notice, errSubscription
			}
			switch report.Failure {
			case subscription.FailNetwork, subscription.FailTimeout, subscription.FailStatus, subscription.FailTooLarge,
				subscription.FailIncomplete, subscription.FailRedirect, subscription.FailWebPage:
				run.addition = &importAddition{
					revision: rev, records: sha256.Sum256(raw), failed: true, reason: addFailureReason(report),
				}
			}
		}
		return fail()
	}
	next, err := store.Load(ctx)
	if err != nil || !validLibrary(next) || ctx.Err() != nil {
		return fail()
	}
	group := next.Group(id)
	if group == nil {
		return fail()
	}
	if resolved {
		group.UserAgent = originalAgent
		// Rejected answers can still update HTTP metadata. A body comment
		// belongs only to a successful replacement with usable records.
		if report.Applied && report.Notice == "" {
			if group.Info.IntervalHours == 0 {
				group.Info.IntervalHours = commentHours
			}
			if commentInfo != nil && !group.Info.HasQuota && group.Info.Expire == 0 {
				group.Info.Upload, group.Info.Download = commentInfo.Upload, commentInfo.Download
				group.Info.Total, group.Info.HasQuota = commentInfo.Total, commentInfo.HasQuota
				group.Info.Expire = commentInfo.Expire
			}
		}
	}
	data, err := json.Marshal(next)
	if err != nil || len(data) > subscription.DefaultMaxBytes {
		return fail()
	}
	tx, err := src.DB.BeginTx(ctx, nil)
	if err != nil {
		return fail()
	}
	defer tx.Rollback()
	if refresh != nil && !refresh.verify(ctx, src, tx, &previous) {
		return fail()
	}
	if resolved {
		applied, ok := effectiveRequest(ctx, tx, group, old != nil)
		if !ok || applied != settings {
			return fail()
		}
	}
	// A rejected response can still advance TriedAt. Bind that write to
	// the same active provider as a successful replacement.
	if (resolved || guard != nil) && old != nil {
		var active bool
		if tx.QueryRowContext(ctx, "SELECT archive=0 FROM groups WHERE id=? AND url=?", id, old.URL).Scan(&active) != nil || !active {
			return fail()
		}
	}
	if guard != nil {
		guard.records = sha256.Sum256(data)
	}
	if !changedOne(tx.ExecContext(ctx, `UPDATE crown_library SET revision=revision+1
 WHERE id=1 AND revision=? AND prefs=?`, rev, prefs)) ||
		!changedOne(tx.ExecContext(ctx, "UPDATE crown_records SET records=? WHERE id=1 AND records=?", data, raw)) {
		return fail()
	}
	if report.Applied {
		first, e := projectSubscription(ctx, tx, old, group)
		if e != nil {
			return fail()
		}
		// Qt's Add Servers leaves the initial Auto choice intact, even for
		// one personal server. An empty display alone can also mean that
		// previous sources were disabled or removed.
		keepAuto := src.supportsSelectors() && rev == 1 && state.NextID == 1 &&
			due == 0 && plan.Kind == subscription.PlanServers && group.Own
		if !keepAuto && first != 0 && len(previous.rows) == 0 && previous.view.Selection.Stored.Kind == routing.ChoiceAuto {
			update, _ := json.Marshal(map[string]string{"server_choice": routing.ServerChoice(first).Encode()})
			prefs, err = storage.MergeCrownJSON(prefs, update)
			if err != nil || !changedOne(tx.ExecContext(ctx, "UPDATE crown_library SET prefs=? WHERE id=1", prefs)) {
				return fail()
			}
		}
	}
	list := previous
	if report.Applied {
		v, e := catalog.FromQt(ctx, tx, prefs, nil)
		if e != nil {
			return fail()
		}
		list, err = src.rows(ctx, tx, v)
		if err != nil || len(list.rows) > profileMaxRows {
			return fail()
		}
		if src.systemDir != "" {
			list.system, list.protection, err = src.protectionMethod(prefs)
			if err != nil {
				return fail()
			}
		}
		list.settings = sha256.Sum256(prefs)
		if list.label != "" {
			r, e := src.listener(ctx, tx, prefs, v)
			if e != nil {
				return fail()
			}
			list.port = r.Listener.Port
		}
	}
	list.generation = rev + 1
	if ctx.Err() != nil || refresh != nil && !refresh.current() ||
		(binding.source != nil && !binding.stillAllowed(src.library, rev)) || tx.Commit() != nil {
		return fail()
	}
	if refresh != nil {
		refresh.records = sha256.Sum256(data)
	}
	if run != nil && guard == nil && due == 0 && report.Applied && report.Notice == "" && ctx.Err() == nil {
		switch {
		case run.origin == confirmedImport && plan.Kind == subscription.PlanSubscription && old == nil && !group.Own:
			run.addition = &importAddition{revision: list.generation, group: id}
		case plan.Kind == subscription.PlanServers && group.Own:
			n := len(group.Records)
			if old != nil {
				n -= len(old.Records)
			}
			if n > 0 {
				run.addition = &importAddition{revision: list.generation, group: id, personal: n, records: sha256.Sum256(data)}
			}
		}
	}
	if run != nil && guard == nil && old != nil && !group.Own && report.Notice != "" && ctx.Err() == nil {
		run.problem = &refreshProblem{
			revision: list.generation, group: id, records: sha256.Sum256(data), failure: report.Failure,
		}
	}
	binding.settings = settings.fingerprint()
	if run != nil && run.origin != 0 && report.Applied && report.Notice == "" && ctx.Err() == nil {
		run.result = &committedFetch{
			origin: run.origin, group: id, revision: list.generation,
			records: sha256.Sum256(data), settings: binding.settings,
		}
	}
	list.requestIdentities = nil
	if src.library.peer != nil && src.library.hasIdentity() && ctx.Err() == nil {
		list.requestIdentities = committedRequests(previous, next, report, binding)
	}
	return list, report.Notice, nil
}

// Only rows previously created for this group may change. Preserve unrelated
// Qt columns on retained IDs. Never clobber an existing row on ID collision.
func projectSubscription(ctx context.Context, tx *sql.Tx, old, g *subscription.Group) (int64, error) {
	ids := make([]int64, len(g.Records))
	for i, r := range g.Records {
		ids[i] = r.ID
	}
	order, _ := json.Marshal(ids)
	prior := map[int64]bool{}
	if old == nil {
		if !g.Own && !unusedLibraryURL(ctx, tx, g.URL) {
			return 0, errSubscription
		}
		if !changedOne(tx.ExecContext(ctx, "INSERT INTO groups(id,name,url,profiles_json) VALUES(?,?,?,?)", g.ID, g.Name, g.URL, string(order))) ||
			!changedOne(tx.ExecContext(ctx, "INSERT INTO groups_order VALUES(?,(SELECT coalesce(max(display_order),-1)+1 FROM groups_order))", g.ID)) {
			return 0, errSubscription
		}
	} else {
		var raw []byte
		var prev []int64
		if tx.QueryRowContext(ctx, "SELECT profiles_json FROM groups WHERE id=? AND url=? AND archive=0", g.ID, old.URL).Scan(&raw) != nil || jsonv2.Unmarshal(raw, &prev) != nil || len(prev) != len(old.Records) {
			return 0, errSubscription
		}
		for i, r := range old.Records {
			if prev[i] != r.ID {
				return 0, errSubscription
			}
			prior[r.ID] = true
		}
		if !changedOne(tx.ExecContext(ctx, "UPDATE groups SET profiles_json=?,name=? WHERE id=?", string(order), g.Name, g.ID)) {
			return 0, errSubscription
		}
	}
	// Keep each batch below SQLite's conservative 999-parameter limit.
	// A partial batch or an ID collision rejects the entire transaction.
	const batchSize = 96
	var inserts, updates []any
	flush := func(args *[]any, update bool) bool {
		n := len(*args) / 5
		if n == 0 {
			return true
		}
		values := strings.Repeat("(?,?,?,?,?),", n-1) + "(?,?,?,?,?)"
		query := "INSERT INTO profiles(id,gid,name,type,outbound_json) VALUES " + values
		if update {
			query = "WITH incoming(id,gid,label,kind,config) AS (VALUES " + values + `)
 UPDATE profiles SET name=i.label,type=i.kind,outbound_json=i.config
 FROM incoming AS i WHERE profiles.id=i.id AND profiles.gid=i.gid`
		}
		result, err := tx.ExecContext(ctx, query, (*args)...)
		if err != nil {
			return false
		}
		count, err := result.RowsAffected()
		*args = (*args)[:0]
		return err == nil && count == int64(n)
	}
	var first int64
	for _, r := range g.Records {
		if ctx.Err() != nil {
			return 0, errSubscription
		}
		kind, raw, ok := catalog.ImportedOutbound(r.Entry)
		if ok && first == 0 {
			first = r.ID
		}
		args := &inserts
		update := prior[r.ID]
		if update {
			args = &updates
			delete(prior, r.ID)
		}
		*args = append(*args, r.ID, g.ID, r.Name, kind, raw)
		if len(*args) == 5*batchSize && !flush(args, update) {
			return 0, errSubscription
		}
	}
	if !flush(&inserts, false) || !flush(&updates, true) {
		return 0, errSubscription
	}
	for id := range prior {
		if !changedOne(tx.ExecContext(ctx, "DELETE FROM profiles WHERE id=? AND gid=?", id, g.ID)) {
			return 0, errSubscription
		}
	}
	// Avoid losing a previously working group if conversion of every incoming
	// row failed, even when the subscription parser approved the source format.
	if old != nil && first == 0 && slices.ContainsFunc(old.Records, func(r subscription.Record) bool { return r.Check().Available() }) {
		return 0, errSubscription
	}
	return first, nil
}

// QtReturn is the data owner's explicit handover of a Qt-format profile.
// The owner supplies and keeps the exclusive session, serializes calls and
// closes it before Qt can resume. Neither a fresh Simple launch nor a renderer
// request can choose a directory, a return point or an export destination.
type QtReturn struct {
	session *storage.Session
	point   *storage.ReturnPoint
}

// NewQtReturn binds a handover to one independently retained reference.
// Loading the point neither restores a backup nor creates a private library.
func NewQtReturn(ctx context.Context, s *storage.Session, reference string) (*QtReturn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errProfileData
	}
	rp, err := s.LoadReturnPoint(reference)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &QtReturn{session: s, point: rp}, nil
}

// Plan contains owner-only diagnostics. A compatible profile can be handed
// back without restoring anything. Never send raw diagnostics to the UI.
func (q *QtReturn) Plan(ctx context.Context) (storage.ReturnPlan, error) {
	if err := ctx.Err(); err != nil {
		return storage.ReturnPlan{}, err
	}
	if q == nil || q.session == nil || q.point == nil {
		return storage.ReturnPlan{}, errProfileData
	}
	plan, err := q.session.PlanReturn(q.point, "")
	if err != nil {
		return storage.ReturnPlan{}, err
	}
	if err := ctx.Err(); err != nil {
		return storage.ReturnPlan{}, err
	}
	return *plan, nil
}

// Export the current portable state, not the reversal backup.
func (q *QtReturn) Export(ctx context.Context, path string) error {
	if _, err := q.Plan(ctx); err != nil {
		return err
	}
	return q.session.Export(path, storage.AllParts, "")
}

// Restore rechecks eligibility after the decision. A previous plan or a
// successful export alone is not consent to overwrite newer portable rows.
func (q *QtReturn) Restore(ctx context.Context, choice storage.ReturnChoice) error {
	plan, err := q.Plan(ctx)
	if err != nil {
		return err
	}
	if plan.Compatible || !slices.Contains(plan.Choices, "restore-return-point") {
		return storage.ErrConflict
	}
	return q.session.RestoreReturnPoint(q.point, choice)
}

// Select validates an explicit choice with the same detached source as the
// client. There is no probe, renderer, automation or network in this path.
func (q *QtReturn) Select(ctx context.Context, previous, target int64) error {
	plan, err := q.Plan(ctx)
	if err != nil {
		return err
	}
	if !plan.Compatible {
		return storage.ErrConflict
	}
	return q.session.ChangeReturnChoice(ctx, q.point, previous, target, func(db *sql.DB, prefs []byte) error {
		src := ProfileSource{DB: db, Settings: func(context.Context) ([]byte, error) { return prefs, nil }}
		list, err := src.loadQtChoice(ctx, nil)
		if err != nil || list.port == 0 || list.view.Selection.Stored != routing.ServerChoice(previous) || list.view.Selection.Effective != list.view.Selection.Stored {
			return errProfileData
		}
		next, ok := list.view.Servers.Find(target)
		if !ok || next.Key == "" || next.Reason != "" {
			return catalog.ErrChanged
		}
		// The storage owner splices the approved field into the original
		// bytes. Verify the client's proposed edit before allowing that write.
		approved := false
		src.Replace = func(_ context.Context, before, after []byte) error {
			delta, _ := json.Marshal(map[string]string{"server_choice": routing.ServerChoice(target).Encode()})
			expected, err := storage.MergeCrownJSON(prefs, delta)
			if err != nil || !bytes.Equal(before, prefs) || !bytes.Equal(after, expected) {
				return catalog.ErrChanged
			}
			approved = true
			return nil
		}
		selected, err := src.loadQtChoice(ctx, &profileChange{current: &list, target: next})
		if err != nil || !approved || selected.port == 0 || selected.view.Selection.Stored != routing.ServerChoice(target) || selected.view.Selection.Effective != selected.view.Selection.Stored {
			return catalog.ErrChanged
		}
		return nil
	})
}
