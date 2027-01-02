package desktop

import (
	"context"
	"crypto/sha256"
	jsonv2 "encoding/json/v2"
	"math"
	"time"

	"ThroneCore/crown/subscription"
)

// A deadline is bound to the committed group and exact URL. Keep no
// subscription URL in the timer state. A recycled ID cannot inherit a delay.
type refreshIdentity struct {
	id  int64
	url [sha256.Size]byte
}

type refreshDeadline struct {
	source refreshIdentity
	at     time.Time
}

const (
	refreshFailedMessage     = "Не удалось обновить подписку. Список серверов сохранён."
	refreshTimeoutMessage    = "Время ожидания ответа истекло. Список серверов сохранён."
	refreshIncompleteMessage = "Получен неполный ответ. Список серверов сохранён."
)

// A failed refresh can still commit a notice and a retry deadline.
// Keep its source separate from both the selected server and last success.
type refreshProblem struct {
	revision, group int64
	records         [sha256.Size]byte
	failure         subscription.FailureKind
}

// A confirmation has one owner. A second input must never replace a prompt
// the user is about to confirm. Only the sanitized label crosses the pipe.
type profileImports struct {
	problem        *refreshProblem
	failedAttempts int64
	addition       *importAddition
	reportImport   bool // only the renderer that approved this worker can receive its result
	lastFetch      *committedFetch
	batch          refreshBatch
	profileInbox
	browser      sourceBrowser
	pending      *subscription.Plan
	importCancel context.CancelFunc
	importDone   <-chan importResult
	refresh      <-chan time.Time
	due          int64
	deadlines    []refreshDeadline
	retryAt      map[refreshIdentity]time.Time
}

type importResult struct {
	problem   *refreshProblem
	addition  *importAddition
	fetch     *committedFetch
	batch     *batchGuard
	list      profileList
	notice    string
	err       error
	cancelled bool
	automatic bool
	refresh   *standRefresh
}

func (w *profileWindow) lockedRows() bool {
	return w.repaired != nil || w.cancel != nil || w.pending != nil || w.importDone != nil || !w.source.canSave() || w.restoreRequired()
}

// Keep a due timer pending while the owner is locked. Consuming it here
// would either lose the refresh or spin on an overdue subscription.
func (w *profileWindow) refreshTimer(greeted bool) <-chan time.Time {
	if !greeted || w.choiceDone != nil || w.lockedRows() || w.preferences.current.RefreshHours != w.preferences.desired.RefreshHours {
		return nil
	}
	return w.refresh
}

func (w *profileWindow) importCommand(ctx context.Context, c command) bool {
	switch c.Action {
	case "import":
		// Multiple user-selected files or QR results arrive as distinct
		// plans. Keep the first prompt and bind each answer to its own ID.
		if w.repaired != nil || w.cancel != nil || w.importDone != nil || w.choiceDone != nil || w.restoreRequired() {
			return true
		}
		w.enqueue(c.URL, subscription.SourceText)
		return true
	case "confirm":
		return true // Unbound answers cannot approve a queued link.
	case "cancel", "disconnect":
		if w.pending != nil {
			return true
		}
		if w.importCancel != nil {
			w.state.Phase = "stopping"
			w.importCancel()
			return true
		}
	case "connect", "select":
		return w.pending != nil || w.importDone != nil
	}
	return false
}

func (w *profileWindow) beginImport(ctx context.Context, plan subscription.Plan, id int64) {
	w.batch.view = batchView{}
	w.startImport(ctx, plan, id, nil)
}

func (w *profileWindow) startImport(ctx context.Context, plan subscription.Plan, id int64, guard *batchGuard) {
	w.result = repairResult{}
	var op context.Context
	var cancel context.CancelFunc
	if guard == nil {
		op, cancel = context.WithCancel(ctx)
	} else {
		op, cancel = context.WithTimeout(ctx, w.source.batchTimeout())
	}
	w.importCancel = cancel
	w.state.Phase, w.state.Error = "importing", ""
	w.problem, w.addition, w.reportImport = nil, nil, id == 0 && guard == nil
	w.launchImport(op, plan, id, guard, w.beginRequest(plan, id, guard))
}

func (w *profileWindow) launchImport(op context.Context, plan subscription.Plan, id int64, guard *batchGuard, run requestRun) {
	done := make(chan importResult, 1)
	w.importDone = done
	src, prior := w.source, w.list
	go func() {
		next, notice, err := src.importBound(op, prior, plan, id, guard, &run)
		done <- importResult{
			problem: run.problem, batch: guard, list: next, notice: notice, err: err, cancelled: op.Err() != nil,
			automatic: run.origin == scheduledRefresh, fetch: run.result, addition: run.addition, refresh: run.refresh,
		}
	}()
}

func deviceRefusalMessage(notice string) string {
	switch notice {
	case subscription.NoticeDeviceBlocked:
		return "Поставщик заблокировал это устройство."
	case subscription.NoticeDeviceRequired:
		return "Поставщик требует идентификатор устройства (HWID)."
	}
	return ""
}

func (w *profileWindow) finishImport(ctx context.Context, r importResult) {
	approved := w.reportImport
	report := approved && r.list.generation == w.list.generation+1
	w.reportImport = false
	b := &w.browser
	manual := b.running != 0
	if manual {
		b.running, b.stopping, b.offer = 0, false, nil
	}
	w.importCancel()
	w.importDone, w.importCancel, w.fetching = nil, nil, ""
	if r.refresh != nil && r.err != nil {
		// A refusal is not an import failure. Keep the existing deadlines.
		if w.state.Phase == "stopping" {
			w.idle()
		}
		w.reconcileEligibility(ctx)
		r.refresh.request.done <- false
		return
	}
	refusal := deviceRefusalMessage(r.notice)
	if r.err != nil && r.addition != nil && r.addition.failed && (w.runner != nil || refusal != "") {
		// No commit and no retry. Keep the existing selection, refresh
		// deadlines and peer. Honor cancellation even after the worker finishes.
		stopping := w.state.Phase == "stopping"
		w.idle()
		if !approved || stopping || r.cancelled || ctx.Err() != nil || w.restoreRequired() || w.failedAttempts == math.MaxInt64 {
			return
		}
		if _, ok := w.verifiedSubscriptionGroups(ctx); ok && ctx.Err() == nil {
			if refusal != "" {
				if r.addition.revision == w.list.generation && r.addition.records == w.batch.roster.records {
					w.state.Phase, w.state.Error = "failed", refusal
				}
				return
			}
			w.failedAttempts++
			w.addition = r.addition
		}
		return
	}
	if r.err != nil {
		w.reconcileEligibility(ctx)
	} else {
		w.lastFetch = r.fetch
		w.list = r.list
		// A cancellation can race the result channel after the SQL commit.
		if r.cancelled || ctx.Err() != nil || w.state.Phase == "stopping" {
			w.lastFetch = nil
			w.list.requestIdentities = nil
		}
	}
	stopping := w.state.Phase == "stopping"
	w.idle()
	if r.refresh != nil {
		// Qt uses the log surface for this action. Even a failed HTTP
		// reply may have committed TriedAt and changed the next deadline.
		w.problem = nil
		w.scheduleRefresh(ctx)
		r.refresh.finish(ctx, w, stopping || r.cancelled)
		return
	}
	if w.batch.confirmed != nil {
		w.finishBatchItem(ctx, r, stopping)
		return
	}
	switch {
	case w.restoreRequired(), r.err != nil && r.cancelled:
	case r.err != nil || r.notice == subscription.NoticeFetchFailed:
		w.state.Phase, w.state.Error = "failed", refreshFailedMessage
	case refusal != "":
		w.state.Phase, w.state.Error = "failed", refusal
	case r.notice == subscription.NoticeDeviceLimit:
		w.state.Phase, w.state.Error = "failed", "Достигнут лимит устройств подписки."
	case r.notice == subscription.NoticePlaceholders:
		w.state.Phase, w.state.Error = "failed", "Провайдер прислал сообщение вместо рабочих серверов."
	case r.notice == subscription.NoticeUnsupported:
		w.state.Phase, w.state.Error = "failed", "В ответе нет серверов с поддерживаемыми настройками."
	case r.notice != "":
		w.state.Phase, w.state.Error = "failed", "В ответе подписки нет доступных серверов."
	case w.list.view.Selection.Lost != "" && !w.source.supportsSelectors():
		w.state.Phase, w.state.Error = "failed", "Выбранный сервер больше недоступен. Выберите другой сервер."
	}
	if manual && r.err != nil {
		b.outcome = "failed"
		if r.cancelled {
			b.outcome = "cancelled"
		}
		// Keep the existing automatic schedule on a manual failure.
		return
	}
	if r.automatic && r.err != nil && ctx.Err() == nil {
		// TriedAt could not advance. Reuse the pinned schedule, never
		// adopt a replacement roster from a failed transaction.
		w.armRefresh(time.Now().Add(subscription.RetryAfter))
		return
	}
	w.scheduleRefresh(ctx)
	if r.err == nil && r.notice != "" && !stopping && !r.cancelled && ctx.Err() == nil && !w.restoreRequired() {
		w.problem = r.problem
		if r.notice == subscription.NoticeFetchFailed && r.problem != nil {
			switch r.problem.failure {
			case subscription.FailTimeout:
				w.state.Error = refreshTimeoutMessage
			case subscription.FailIncomplete:
				w.state.Error = refreshIncompleteMessage
			}
		}
	}
	if report && !manual && !r.automatic && !stopping && !r.cancelled && ctx.Err() == nil && r.err == nil && r.notice == "" {
		w.addition = r.addition
	}
	if manual && r.notice == "" {
		b.outcome = "updated"
	}
}

func (w *profileWindow) stopImport() {
	if w.importDone != nil {
		w.importCancel()
		if result := <-w.importDone; result.refresh != nil {
			result.refresh.request.done <- false
		}
		w.importDone, w.importCancel, w.fetching = nil, nil, ""
	}
}

func (w *profileWindow) scheduleRefresh(ctx context.Context) {
	w.scheduleAfterCommit(ctx, nil)
}

func (w *profileWindow) scheduleAfterCommit(ctx context.Context, removed *providerCommit) {
	if removed != nil {
		w.due = 0
	}
	w.refresh = nil
	w.deadlines = nil
	w.batch.roster = nil
	w.preferences.reschedule = false
	if w.source.library == nil || ctx.Err() != nil {
		if removed != nil && w.peer != nil {
			w.peer.cancel()
		}
		return
	}
	var raw, archived []byte
	var disabled []int64
	var revision int64
	var s subscription.State
	if w.source.DB.QueryRowContext(ctx, `SELECT records, (SELECT revision FROM crown_library WHERE id=1),
 (SELECT json_group_array(id) FROM groups WHERE archive<>0)
 FROM crown_records WHERE id=1`).Scan(&raw, &revision, &archived) != nil ||
		jsonv2.Unmarshal(archived, &disabled) != nil || jsonv2.Unmarshal(raw, &s) != nil || !validLibrary(s) {
		// An unreadable roster is not a committed opt-out. Stop the peer.
		w.list.requestIdentities = nil
		w.lastFetch = nil
		w.closeTelemetryStand()
		if w.peer != nil {
			w.peer.cancel()
		}
		w.subscriptionsChanged(nil)
		w.browser.replace(nil)
		w.browser.unavailable = true
		return
	}
	w.browser.disabled = make(map[int64]bool, len(disabled))
	for _, id := range disabled {
		w.browser.disabled[id] = true
	}
	w.browser.replace(s.Groups)
	w.refreshRoster(revision, raw, s.Groups)
	for id, a := range w.list.requestIdentities {
		g := s.Group(id)
		if g == nil || g.Own || g.URL != a.request.URL || revision != w.list.generation || a.revision != revision ||
			!a.updatedAt.Equal(g.UpdatedAt) || w.browser.disabled[id] {
			w.forgetRequest(id)
		}
	}
	w.reconcileEligibility(ctx)
	w.parameterRoster(ctx, s, raw)
	w.subscriptionsChanged(s.Groups)
	if removed == nil {
		w.refreshCommittedPeer()
	} else {
		w.refreshRemovedPeer(removed)
	}
	interval := w.refreshInterval()
	prior := w.retryAt
	w.retryAt = nil
	now := time.Now()
	for _, g := range s.Groups {
		if g.Own {
			continue
		}
		key := refreshIdentity{g.ID, sha256.Sum256([]byte(g.URL))}
		// An unrelated commit, disabling a source or toggling global Off
		// must not reset an outstanding retry for that same provider.
		if until := prior[key]; until.After(now) {
			w.deferRefresh(key, until)
		}
		if interval > 0 && !w.browser.disabled[g.ID] {
			w.deadlines = append(w.deadlines, refreshDeadline{key, subscription.NextUpdate(g, interval)})
		}
	}
	w.armRefresh(time.Time{})
}

func (w *profileWindow) deferRefresh(key refreshIdentity, until time.Time) {
	if w.retryAt == nil {
		w.retryAt = make(map[refreshIdentity]time.Time)
	}
	w.retryAt[key] = until
}

// Rank by each provider's effective due time before applying the shared
// storage backoff. On a full disk this permits only one attempt per retry
// interval, but a rejected provider cannot monopolize every retry.
func (w *profileWindow) armRefresh(backoff time.Time) {
	var earliest time.Time
	var next int64
	for _, d := range w.deadlines {
		if !backoff.IsZero() && d.source.id == w.due {
			w.deferRefresh(d.source, backoff)
		}
		at := d.at
		if until := w.retryAt[d.source]; until.After(at) {
			at = until
		}
		if next == 0 || at.Before(earliest) {
			earliest, next = at, d.source.id
		}
	}
	if next != 0 {
		w.due = next
		w.refresh = time.After(max(time.Second, time.Until(earliest), time.Until(backoff)))
	}
}

func (w *profileWindow) startDue(ctx context.Context) {
	w.beginImport(ctx, subscription.Plan{}, w.due)
}
