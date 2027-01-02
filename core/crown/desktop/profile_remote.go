package desktop

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"maps"

	"ThroneCore/crown/desktop/catalog"
	store "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/desktop/telemetryclient"
	"ThroneCore/crown/subscription"
	"ThroneCore/crown/telemetry/remote"
)

// A checked, in-process change can use the owner's normal database worker.
// No renderer command, ordinary peer, remote RPC or network input creates
// this binding. Only the private lab has a consent and a verified roster.
type standApplier struct {
	client    *telemetryclient.Client
	pipe      *telemetryPipe
	canUpdate bool
	canLog    bool
	canRepair bool
	consent   context.Context
	group     int64
	records   [sha256.Size]byte
	requests  chan<- standRequest
}

type standRequest struct {
	ctx       context.Context
	binding   *standApplier
	server    remote.Server
	edit      *standSettings
	reconnect bool
	log       bool
	repair    *standRepairRun
	update    bool
	event     *standUpdateEvent
	disabled  map[int64]bool
	done      chan bool
}

// A read still goes through the serialized choice worker to verify the
// exact profile revision. These actions cannot commit a choice or settings.
func (r *standRequest) readOnly() bool { return r.reconnect || r.log || r.repair != nil }

func (r *standRequest) requiresIdle() bool { return r.readOnly() || r.update }

// A poll may complete while the renderer is being replaced. Only the
// window loop can inspect the committed roster and mint its applier.
// Keep a separate reply channel so revocation never blocks the owner.
type standChangeBinding struct {
	consent context.Context
	reply   chan store.Applier
}

type standChangeBindings chan standChangeBinding

func (requests standChangeBindings) bind(consent context.Context) store.Applier {
	if requests == nil || consent == nil || consent.Err() != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(consent, timeout)
	defer cancel()
	req := standChangeBinding{consent, make(chan store.Applier, 1)}
	select {
	case requests <- req:
	case <-ctx.Done():
		return nil
	}
	select {
	case a := <-req.reply:
		if ctx.Err() == nil {
			return a
		}
	case <-ctx.Done():
	}
	return nil
}

func (w *profileWindow) standBindings() <-chan standChangeBinding {
	if w.stand == nil || !w.stand.signedChanges {
		return nil
	}
	return w.stand.bindings
}

func (w *profileWindow) resolveStandBinding(ctx context.Context, req standChangeBinding) {
	var a store.Applier
	if ctx.Err() == nil && req.consent.Err() == nil && w.standBindings() != nil &&
		w.telemetry != nil && w.telemetry.RemoteConsent() == req.consent {
		a = w.bindStandApplier()
	}
	req.reply <- a
}

// A change cannot outlive this exact consent, even if the group is added back.
func (w *profileWindow) bindStandApplier() store.Applier {
	if !w.remoteReady() {
		return nil
	}
	consent := w.telemetry.RemoteConsent()
	if consent == nil {
		return nil
	}
	s := w.stand
	if s.requests == nil {
		s.requests = make(chan standRequest)
	}
	return &standApplier{client: w.telemetry, consent: consent, group: s.group, records: w.batch.roster.records,
		requests: s.requests, pipe: s.pipe, canUpdate: s.refreshDial != nil, canLog: s.remoteLog, canRepair: s.remoteRepair}
}

// Keep delivery and feedback on the same grant. A delayed result must
// never reach the next owner, even if the same source is added again.
func (w *profileWindow) bindStandChanges(o *store.Options) bool {
	if o == nil || o.Applier != nil || o.Notify != nil {
		return false
	}
	a, ok := w.bindStandApplier().(*standApplier)
	if !ok {
		return false
	}
	o.Applier = a
	o.Notify = func(n store.Notice, notify bool) { a.client.RemoteNotice(a.consent, n, notify) }
	return true
}

func (w *profileWindow) remoteReady() bool {
	return w.stand != nil && w.settledStand() && w.state.Phase == "ready" && !w.lockedRows() &&
		w.browser.running == 0 && w.browser.removal == nil && w.browser.parameters == nil &&
		w.batch.roster.eligibility.providers == 1 && w.source.library.options.AllowURL(standSubscription)
}

func (w *profileWindow) standRequests() <-chan standRequest {
	if w.stand == nil {
		return nil
	}
	return w.stand.requests
}

func (a *standApplier) ApplySettings(ctx context.Context, raw json.RawMessage) ([]string, bool, error) {
	settings, ok := remote.DesktopSettings(raw)
	if !ok {
		return nil, false, errTelemetryPipe
	}
	edit := &standSettings{values: settings}
	if !a.submit(ctx, standRequest{edit: edit}) {
		return nil, false, errTelemetryPipe
	}
	return edit.skipped, false, nil
}

// Only the checked service can request this synthetic bundle. The service
// owns the change ID and delivery. Collection never enters the button's
// upload path or publishes a receipt for a user-initiated support request.
func (a *standApplier) SupportLog(ctx context.Context) ([]byte, []string, error) {
	if a == nil || !a.canLog || a.pipe == nil || a.pipe.ctx == nil || a.pipe.ctx.Err() != nil ||
		!a.submit(ctx, standRequest{log: true}) {
		return nil, nil, errTelemetryPipe
	}
	data, profiles, err := collectStandLog(ctx)
	if err != nil || ctx.Err() != nil || a.pipe.ctx.Err() != nil || a.client.RemoteConsent() != a.consent {
		return nil, nil, errTelemetryPipe
	}
	return data, profiles, nil
}

// A checked stand change cannot turn on the VPN. Like Qt, count a
// reconnect already performed by an earlier step only once. Even a
// replayed "reloaded" ledger bit is not permission to bypass consent.
func (a *standApplier) Act(ctx context.Context, action string, target *remote.Server, reloaded bool) (string, bool, error) {
	var r standRequest
	switch {
	case action == remote.ActionSelectServer && target != nil:
		r.server = *target
	case action == remote.ActionReconnect && target == nil:
		r.reconnect = true
	case action == remote.ActionRunRepair && target == nil && a != nil && a.canRepair:
		r.repair = new(standRepairRun)
	case action == remote.ActionUpdateSubscription && target == nil && a != nil && a.canUpdate:
		r.update, r.event = true, newStandUpdateEvent()
	default:
		return remote.ResultUnavailable, false, nil
	}
	if !a.submit(ctx, r) {
		return remote.ResultUnavailable, false, nil
	}
	if r.repair != nil {
		a.recordRepair(ctx, r.repair)
		return remote.ResultDone, false, nil
	}
	if r.update {
		a.recordUpdate(ctx, r.event)
		return remote.ResultDone, false, nil
	}
	if r.reconnect && reloaded {
		return remote.ResultDone, true, nil
	}
	return remote.ResultServiceOff, false, nil
}

// The service owns the request until the handoff. Only a positive reply
// permits reading the worker's result. Cancellation can race with a commit.
func (a *standApplier) submit(ctx context.Context, r standRequest) bool {
	if a == nil || a.client == nil || a.requests == nil || ctx.Err() != nil || !a.client.ConfirmRemote(a.consent) || ctx.Err() != nil {
		return false
	}
	op, cancel := context.WithTimeout(a.consent, 2*timeout)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	r.ctx, r.binding, r.done = op, a, make(chan bool, 1)
	select {
	case a.requests <- r:
	case <-op.Done():
		return false
	}
	select {
	case saved := <-r.done:
		// A late answer must not authorize delivery for a retired session.
		return saved && (!r.requiresIdle() || ctx.Err() == nil && op.Err() == nil && a.client.RemoteConsent() == a.consent)
	case <-op.Done():
		return false
	}
}

func (w *profileWindow) acceptsStandRequest(ctx context.Context, r *standRequest) bool {
	a := r.binding
	if a == nil || ctx.Err() != nil || r.ctx.Err() != nil || !w.remoteReady() || a.requests != w.stand.requests ||
		a.client != w.telemetry || a.pipe != w.stand.pipe || a.consent == nil || a.consent != w.telemetry.RemoteConsent() ||
		a.group != w.stand.group || a.records != w.batch.roster.records {
		return false
	}
	if r.repair != nil && (!a.canRepair || !w.stand.remoteRepair || r.reconnect || r.log || r.update || r.event != nil || w.cancelRepair != nil || w.repairProgress != nil) {
		return false
	}
	if r.log && (!a.canLog || !w.stand.remoteLog || r.reconnect || r.update || r.event != nil) {
		return false
	}
	if r.update && (r.reconnect || !a.canUpdate || w.stand.refreshDial == nil || w.source.library.options.Fetcher.Proxy != nil || w.source.library.options.Fetcher.RequireProxy) {
		return false
	}
	return !r.requiresIdle() || r.edit == nil && r.server == (remote.Server{}) && w.finished == nil && w.updates == nil &&
		w.cancelChoice == nil && !w.preferences.intervalPending && w.state.Error == "" && w.state.Pending == "" &&
		w.state.Port == w.list.port && w.list.view.Selection.Lost == ""
}

func (w *profileWindow) beginStandRequest(ctx context.Context, r standRequest) {
	if !w.acceptsStandRequest(ctx, &r) {
		r.done <- false
		return
	}
	if r.requiresIdle() {
		r.disabled = maps.Clone(w.browser.disabled)
	}
	if r.update {
		w.startStandRefresh(ctx, &r)
		return
	}
	if r.edit != nil {
		r.edit.preference = w.preferences.current
		w.preferences.intervalPending = r.edit.values.SubAutoUpdate != nil
	}
	w.saveChoice(r.ctx, profileChange{remote: &r})
}

// Complete this read before finishChoice can clear counters, repair results
// or an undo receipt. Only the owner can attest that it is still idle.
func (w *profileWindow) finishStandReconnect(ctx context.Context, result choiceResult) bool {
	r := result.request
	if r == nil || !r.readOnly() {
		return false
	}
	w.cancelChoice()
	w.cancelChoice, w.choiceDone = nil, nil
	r.done <- result.err == nil && w.acceptsStandRequest(ctx, r) &&
		result.list.generation == w.list.generation && result.list.settings == w.list.settings &&
		maps.Equal(r.disabled, w.browser.disabled)
	return true
}

// Validate the same roster, group and exact target in the transaction
// that compares the revision and commits server_choice. Do not look up a
// display label or make a second database read after deciding to save.
func (r *standRequest) resolve(ctx context.Context, src ProfileSource, tx *sql.Tx, list *profileList) (profileChange, bool, error) {
	a := r.binding
	var raw []byte
	if ctx.Err() != nil || a.consent.Err() != nil || !src.supportsSelectors() || src.library.options.allowPlan == nil ||
		src.library.options.AllowURL == nil || !src.library.options.AllowURL(standSubscription) ||
		tx.QueryRowContext(ctx, "SELECT records FROM crown_records JOIN groups g ON g.id=? AND g.url=? AND g.archive=0 WHERE crown_records.id=1", a.group, standSubscription).Scan(&raw) != nil ||
		sha256.Sum256(raw) != a.records {
		return profileChange{}, false, catalog.ErrChanged
	}
	if r.requiresIdle() {
		err := r.checkDisconnected(ctx, src, tx, list, raw)
		if err == nil && r.repair != nil {
			err = r.repair.run(ctx)
		}
		return profileChange{}, false, err
	}
	return list.remoteSelection(ctx, tx, a.group, &r.server)
}

// loadProfile has pinned the preferences and generation. Verify the whole
// projection in that same transaction, including independently archived
// rows. Returning write=false always rolls it back, even for an Auto choice.
func (r *standRequest) checkDisconnected(ctx context.Context, src ProfileSource, tx *sql.Tx, list *profileList, raw []byte) error {
	var state subscription.State
	if r.disabled == nil || !list.routes.plain() || !list.routes.vm || list.port == 0 ||
		jsonv2.Unmarshal(raw, &state, jsonv2.RejectUnknownMembers(true)) != nil || !validLibrary(state) {
		return catalog.ErrChanged
	}
	group := state.Group(r.binding.group)
	if group == nil || group.Own || group.URL != standSubscription || r.disabled[group.ID] {
		return catalog.ErrChanged
	}
	prefs, routes, err := src.protectionBase(ctx, tx, *list)
	if err != nil || !routes.vm || !routes.same(list.routes.routePolicy) || !independentLibrary(ctx, tx, &state, prefs) {
		return catalog.ErrChanged
	}
	var archived []byte
	var ids []int64
	if tx.QueryRowContext(ctx, `SELECT json_group_array(id) FROM groups WHERE archive=1`).Scan(&archived) != nil ||
		jsonv2.Unmarshal(archived, &ids) != nil || len(ids) != len(r.disabled) {
		return catalog.ErrChanged
	}
	for _, id := range ids {
		if !r.disabled[id] {
			return catalog.ErrChanged
		}
	}
	request, err := src.listener(ctx, tx, prefs, list.view)
	if err != nil || request.Listener.Port != list.port || ctx.Err() != nil || r.binding.consent.Err() != nil {
		return catalog.ErrChanged
	}
	return nil
}
