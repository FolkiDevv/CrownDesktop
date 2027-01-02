package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"ThroneCore/crown/desktop/catalog"
	"ThroneCore/crown/desktop/connection"
	"ThroneCore/crown/desktop/routing"
	"ThroneCore/crown/desktop/shortcuts"
	"ThroneCore/crown/desktop/storage"
	"ThroneCore/crown/subscription"
)

// ProfileSource is supplied by the data owner after storage validation.
// A detached source holds an immutable Go-owned snapshot. For a writable
// private copy use NewLibrarySource, which manages its own preferences.
// For a detached source Settings reads the preferences. Replace commits
// bytes atomically only if the previous bytes still match. No filesystem
// location or probe destination can be chosen by the renderer.
type ProfileSource struct {
	protection *protectionPlatform
	DB         *sql.DB
	Settings   func(context.Context) ([]byte, error)
	Replace    func(ctx context.Context, previous, next []byte) error
	Probe      ProfileProbe
	Shortcuts  map[string]string
	library    *profileLibrary
	systemDir  string
}

type profileList struct {
	experienceSettings
	protection protectionSettings
	routes     *routeSettings
	groups     map[int64]string
	choices    map[string]routing.Choice
	system     bool
	generation int64
	// Archived subscriptions have no server rows or selectable groups.
	archivedLabels map[int64]string
	// Private, immutable evidence. Never projected to the renderer or encoded.
	requestIdentities map[int64]acceptedRequestIdentity
	view              catalog.View
	settings          [sha256.Size]byte
	label, group      string
	port              uint16
	rows              []serverView
	ids               map[string]int64
}

var (
	errProfileData = errors.New("desktop: cannot read the verified profile snapshot")
	errProfileList = errors.New("desktop: profile list exceeds the negotiated transport limits")
)

// Use only display fields in snapshots. The catalog also contains private
// program paths, server fingerprints and diagnostics.
func profileRows(ctx context.Context, tx *sql.Tx, v catalog.View) (profileList, error) {
	list := profileList{view: v, ids: make(map[string]int64), rows: []serverView{}}
	list.groups = make(map[int64]string)
	servers := make(map[int64]routing.Server)
	for _, group := range [][]routing.Server{v.Servers.Subscriptions, v.Servers.Own, v.Servers.Unavailable} {
		for _, s := range group {
			servers[s.ID] = s
		}
	}
	// Preserve tab and row order, including disabled records interspersed
	// between usable servers. Managed selector rows stay private.
	managed := v.State.Registry.Group
	if managed <= 0 {
		managed = -1
	}
	rows, err := tx.QueryContext(ctx, `SELECT j.value,g.name FROM groups_order t
 JOIN groups g ON g.id=t.group_id JOIN json_each(g.profiles_json) j
 WHERE g.archive=0 AND g.id<>? ORDER BY t.display_order,g.id,j.key`, managed)
	if err != nil {
		return profileList{}, errProfileData
	}
	defer rows.Close()
	seen := make(map[string]bool)
	for rows.Next() {
		var id int64
		var group string
		if rows.Scan(&id, &group) != nil {
			return profileList{}, errProfileData
		}
		s, ok := servers[id]
		if !ok {
			continue
		}
		delete(servers, id)
		key := serverID("profile:"+strconv.FormatInt(id, 10), 0)
		if seen[key] {
			return profileList{}, errProfileData
		}
		seen[key] = true
		name := displayName(s.Name)
		if name == "" {
			name = "Без имени"
		}
		row := serverView{ID: key, Name: name, Availability: unavailableReason(s.Reason)}
		if s.Key != "" && s.Reason == "" {
			if _, ok := list.groups[s.Group]; !ok {
				list.groups[s.Group] = displayName(group)
			}
			row.Availability = available
			row.Selected = v.Selection.Lost == "" && v.Selection.Stored == routing.ServerChoice(s.ID)
			row.Selectable = !row.Selected
			list.ids[key] = id
			if row.Selected {
				list.label, list.group = name, list.groups[s.Group]
			}
		}
		list.rows = append(list.rows, row)
	}
	if rows.Err() != nil || len(servers) != 0 {
		return profileList{}, errProfileData
	}
	return list, nil
}

type profileChange struct {
	remote  *standRequest
	archive *sourceChange
	port    uint16
	choice  *routing.Choice
	current *profileList
	target  routing.Server
	method  connection.Mode
}

// Within a single committed generation, a new fixed choice in the same
// group keeps its route and catalog. Only the two display flags
// and the explicit choice change. ProxyRequest still checks the exact
// outbound, membership, listener and effective route before every save.
func (l profileList) switchWithinGroup(next routing.Server) (profileList, bool) {
	prev := l.view.Selection
	if prev.Lost != "" || prev.Stored.Kind != routing.ChoiceServer || prev.Stored != prev.Effective {
		return profileList{}, false
	}
	old, ok := l.view.Servers.Find(prev.Stored.Server)
	if !ok || old.Group != next.Group {
		return profileList{}, false
	}
	choice := routing.ServerChoice(next.ID)
	l.view.Selection = routing.Resolve(choice, l.view.Servers)
	if l.view.Selection.Lost != "" {
		return profileList{}, false
	}
	l.view.State.Choice = choice.Encode()
	l.rows = append([]serverView(nil), l.rows...)
	l.label = ""
	l.port = 0
	for i := range l.rows {
		r := &l.rows[i]
		if r.Selected {
			r.Selected = false
			r.Selectable = true
		}
		if l.ids[r.ID] == next.ID {
			r.Selected = true
			r.Selectable = false
			l.label = r.Name
		}
	}
	return l, l.label != ""
}

// load returns a replacement only after validating the exact chosen server.
// A failed write never changes the window or the choice used by Connect.
func (src ProfileSource) load(ctx context.Context, change *profileChange) (profileList, error) {
	return src.loadProfile(ctx, change, false)
}

// loadQtChoice is only for the detached handoff picker and its matching
// edit. A returned port here is evidence of a valid choice, never permission
// to connect or to update a library.
func (src ProfileSource) loadQtChoice(ctx context.Context, change *profileChange) (profileList, error) {
	if src.library != nil || src.systemDir != "" {
		return profileList{}, errProfileData
	}
	return src.loadProfile(ctx, change, true)
}

func (src ProfileSource) loadProfile(ctx context.Context, change *profileChange, qtChoice bool) (profileList, error) {
	var previous []byte
	var err error
	// A detached reader may use the same single-connection database.
	if src.library == nil {
		previous, err = src.Settings(ctx)
		if err != nil {
			return profileList{}, errProfileData
		}
	}
	tx, err := src.DB.BeginTx(ctx, nil)
	if err != nil {
		return profileList{}, errProfileData
	}
	defer tx.Rollback()
	var generation int64
	if src.library != nil {
		err = tx.QueryRowContext(ctx, readLibrarySettings).Scan(&generation, &previous)
	}
	if err != nil {
		return profileList{}, errProfileData
	}
	crown := previous
	var list profileList
	reused := false
	if change != nil {
		if change.current.generation != generation || change.current.settings != sha256.Sum256(previous) {
			return profileList{}, catalog.ErrChanged
		}
		if change.remote != nil {
			next, write, err := change.remote.resolve(ctx, src, tx, change.current)
			if err != nil {
				return profileList{}, err
			}
			if !write {
				return *change.current, nil
			}
			next.current = change.current
			change = &next
		}
		if change.archive != nil {
			if !src.supportsSelectors() || !src.setArchived(ctx, tx, *change.archive) {
				return profileList{}, catalog.ErrChanged
			}
		}
	}
	if change != nil && change.archive == nil {
		field, value := "server_choice", routing.ServerChoice(change.target.ID).Encode()
		if change.choice != nil {
			choice, ok := change.current.choices[serverID("managed:"+change.choice.Encode(), 0)]
			if !src.supportsSelectors() || !ok || choice != *change.choice || change.method != "" || change.target.ID != 0 {
				return profileList{}, catalog.ErrChanged
			}
			value = choice.Encode()
		}
		if change.method != "" {
			if src.library == nil || src.systemDir == "" || (change.method != connection.ModeProxyOnly && change.method != connection.ModeSystemProxy) {
				return profileList{}, catalog.ErrUnsupported
			}
			field, value = "connection_method", string(change.method)
		}
		update, _ := json.Marshal(map[string]string{field: value})
		crown, err = storage.MergeCrownJSON(previous, update)
		if err != nil {
			return profileList{}, errProfileData
		}
		if change.method != "" {
			list, reused = *change.current, true
		} else if src.supportsSelectors() && (change.choice != nil || change.current.view.Selection.Effective.Kind != routing.ChoiceServer) {
			list, reused = change.current.switchSelector(change)
		} else {
			list, reused = change.current.switchWithinGroup(change.target)
		}
	}
	if reused && list.routes != nil && list.routes.saved != nil {
		reused = false
	}
	if !reused {
		v, err := catalog.FromQt(ctx, tx, crown, nil)
		if err != nil {
			return profileList{}, errProfileData
		}
		list, err = src.rows(ctx, tx, v)
		if err != nil {
			return profileList{}, err
		}
	}
	v := list.view
	if change != nil && change.choice != nil {
		if v.Selection.Stored != *change.choice || v.Selection.Lost != "" {
			return profileList{}, catalog.ErrChanged
		}
	} else if change != nil && change.method == "" && change.archive == nil {
		expected := change.target
		s, ok := v.Servers.Find(expected.ID)
		if !ok || s.Group != expected.Group || s.Key != expected.Key || s.Type != expected.Type || v.Selection.Stored != routing.ServerChoice(s.ID) {
			return profileList{}, catalog.ErrChanged
		}
	}
	if src.systemDir != "" {
		list.system, list.protection, err = src.protectionMethod(crown)
		if err != nil {
			return profileList{}, err
		}
	}
	list.settings = sha256.Sum256(crown)
	list.generation = generation
	if list.label != "" {
		if qtChoice {
			list.port, err = v.QtChoicePort(ctx, tx, crown)
		} else {
			var r connection.Request
			r, err = src.listener(ctx, tx, crown, v)
			if err == nil {
				list.port = r.Listener.Port
			}
		}
		if err != nil && change != nil {
			return profileList{}, err
		}
	}
	if len(list.rows) > profileMaxRows {
		return profileList{}, errProfileList
	}
	if change != nil && src.library != nil {
		if (list.port == 0 && change.method == "" && change.archive == nil) || updateLibrarySettings(ctx, tx, generation, previous, crown) != nil || tx.Commit() != nil {
			return profileList{}, errProfileData
		}
		list.generation++
		return list, nil
	}
	if err = tx.Rollback(); err != nil {
		return profileList{}, errProfileData
	}
	if change != nil {
		if list.port == 0 || src.Replace == nil || src.Replace(ctx, previous, crown) != nil {
			return profileList{}, errProfileData
		}
	}
	return list, nil
}

// A single worker owns both QueryStats and Stop on one sequential IPC
// connection. No UI restart creates a second consumer of the counters.
func (src ProfileSource) run(ctx context.Context, list profileList, updates chan<- profileSample) (err error) {
	if src.Probe == nil {
		return ErrProfileStart
	}
	// TUN always uses the protected path. Never try the proxy path
	// when a grant or guard check fails.
	if list.protection.Tun {
		return src.runProtected(ctx, list, updates)
	}
	var active *proxySession
	var system *profileSystem
	if list.system {
		if src.systemDir == "" || src.library == nil {
			return errSystemProxy
		}
		watch, e := startProxyWatch(ctx, src.systemDir)
		if e != nil {
			return e
		}
		system = watch.system
		op, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(watch.lifetime, cancel)
		defer func() {
			stop()
			if e := watch.close(); e != nil {
				err = errors.Join(err, e)
			}
		}()
		ctx = op
	}
	var latency uint64
	probe := func(op context.Context, l connection.Listener) error {
		start := time.Now()
		if e := src.Probe(op, l); e != nil {
			return e
		}
		latency = uint64(max(1, time.Since(start).Milliseconds()))
		return nil
	}
	client, err := newProfileConnector(probe, nil, func(s *proxySession) { active = s }, system)
	if err != nil {
		return err
	}
	if src.library != nil {
		client.protection = list.protection
		client.routes = list.routes
		client.allowPlan = src.library.options.allowPlan
		if src.supportsSelectors() && list.view.Selection.Effective.Kind != routing.ChoiceServer {
			client.selectorURL = profileCheckURL
			if client.allowPlan != nil {
				client.selectorURL = relayHealthURL
			}
		}
	}
	var prefs []byte
	if src.library == nil {
		prefs, err = src.Settings(ctx)
		if err != nil {
			return catalog.ErrChanged
		}
	}
	tx, err := src.DB.BeginTx(ctx, nil)
	if err != nil {
		return errProfileData
	}
	generation := int64(0)
	if src.library != nil {
		err = tx.QueryRowContext(ctx, readLibrarySettings).Scan(&generation, &prefs)
	}
	if err != nil || generation != list.generation || sha256.Sum256(prefs) != list.settings {
		_ = tx.Rollback()
		return catalog.ErrChanged
	}
	err = client.Connect(ctx, list.view, tx, prefs)
	_ = tx.Rollback()
	if err != nil {
		return err
	}
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 3*timeout)
		defer cancel()
		if e := client.Disconnect(stop); e != nil {
			err = errors.Join(err, ErrProfileStart)
		}
	}()
	if active == nil || client.Status().Phase != connection.PhaseConnected {
		return ErrProfileStart
	}
	var check profileCheck
	if src.library != nil {
		check = src.library.options.check
	}
	return active.streamMeasured(ctx, check, updates, client.members, latency)
}

type choiceResult struct {
	request        *standRequest
	parameters     *parameterResult
	removed        *providerCommit
	removal        *cardRemoval
	sourcesChanged bool
	list           profileList
	err            error
}

type profileWindow struct {
	profileClient
	profileImports
	profileRepair
	choiceDone   <-chan choiceResult
	cancelChoice context.CancelFunc
	source       ProfileSource
	list         profileList
	state        snapshot
	// Each selection installs a new immutable list. On counter ticks only
	// the v1 portion changes. Keep the complete v2 fields for this list.
	greeted    bool
	sentRows   []serverView
	sentList   uint64
	sentLocked bool
	fields     []byte
	locked     bool
	scratch    bytes.Buffer
	cancel     context.CancelFunc
	finished   <-chan error
	updates    <-chan profileSample
}

func (w *profileWindow) idle() {
	if w.protectionIssue == "blocked" || w.protectionIssue == "guard_lost" {
		w.protectionIssue = ""
	}
	w.totals = profileSample{}
	w.fields = nil
	w.result = repairResult{}
	st := &w.state
	st.Server, st.Group, st.Port = w.list.label, w.list.group, w.list.port
	st.Listen, st.Scope = listenAddr, scopeProxy
	if w.source.systemDir != "" {
		st.Scope = "manual"
		if w.list.system {
			st.Scope = "system"
		}
		if w.list.protection.Tun {
			st.Scope = "tun"
		}
	}
	st.Seconds, st.Rx, st.Tx = 0, 0, 0
	st.Servers = w.list.rows
	if w.restoreRequired() {
		st.Phase, st.Error = "failed", "restore_required"
		return
	}
	st.Phase, st.Error = "ready", ""
	if w.source.library != nil && len(w.list.rows) == 0 {
		st.Phase = "empty"
	} else if st.Port == 0 {
		st.Phase = "failed"
		st.Error = "Выберите доступный сервер в режиме «Только прокси»."
	}
	if w.source.supportsSelectors() {
		switch w.list.view.Selection.Lost {
		case routing.LossCountryEmpty:
			st.Error = "country_empty"
		case routing.LossServerGone, routing.LossServerUnavailable:
			if st.Port != 0 {
				st.Error = "saved_unavailable"
			}
		}
	}
}

// Language, theme and onboarding can change while the stand worker
// holds the preferences row. Rebase those edits on the committed interval
// (or the previous one on failure) before writing, including at shutdown.
func (w *profileWindow) finishInterval(result choiceResult) {
	p := &w.preferences
	if !p.intervalPending {
		return
	}
	p.intervalPending = false
	if result.err == nil && result.request.edit.reschedule {
		next := result.request.edit.preference
		p.desired.RefreshHours = next.RefreshHours
		w.settingsWritten(settingsResult{next: next, saved: true})
	} else {
		w.saveSettings(p.desired)
	}
}

func (w *profileWindow) finishChoice(result choiceResult) {
	w.finishInterval(result)
	w.cancelChoice()
	w.cancelChoice, w.choiceDone = nil, nil
	if result.request != nil && result.err != nil {
		// A refused remote request is not a failed user edit.
		result.request.done <- false
		return
	}
	if result.parameters != nil {
		w.finishParameters(result)
		if result.err != nil {
			return
		}
	}
	if result.err != nil {
		if w.routeJob != nil && w.routeJob.key != "" {
			w.savedFailure(result)
			return
		}
		if !w.restoreRequired() {
			w.state.Phase, w.state.Error = "failed", "Не удалось сохранить выбор. Прежние настройки сохранены."
		}
		return
	}
	w.cards.removal = cardRemoval{}
	if result.removal != nil {
		w.cards.removal = *result.removal
	}
	if r := result.request; r != nil && r.edit != nil {
		if result.list.protection != w.list.protection {
			w.protectionEpoch++
			w.protectionIssue = ""
		}
		if r.edit.reschedule {
			// Only a change committed by this binding can move its roster
			// digest. The owner checks the reloaded roster on the next step.
			r.binding.records = r.edit.records
		}
	}
	previous := w.list
	w.list = result.list
	if !result.sourcesChanged {
		w.recheckPeerEdit(previous)
	}
	w.idle()
}

// Keep the database and settings owner alive through a write already in
// progress. Only a provider deletion has a single-use receipt that a
// subsequent owner cannot recover by rereading the database.
func (w *profileWindow) stopChoice() {
	var removed *providerCommit
	if w.choiceDone != nil {
		w.cancelChoice()
		result := <-w.choiceDone
		w.finishInterval(result)
		w.choiceDone, w.cancelChoice = nil, nil
		if result.request != nil {
			result.request.done <- !result.request.readOnly() && result.err == nil
		}
		if result.parameters != nil && result.err == nil {
			w.retireTelemetryPeer()
		}
		if result.err == nil && result.sourcesChanged && result.removed != nil {
			w.list, removed = result.list, result.removed
		}
	}
	w.stopProviderRemoval(removed)
}

func (w *profileWindow) handle(ctx context.Context, c command) {
	if c.Action == "disconnect" || c.Action == "cancel" {
		w.routeCancelled()
		if w.cancel != nil && w.cancelRepair != nil {
			w.stopRepair()
		}
	}
	if w.repaired != nil && c.Action != "show" && c.Action != "hide" {
		return
	}
	if w.source.library != nil && w.importCommand(ctx, c) {
		return
	}
	switch c.Action {
	case "show", "hide":
		w.state.Visible = c.Action == "show"
		if !w.state.Visible {
			w.browser.removal = nil
			w.browser.parameters = nil
			w.browser.result = nil
		}
		if !w.state.Visible && w.runner != nil {
			w.runner.Pause()
		}
	case "disconnect", "cancel":
		if w.cancel != nil {
			w.state.Phase = "stopping"
			if !w.restoreRequired() {
				w.state.Error = ""
			}
			w.cancel()
		}
	case "system", "manual":
		if w.list.protection.lockMethod() {
			return
		}
		if w.source.systemDir == "" || w.source.library == nil || w.lockedRows() || w.choiceDone != nil || w.list.system == (c.Action == "system") {
			return
		}
		method := connection.ModeProxyOnly
		if c.Action == "system" {
			method = connection.ModeSystemProxy
		}
		w.saveChoice(ctx, profileChange{method: method})
	case "select":
		if w.lockedRows() || w.choiceDone != nil {
			return
		}
		if choice, ok := w.list.choices[c.Server]; ok {
			if choice != w.list.view.Selection.Effective || w.list.port == 0 {
				w.saveChoice(ctx, profileChange{choice: &choice})
			}
			return
		}
		id, ok := w.list.ids[c.Server]
		if !ok || w.list.view.Selection.Stored == routing.ServerChoice(id) {
			return
		}
		server, ok := w.list.view.Servers.Find(id)
		if !ok {
			return
		}
		// Disk I/O can outlast the activation deadline. Give a single worker
		// the immutable previous list. Only the owner applies its result.
		w.saveChoice(ctx, profileChange{target: server})
	case "connect":
		if w.choiceDone != nil || w.cancel != nil || w.list.port == 0 {
			return
		}
		w.idle()
		if w.restoreRequired() && w.handleRestoreRetry(ctx) {
			return
		}
		w.state.Phase = "connecting"
		op, cancel := context.WithCancel(ctx)
		done, updates := make(chan error, 1), make(chan profileSample, 1)
		w.cancel, w.finished, w.updates = cancel, done, updates
		op = w.cardSession(op)
		op = w.repairSession(op)
		op = w.trafficSession(op)
		op = w.experienceSession(op)
		op = w.crashSession(op)
		src, view := w.source, w.list
		peer := w.retireTelemetryPeer()
		go func() {
			if peer != nil {
				peer.wg.Wait()
				if op.Err() != nil {
					done <- op.Err()
					return
				}
			}
			done <- src.run(op, view, updates)
		}()
	case "import", "confirm":
		if w.cancel == nil {
			w.state.Phase, w.state.Error = "failed", "В открытой копии профилей добавление подписок недоступно."
		}
	}
}

func (w *profileWindow) saveChoice(ctx context.Context, change profileChange) {
	previous, src := w.list, w.source
	change.current = &previous
	op, cancel := context.WithCancel(ctx)
	done := make(chan choiceResult, 1)
	w.choiceDone, w.cancelChoice = done, cancel
	go func() {
		var next profileList
		var err error
		if change.remote != nil && change.remote.edit != nil {
			next, err = change.remote.writeSettings(op, src, previous)
		} else if change.port != 0 {
			next, err = src.changeLibraryPort(op, previous, change.port, func(string) {})
		} else {
			next, err = src.load(op, &change)
		}
		result := choiceResult{list: next, err: err, sourcesChanged: change.archive != nil && err == nil}
		if change.remote != nil {
			result.request = change.remote
			if edit := change.remote.edit; edit != nil && err == nil {
				result.sourcesChanged = edit.reschedule
			}
		}
		done <- result
	}()
}

func (w *profileWindow) progress(value profileSample) {
	if w.protectionProgress(value) {
		return
	}
	if w.state.Phase == "connecting" || w.state.Phase == "connected" {
		// Only the verified system session can emit this first sample.
		if w.list.system && w.state.Error == "restore_required" {
			w.restorePending, w.state.Error = false, ""
		}
		w.totals = value
		w.state.Phase = "connected"
		w.state.Seconds, w.state.Rx, w.state.Tx = value.seconds, value.rx, value.tx
		w.state.Server = w.list.label
		if value.member != "" {
			w.state.Server = displayName(w.list.label + " · " + value.member)
		}
		if value.unconfirmed {
			w.state.Error = "path_unconfirmed"
		} else if w.state.Error == "path_unconfirmed" {
			w.state.Error = ""
			if w.list.view.Selection.Lost != "" && w.source.supportsSelectors() {
				w.state.Error = "saved_unavailable"
			}
		}
	}
}
func (w *profileWindow) finish(err error) {
	stopping := w.state.Phase == "stopping"
	w.cancel()
	w.cancel, w.finished, w.updates = nil, nil, nil
	if w.cancelRepair != nil {
		w.stopRepair()
	}
	if w.restoring {
		w.restoring = false
		if err == nil && !w.source.protection.failed.Load() {
			w.restorePending, w.state.Error = false, ""
		}
		w.idle()
		return
	}
	if errors.Is(err, errProxyRestore) {
		w.restorePending = true
	}
	w.idle()
	if w.restoreRequired() || stopping && !errors.Is(err, ErrProfileStart) {
		return
	}
	w.state.Phase = "failed"
	switch {
	case errors.Is(err, errSystemProxy):
		w.state.Error = "system_unavailable"
	case errors.Is(err, errProfileDeadline):
		w.state.Error = "Сервер не ответил вовремя. Повторите подключение."
	case errors.Is(err, connection.ErrPortBusy):
		w.state.Error = "Локальный порт занят. Освободите его и повторите подключение."
	case errors.Is(err, catalog.ErrChanged), errors.Is(err, errProfileData), errors.Is(err, catalog.ErrUnsupported):
		w.state.Error = "Профиль или настройки изменились. Обновите список серверов."
	default:
		w.state.Error = "Соединение недоступно. Проверьте сервер и повторите подключение."
	}
}

func profileFrame(state snapshot, version int) ([]byte, error) {
	if state.Scope == "tun" && version != profileProtocol {
		return nil, errProfileList
	}
	state.Version = version
	if version == 1 {
		return json.Marshal(state.snapshotV1)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(state); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte{'\n'}), nil
}

// The returned bytes are valid until the next frame. The writer takes its
// own string before handing the line to a different goroutine.
func (w *profileWindow) frame(version int) ([]byte, error) {
	if w.state.Scope == "tun" && version != profileProtocol {
		return nil, errProfileList
	}
	w.state.Revision++
	st := w.state
	st.Version = version
	if version == 1 {
		return json.Marshal(st.snapshotV1)
	}
	locked := w.lockedRows()
	if w.fields == nil || locked != w.locked {
		if locked {
			st.Servers = append([]serverView{}, st.Servers...)
			for i := range st.Servers {
				st.Servers[i].Selectable = false
			}
		}
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(struct {
			Listen  string       `json:"listen"`
			Scope   string       `json:"scope"`
			Servers []serverView `json:"servers"`
		}{st.Listen, st.Scope, st.Servers}); err != nil {
			return nil, err
		}
		// Encode emits one object followed by LF. Replace the opening
		// brace with a comma so the fields join the v1 object verbatim.
		w.fields = bytes.TrimSuffix(b.Bytes(), []byte{'\n'})
		w.fields[0] = ','
		w.locked = locked
	}
	b := &w.scratch
	b.Reset()
	b.Grow(384 + len(w.fields))
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(st.snapshotV1); err != nil {
		return nil, err
	}
	b.Truncate(b.Len() - 2) // closing brace and LF
	b.Write(w.fields)
	return b.Bytes(), nil
}

// A fresh Windows session may spend over ten seconds starting the
// renderer before it can greet the owner. This is a ceiling, not a
// startup delay. Cancellation, QUIT and pipe closure still take effect
// immediately. A failed launch cannot shorten the first greeting window.
func profileGreetingLimit(platform string, greeted bool) time.Duration {
	if platform == "windows" && !greeted {
		return 4 * timeout
	}
	return 2 * timeout
}

// Without a renderer, continue managing the connection and activation
// endpoint. Only an explicit show or import can request one more launch.
func (w *profileWindow) serve(ctx context.Context, u *ui, actions <-chan activation, keys <-chan shortcuts.Action, attempt int) bool {
	// An in-flight commit belongs to the pipe that approved it.
	w.addition, w.reportImport = nil, false
	defer w.dismissWelcome()
	defer w.browser.stopPlanTimer()
	w.browser.close()
	w.cards.removal = cardRemoval{}
	defer w.stopRepair()
	var changed <-chan struct{}
	if w.runner != nil {
		defer w.runner.Pause()
	}
	var frames <-chan string
	var deadline <-chan time.Time
	var timer *time.Timer
	var greeted, lost bool
	if u != nil {
		started := time.Now()
		defer func() {
			u.close()
			w.finishRenderer(ctx, u, started, greeted, lost)
		}()
		go u.read(jsonLimit, readJSON)
		timer = time.NewTimer(profileGreetingLimit(runtime.GOOS, w.greeted))
		defer timer.Stop()
		frames, deadline = u.frames, timer.C
	}
	var delivery profileDelivery
	var pending bool
	// Both the hello capability and any SHOW awaiting a snapshot belong to this pipe.
	var canActivate, activatePending bool
	defer func() {
		if delivery.done != nil {
			// Killing the reader first releases blocked Windows pipe writes.
			_ = u.process.Kill()
			<-delivery.done
		}
	}()
	var last uint64
	var version int
	w.sentList = 0
	stream := w.source.library != nil || needsProfileStream(w.list.rows)
	for {
		// Preserve the order of Select, Connect and shortcuts. IPC activation
		// and cancellation remain available during the save. A replacement
		// renderer can still greet us and see the last committed choice.
		input, shortcutsIn := frames, keys
		if session := w.hotkeys.current.session; session != nil {
			shortcutsIn = session.Actions()
		}
		var gameFrames <-chan string
		if w.runner != nil && last != 0 && delivery.done == nil {
			gameFrames = w.runner.Frames()
		}
		if w.preferences.reschedule && w.choiceDone == nil && !w.lockedRows() {
			w.scheduleRefresh(ctx)
		}
		var scores chan int
		if w.runner != nil {
			changed = w.telemetry.Changed()
			scores = w.telemetry.RunScores()
		}
		snapshotDue, snapshotDone := w.snapshotEvents(scores)
		refresh := w.refreshTimer(last != 0)
		// A confirmed live route change may still be cancelled while the
		// database worker revalidates the old connection or saves the edit.
		if w.choiceDone != nil && (w.routeJob == nil || !w.routeJob.reconnect) {
			shortcutsIn = nil
			if last != 0 {
				input = nil
			}
		}
		if delivery.done != nil {
			// Preserve command order and render each committed choice.
			// Core updates and secondary activations must keep flowing.
			input, refresh = nil, nil
		}
		w.invalidateRemoval()
		var expires <-chan time.Time
		if w.browser.removal != nil {
			if _, token := w.providerOffer(w.browser.offer); token != "" {
				expires = w.browser.removal.timer
			}
		}
		select {
		case <-w.browser.planTimer(version == profileProtocol && w.state.Visible, time.Now()):
			w.browser.stopPlanTimer()
		case <-expires:
			w.browser.removal = nil
		case <-w.removalExpiry():
			w.cards.removal = cardRemoval{}
		case <-ctx.Done():
			return false
		case binding := <-w.standBindings():
			w.resolveStandBinding(ctx, binding)
			continue
		case request := <-w.standRequests():
			w.beginStandRequest(ctx, request)
			continue
		case <-snapshotDue:
			w.offerStandSnapshot()
			continue
		case ok := <-snapshotDone:
			w.stand.snapshot.finished(ok)
			continue
		case score := <-scores:
			w.finishedRun(scores, score)
			continue
		case pipe := <-w.peerReady():
			w.finishTelemetryLaunch(pipe)
		case <-changed:
			w.saveStandReceipt()
			w.offerStandCrashes()
		case result := <-w.hotkeys.done:
			w.hotkeys.current, w.hotkeys.done = result, nil
		case result := <-w.startupDone:
			w.startupFinished(result)
		case <-w.appUpdates.timer:
			w.appUpdates.schedule(12 * time.Hour)
			w.appUpdates.check(ctx, false)
		case result := <-w.appUpdates.checked:
			w.appUpdates.finished(result)
		case view := <-w.appUpdates.saved:
			w.appUpdates.committed(view)
		case result := <-w.preferences.written:
			w.settingsWritten(result)
		case frame := <-gameFrames:
			// A game reply is a separate line between complete catalog
			// transactions. It cannot change the VPN revision or row flags.
			delivery = sendProfileFrames(u.output, []string{frame})
			timer.Reset(delivery.limit(runtime.GOOS))
			deadline = timer.C
			continue
		case <-deadline:
			if delivery.done == nil {
				log.Printf("profile window greeting timed out attempt=%d", attempt+1)
			} else {
				log.Printf("profile window delivery timed out attempt=%d lines=%d elapsed_ms=%d", attempt+1, delivery.lines, time.Since(delivery.began).Milliseconds())
			}
			return true
		case <-delivery.progress:
			remaining := 3*timeout - time.Since(delivery.began)
			if remaining <= 0 {
				return true
			}
			timer.Reset(min(remaining, max(timeout, delivery.limit(runtime.GOOS)-time.Since(delivery.began))))
			continue
		case err := <-delivery.done:
			timer.Stop()
			deadline = nil
			elapsed := time.Since(delivery.began)
			if err != nil || elapsed >= time.Second {
				log.Printf("profile window delivery attempt=%d lines=%d elapsed_ms=%d failed=%t", attempt+1, delivery.lines, elapsed.Milliseconds(), err != nil)
			}
			delivery = profileDelivery{}
			if err != nil {
				// The pipe write may fail before the owner sees EOF.
				lost = true
				return true
			}
			if !pending {
				continue
			}
			pending = false
		case key, ok := <-shortcutsIn:
			w.dismissWelcome()
			if !ok {
				keys = nil
				if w.hotkeys.current.session != nil {
					w.hotkeys.lost()
				}
				break
			}
			switch key {
			case shortcuts.ShowMainWindow:
				w.state.Visible = true
				if u == nil {
					return true
				}
			case shortcuts.ToggleConnection:
				if w.cancel != nil || w.routeJob != nil {
					w.handle(ctx, command{Action: "disconnect"})
				} else {
					w.handle(ctx, command{Action: "connect"})
				}
			}
		case a, ok := <-actions:
			w.dismissWelcome()
			if !ok {
				return false
			}
			if a.action == "QUIT" {
				close(a.ack)
				return false
			}
			if a.action != "SHOW" && a.action != "TRAY" && w.source.library != nil {
				w.enqueue(a.action, subscription.SourceLink)
			}
			show := a.action != "TRAY" && !w.state.Visible
			if show {
				w.state.Visible = true
			}
			close(a.ack)
			if u == nil && a.action != "TRAY" {
				return true
			}
			if a.action == "SHOW" && (last == 0 || canActivate) {
				// A visible window can still be behind another application,
				// even while a choice is being saved.
				activatePending = true
			} else if !show && w.choiceDone != nil {
				continue
			}
		case line, ok := <-input:
			if !ok {
				lost = true
				return true
			}
			cmd, err := profileCommand(line, last, version, stream)
			if err != nil {
				return true
			}
			if last == 0 {
				timer.Stop()
				deadline = nil
				version = cmd.Version
				canActivate = cmd.activate
				w.greeted = true
				greeted = true
				w.startupGreeting(ctx, version, attempt)
				w.greetWelcome(ctx, version, attempt)
			} else if cmd.Action != "game" && cmd.page.welcome.token == "" {
				w.dismissWelcome()
			}
			last = cmd.ID
			if cmd.Action == "quit" {
				return false
			}
			switch cmd.Action {
			case "game":
				if !w.state.Visible {
					continue
				}
				if w.runner == nil || !w.runner.SendForRun(cmd.value, scores) {
					return true
				}
				continue
			case "language", "theme", "onboarded", "pages", "routing", "protection", "startup", "telemetryrefresh", "telemetrysend", "telemetryhistory", "telemetrynext", "telemetryprev", "leaderboard", "gamename":
				w.clientCommand(ctx, cmd)
			case "sources", "closesources", "refreshsource", "cancelrefresh", "nextsource", "prevsource":
				w.browse(ctx, cmd.Action, cmd.question)
			case "diagnose", "fixport", "stoprepair", "report":
				w.repairAction(ctx, cmd.Action, cmd.question)
			case "confirm", "cancel":
				if cmd.question == 0 {
					w.handle(ctx, cmd.command)
					break
				}
				w.answer(ctx, cmd.question, cmd.Action == "confirm")
			default:
				w.handle(ctx, cmd.command)
			}
			if w.choiceDone != nil && (cmd.Action == "select" || cmd.Action == "manual" || cmd.Action == "system" || cmd.Action == "pages" || cmd.Action == "routing" || cmd.Action == "protection") {
				continue
			}
		case step := <-w.repairProgress:
			if w.result.view.Status != "stopping" {
				w.applyRepairProgress(step)
			}
		case r := <-w.repaired:
			w.finishRepair(r)
		case <-refresh:
			w.refresh = nil
			w.startDue(ctx)
		case result := <-w.importDone:
			w.finishImport(ctx, result)
		case result := <-w.choiceDone:
			if w.finishStandReconnect(ctx, result) || w.routePreflight(ctx, result.err) {
				break
			}
			w.finishChoice(result)
			w.routeSaved(ctx, result.err)
			w.protectionSaved(result.err)
			if result.sourcesChanged {
				w.scheduleAfterCommit(ctx, result.removed)
			} else if w.stand != nil && result.err == nil {
				// A choice or port edit can advance the library revision
				// without replacing the roster. Recheck that exact roster.
				w.reconcileEligibility(ctx)
			}
			if result.request != nil && result.err == nil {
				// A reply can immediately end this run. Finish the owner-side
				// roster read first so shutdown cannot interrupt its transaction.
				result.request.done <- true
			}
		case s := <-w.updates:
			w.progress(s)
		case err := <-w.finished:
			w.finish(err)
			w.routeStopped(ctx)
		}
		// Some settings commits replace the revision without refreshing
		// sources. A peer may only use evidence from its own revision.
		if p := w.peer; p != nil && p.revision != 0 && p.revision != w.list.generation {
			p.cancel()
		}
		w.presentNext()
		if last != 0 {
			if delivery.done != nil {
				pending = true
				continue
			}
			// Arm before projecting a new roster or newly shown window.
			// A deadline crossed during frame delivery will queue a fresh view.
			w.browser.frameTime = time.Now()
			w.browser.planTimer(version == profileProtocol && w.state.Visible, w.browser.frameTime)
			lines, err := w.frames(version)
			w.browser.frameTime = time.Time{}
			if err != nil {
				return true
			}
			// Bind the request to the final commit, after any full-list retry.
			if activatePending && canActivate && w.state.Visible && w.state.Revision > 0 {
				lines = append(lines, `{"activate":`+strconv.FormatUint(w.state.Revision, 10)+`}`)
			}
			activatePending = false
			delivery = sendProfileFrames(u.output, lines)
			timer.Reset(delivery.limit(runtime.GOOS))
			deadline = timer.C
		}
	}
}

// RunProfileWindow owns the connection across renderer replacements. The
// caller retains the verified snapshot until this returns. A secondary
// activation can forward SHOW, TRAY or QUIT without reopening the data.
func RunProfileWindow(ctx context.Context, action string, source ProfileSource) error {
	if action != "SHOW" && action != "TRAY" && action != "QUIT" && (source.library == nil || !validAction(action)) {
		return errProfileData
	}
	dir, err := privateDirFor("crown-profile-owner")
	if err != nil {
		return errProfileData
	}
	owner, err := claim(dir, action)
	if err != nil || owner == nil {
		return err
	}
	defer owner.close()
	return runOwnedWindow(ctx, owner, action, source)
}

func runOwnedWindow(ctx context.Context, owner *owner, action string, source ProfileSource) error {
	if source.DB == nil || (source.Settings == nil && source.library == nil) || source.Probe == nil {
		return errProfileData
	}
	exe, err := os.Executable()
	if err != nil {
		return errUI
	}
	list, err := source.load(ctx, nil)
	if err != nil {
		return err
	}
	w := profileWindow{list: list, source: source}
	if err = w.openClient(ctx); err != nil {
		return err
	}
	defer w.closeClient()
	if w.stand != nil && w.source.library.standCrashEpoch != 0 {
		defer w.coordinatorExit(ctx, time.Now())
	}
	defer w.stopChoice()
	defer w.stopImport()
	w.scheduleRefresh(ctx)
	w.idle()
	w.state.Visible = action != "TRAY"
	w.prepareStartup(action)
	if action != "SHOW" && action != "TRAY" {
		w.enqueue(action, subscription.SourceLink)
	}
	defer func() {
		if w.cancel != nil {
			w.cancel()
			<-w.finished
		}
	}()
	w.hotkeys.open(ctx, source, shortcuts.Supported(), func(settings map[string]string) (hotkeySession, map[shortcuts.Action]error) {
		return shortcuts.Start(settings)
	})
	defer w.hotkeys.close()
	if w.hotkeys.current.view.Revision == "" && w.hotkeys.current.view.Error != "" {
		w.state.Error = "Не удалось зарегистрировать горячие клавиши."
	}
	actions := make(chan activation)
	guardFile := w.prepareWelcome(ctx, action)
	defer w.dismissWelcome()
	go owner.acceptWithGuard(actions, w.welcome.guard)
	for attempt := 0; ; attempt++ {
		if attempt >= 3 {
			log.Print("profile window awaiting manual activation")
			if !w.serve(ctx, nil, actions, nil, attempt) {
				return nil
			}
		}
		var args []string
		if w.source.library != nil || needsProfileStream(w.list.rows) {
			args = append(args, "--catalog-stream")
		}
		u, err := launchProfileUI(filepath.Dir(exe), guardFile, w.clientCrashFolder() != nil, args...)
		if guardFile != nil {
			guardFile.Close()
			guardFile = nil
		}
		if err != nil {
			if attempt == 0 {
				return errUI
			}
			continue
		}
		if !w.serve(ctx, u, actions, nil, attempt) {
			return nil
		}
		w.state.Visible = true
	}
}
