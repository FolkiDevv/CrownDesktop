package telemetryclient

import (
	"context"
	"encoding/json"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"sync"
	"time"

	"ThroneCore/crown/api"
	"ThroneCore/crown/desktop/game"
	desktop "ThroneCore/crown/desktop/telemetry"
	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
)

// Options are private owner inputs, never decoded from renderer data. The
// zero value is the normal preview. A stand needs a separately built pair
// of binaries with identical linked values and an isolated synthetic store.
type Options struct {
	IsolatedStand bool
	Call          Call
	// Crash is a separate private stand transport for pending crash reports.
	Crash Call
	// Remote is an independent opt-in for the private synthetic stand.
	Remote        *RemoteOptions
	Files         desktop.Files
	Device        telemetry.Device
	Subscriptions []telemetry.Subscription
	// LastLog comes from the owner's private settings. Keep the two keys
	// together when consuming Receipt() after a Changed notification.
	LastLog Receipt
	// Collect supplies the newest log bytes AND all profile configurations for
	// the core's redactor. On incomplete coverage it must return an error.
	Collect func(context.Context) ([]byte, []string, error)
}

// View is a bounded display projection. Never include URLs, HWIDs, change
// identifiers, unfiltered settings, raw logs or transport errors here.
type View struct {
	Mode         string `json:"mode"`
	Delivered    string `json:"delivered,omitempty"`
	Waiting      int32  `json:"waiting,omitempty"`
	Failed       string `json:"failed,omitempty"`
	Failure      string `json:"failure,omitempty"`
	Pending      bool   `json:"pending,omitempty"`
	CanRefresh   bool   `json:"can_refresh,omitempty"`
	CanSend      bool   `json:"can_send,omitempty"`
	Send         string `json:"send,omitempty"`
	Number       string `json:"number,omitempty"`
	Sent         string `json:"sent,omitempty"`
	HistoryError bool   `json:"history_error,omitempty"`
	Count        int    `json:"count,omitempty"`
	Position     int    `json:"position,omitempty"`
	Entry        *Entry `json:"entry,omitempty"`
	Alert        *Alert `json:"alert,omitempty"`
	Runner       bool   `json:"runner"`
	Board        *Board `json:"board,omitempty"`
	BoardState   string `json:"board_state"`
}

type Board struct {
	Top  []Score `json:"top"`
	Name string  `json:"name"`
	Best int32   `json:"best"`
	Rank int64   `json:"rank"`
}
type Score struct {
	Name  string `json:"name"`
	Score int32  `json:"score"`
}

type change struct {
	saved chan struct{}
	epoch uint64
	subs  []telemetry.Subscription
}

type Client struct {
	ctx     context.Context
	cancel  context.CancelFunc
	core    *core
	crash   Call
	service *desktop.Service
	changed chan struct{}
	refresh chan struct{}
	grants  chan struct{}
	updates chan change
	wg      sync.WaitGroup

	mu           sync.Mutex
	view         View
	ranking      game.Ranking
	scores       chan int
	epoch        uint64
	consent      context.Context
	revoke       context.CancelFunc
	receipt      receiptState
	files        desktop.Files
	hashes       []string
	recording    bool
	dropStamp    bool
	pendingStamp stamp
	reading      context.CancelFunc
	collect      func(context.Context) ([]byte, []string, error)

	// The client loop mirrors the journal under mu for orderly shutdown.
	withdrawing         bool
	stopAfterWithdrawal bool

	// A user can open history before there is a row to display.
	history       []*api.TelemetryRemoteHistoryEntry
	historyOpen   bool
	historyTarget string
	alertID       string
	alertSeq      int
	noticeIDs     []string
}

var setup sync.Once

func New(ctx context.Context, o Options) *Client {
	setup.Do(telemetry.Setup)
	return newClient(ctx, o, telemetry.Std().Config())
}

func mode(name string) View { return View{Mode: name, BoardState: "off"} }

func newClient(parent context.Context, o Options, config telemetry.Config) *Client {
	ctx, cancel := context.WithCancel(parent)
	c := &Client{ctx: ctx, cancel: cancel, changed: make(chan struct{}, 1), refresh: make(chan struct{}, 1),
		updates: make(chan change, 8), view: mode("unconfigured")}
	if !config.Configured() {
		return c
	}
	c.view = mode("blocked")
	u, err := url.Parse(config.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || !o.IsolatedStand || o.Files == nil || o.Call == nil || len(config.DomainHashes) == 0 || ctx.Err() != nil {
		return c
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.IsLoopback() {
		return c
	}
	c.core = &core{ctx: ctx, call: o.Call, ready: make(chan struct{})}
	if o.Remote != nil {
		remoteOptions := *o.Remote
		o.Remote = &remoteOptions
		c.grants = make(chan struct{}, 1)
	}
	c.crash = o.Crash
	c.collect = o.Collect
	c.files = o.Files
	c.hashes = slices.Clone(config.DomainHashes)
	if supportNumber.MatchString(o.LastLog.Number) {
		c.receipt.last = o.LastLog
	}
	c.view = mode("loading")
	o.Subscriptions = slices.Clone(o.Subscriptions)
	c.wg.Go(func() { c.run(o, config.DomainHashes) })
	return c
}

func (c *Client) Changed() <-chan struct{} { return c.changed }

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// View is immutable after publication, including its entry and scoreboard.
func (c *Client) View() View {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx.Err() != nil {
		return mode("unavailable")
	}
	// A live poll can recover from a failed read or save. A stopped
	// client uses the same mode but cannot process another refresh.
	view := c.view
	view.CanRefresh = view.Mode == "unavailable" && c.core != nil
	return view
}

func (c *Client) Close() {
	c.cancel()
	c.mu.Lock()
	c.reset()
	c.mu.Unlock()
	c.wg.Wait()
}

func (c *Client) reset() {
	if c.revoke != nil {
		c.revoke()
		c.revoke = nil
		c.consent = nil
	}
	c.ranking = game.Ranking{}
	c.pendingStamp = stamp{}
	c.scores = nil
	c.history = nil
	c.historyOpen = false
	c.historyTarget = ""
	c.alertID = ""
	c.noticeIDs = nil
	c.view = mode("loading")
}

// Registered reports a completed first device call on this live client.
// An accepted transport alone must not prolong startup during shutdown.
func (c *Client) Registered() bool {
	if c.core == nil || c.ctx.Err() != nil {
		return false
	}
	select {
	case <-c.core.ready:
		return true
	default:
		return false
	}
}

// StopAfterWithdrawal lets a closing owner wait on Done for a withdrawal
// already in progress. Never start a transition or admit the deferred rejoin.
// The owner must cancel the peer if it loses authority or the wait expires.
func (c *Client) StopAfterWithdrawal() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.withdrawing || c.ctx.Err() != nil {
		return false
	}
	c.stopAfterWithdrawal = true
	return true
}

// Revoke synchronously, including on an off/on cycle with identical pairs.
// Never coalesce a removal into a later addition.
// The optional wait ends at the local export and consent fence for this
// exact change, before history. It never indicates delivery. A caller must
// also bound its wait and observe Done, as an update can be superseded.
func (c *Client) SubscriptionsChanged(subs []telemetry.Subscription) <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.core == nil || c.ctx.Err() != nil || c.stopAfterWithdrawal {
		return nil
	}
	// This is an explicit roster change. A temporary off status from
	// the same device still follows receiptState.observe.
	c.receipt = receiptState{}
	c.epoch++
	if c.reading != nil {
		c.reading()
	}
	c.reset()
	saved := make(chan struct{}, 1)
	select {
	case c.updates <- change{epoch: c.epoch, subs: slices.Clone(subs), saved: saved}:
	default:
		c.cancel()
	}
	signal(c.changed)
	return saved
}

func (c *Client) run(o Options, hashes []string) {
	defer func() { c.cancel(); signal(c.changed) }()
	journal := &c.core.journal
	journal.files, journal.hashes = o.Files, hashes
	if journal.open() != nil {
		return
	}
	current := change{subs: o.Subscriptions}
	var deferred *change
	// Service asks for the first roster after RestoreState returns, before
	// ready hands current back to this loop. An empty first roster may
	// leave a later grant and its withdrawal in the queue. Check again
	// before enabling from inactive. Never skip a withdrawal for rejoin.
	subscriptions := func() []telemetry.Subscription {
		if current.epoch == 0 || journal.phase == inactive {
			c.mu.Lock()
			defer c.mu.Unlock()
			for len(c.updates) != 0 && slices.ContainsFunc(current.subs, func(s telemetry.Subscription) bool {
				return telemetry.IsOwn(s.URL, hashes)
			}) {
				current = <-c.updates
			}
		}
		return current.subs
	}
	options := desktop.Options{Files: o.Files, Device: o.Device, Subscriptions: subscriptions}
	var peer desktop.Core = c.core
	if o.Remote != nil {
		session := &remoteSession{core: c.core, client: c, options: *o.Remote}
		peer, options.Applier, options.Notify = session, session, session.notify
	}
	service, err := desktop.New(options)
	if err != nil {
		return
	}
	// Published before SetDevice closes core.ready. Keep a single writer
	// for the registration and every subsequent immediate export.
	c.service = service
	c.wg.Go(func() { defer c.cancel(); _ = service.Run(c.ctx, peer) })
	select {
	case <-c.ctx.Done():
		return
	case <-c.core.ready:
	}
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	off := false
	pairs := telemetry.Identities(o.Subscriptions, hashes)
	var epoch uint64
	for {
		// Invalidate the previous marker before publishing a different
		// eligible roster, even on a direct enabled-to-enabled switch.
		if epoch != current.epoch {
			next := telemetry.Identities(current.subs, hashes)
			if !slices.Equal(pairs, next) {
				c.forgetSnapshot()
			}
			epoch, pairs = current.epoch, next
		}
		mode := c.read(current, hashes, service)
		if c.ctx.Err() != nil {
			return
		}
		if mode == "farewell" || mode == "off" {
			if !off {
				c.forgetSnapshot()
			}
			off = true
		} else {
			off = false
		}
		// A rapid rejoin may cancel the read for the removal. Keep the
		// revoked roster until its post-transition export is durable.
		// Only then may the core apply its normal rejoin policy.
		if deferred != nil && journal.phase != revoking {
			current, deferred = *deferred, nil
		} else {
			select {
			case <-c.ctx.Done():
				return
			case <-c.refresh:
				continue
			case <-tick.C:
				continue
			case next := <-c.updates:
				if journal.phase == revoking {
					current.epoch = next.epoch
					deferred = &next
					continue
				}
				current = next
			}
		}
		if service.DeviceChanged() != nil {
			return
		}
	}
}

func (c *Client) read(current change, hashes []string, service *desktop.Service) string {
	c.mu.Lock()
	// Only the client loop reads the journal. Keep the pending withdrawal
	// visible through canceled reads while the roster changes underneath it.
	c.withdrawing = c.core.journal.phase == revoking
	if current.epoch != c.epoch {
		c.mu.Unlock()
		return ""
	}
	ctx, cancel := context.WithCancel(c.ctx)
	c.reading = cancel
	previous := c.view.Mode
	c.mu.Unlock()
	defer cancel()
	status, err := c.core.status(ctx)
	next := mode("unavailable")
	if err == nil && !(status.Enabled && status.Farewell) && status.PendingEvents >= 0 {
		own := slices.ContainsFunc(current.subs, func(s telemetry.Subscription) bool { return telemetry.IsOwn(s.URL, hashes) })
		switch {
		case status.Enabled != own:
			next = mode("blocked")
		case status.Farewell:
			next = mode("farewell")
		case status.Enabled:
			next = mode("enabled")
		default:
			next = mode("off")
		}
		// The background export can lag a completed farewell. Persist each
		// transition before publishing it, including a new roster while enabled.
		// Never hold the owner lock over IPC or disk. An unavailable view will
		// retry on the next poll, without registering the device a second time.
		if next.Mode != "blocked" && next.Mode != previous {
			if service.SaveNow(ctx) != nil || c.core.journal.saved(next.Mode) != nil {
				next = mode("unavailable")
			} else {
				c.mu.Lock()
				c.withdrawing = false
				if c.stopAfterWithdrawal {
					c.cancel()
				}
				c.mu.Unlock()
				if current.saved != nil {
					signal(current.saved)
				}
			}
		}
	}
	history, herr := c.core.history(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil || current.epoch != c.epoch {
		return ""
	}
	before := c.view
	opened := c.historyOpen
	if next.Mode == "unavailable" {
		c.reset()
		c.view = next
	} else {
		if next.Mode == "enabled" {
			if c.consent == nil {
				c.consent, c.revoke = context.WithCancel(c.ctx)
			}
			next.Runner = len(telemetry.Identities(current.subs, hashes)) != 0
			next.Send = before.Send
			next.CanSend = next.Runner && c.collect != nil && next.Send != "busy" && next.Send != "unavailable"
			if next.Runner {
				next.Alert = before.Alert
				if c.scores == nil {
					c.scores = make(chan int)
					// The initial export and journal are durable before this grant.
					signal(c.grants)
				}
				next.Board, next.BoardState = before.Board, before.BoardState
				if next.BoardState == "off" {
					next.BoardState = "idle"
				}
			}
		}
		if next.Mode != "enabled" {
			c.reset()
		}
		if next.Mode == "enabled" || next.Mode == "farewell" {
			next.Waiting = status.PendingEvents
			next.Pending = status.LogPending
			next.Delivered = localTime(status.LastDeliveryT)
			if status.LastFailureT >= status.LastDeliveryT && status.LastFailureT > 0 {
				next.Failed = localTime(status.LastFailureT)
				switch status.LastFailureKind {
				case sender.OutcomeNoNetwork, sender.OutcomeRejected, sender.OutcomeWaiting, sender.OutcomeUnreachable:
					next.Failure = status.LastFailureKind
				default:
					next.Failure = "unknown"
				}
			}
			next.Number, next.Sent = c.receipt.last.Number, localTime(c.receipt.last.At)
		}
		c.view = next
	}
	forgot := c.receipt.observe(c.view.Mode, time.Now())
	c.view.HistoryError = herr != nil
	if herr != nil || next.Mode == "blocked" || next.Mode == "unavailable" {
		history = nil
	}
	c.history = history[:min(len(history), remote.MaxRows)]
	c.view.Count = len(c.history)
	// Inactive polls also reset optional work. Preserve an explicit open
	// only within the same mode or as an existing farewell finishes.
	c.historyOpen = opened && (before.Mode == next.Mode || before.Mode == "farewell" && next.Mode == "off")
	c.page(before.Position)
	// Polling an unchanged page must not keep waking the UI.
	if before.Entry != nil && c.view.Entry != nil && before.Entry.When == c.view.Entry.When && before.Entry.Status == c.view.Entry.Status && slices.Equal(before.Entry.Lines, c.view.Entry.Lines) {
		c.view.Entry = before.Entry
	}
	if c.view != before || forgot {
		signal(c.changed)
	}
	return c.view.Mode
}

func localTime(ms int64) string {
	t := time.UnixMilli(ms)
	if ms <= 0 || t.Year() > 9999 {
		return ""
	}
	return t.Format("2006-01-02 15:04")
}

func (c *Client) page(index int) {
	if !c.historyOpen || len(c.history) == 0 {
		return
	}
	// A notice may arrive before the first history read containing its
	// row. Keep following the ID across inserts until explicit navigation.
	if c.historyTarget != "" {
		index = 0
		for i, row := range c.history {
			if row.GetChangeId() == c.historyTarget {
				index = i + 1
				break
			}
		}
		if index == 0 {
			// A stale read may contain only unrelated changes.
			c.view.Position, c.view.Entry = 0, nil
			return
		}
	}
	index = max(1, min(index, len(c.history)))
	c.view.Position = index
	c.view.Entry = project(c.history[index-1])
}

var nickname = regexp.MustCompile(`^[A-Za-zА-Яа-яЁё0-9_-]{2,16}$`)
var supportNumber = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func checkedBoard(b *api.TelemetryRunnerBoard) (*Board, error) {
	if len(b.Top) > 10 || len(b.Top) != len(b.Nicknames) || b.Best < 0 || b.Best > sender.MaxRunnerScore || b.Rank < 0 || (b.Rank == 0) != (b.Best == 0) || (b.Nickname != "" || b.Best > 0) && !nickname.MatchString(b.Nickname) {
		return nil, errBlocked
	}
	board := &Board{Name: b.Nickname, Best: b.Best, Rank: b.Rank, Top: make([]Score, len(b.Top))}
	for i, n := range b.Top {
		if n < 1 || n > sender.MaxRunnerScore || i > 0 && n > b.Top[i-1] || !nickname.MatchString(b.Nicknames[i]) {
			return nil, errBlocked
		}
		board.Top[i] = Score{b.Nicknames[i], n}
	}
	return board, nil
}

// RemoteConsent identifies one uninterrupted registration. It is
// cancelled synchronously on roster changes, including a rapid rejoin.
// A request bound to an earlier consent cannot follow the replacement.
func (c *Client) RemoteConsent() context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.remoteConsentLocked()
}

func (c *Client) remoteConsentLocked() context.Context {
	if c.consent == nil || c.consent.Err() != nil || c.view.Mode != "enabled" || c.scores == nil || c.withdrawing || c.stopAfterWithdrawal {
		return nil
	}
	return c.consent
}

// ConfirmRemote runs on the service worker. Consult the private core
// again before handing a change to the owner, even between status polls.
func (c *Client) ConfirmRemote(consent context.Context) bool {
	return consent != nil && consent == c.RemoteConsent() && c.authorized(consent) && consent == c.RemoteConsent()
}

// RunScores returns a new destination for each consent, nil while off.
// An unbuffered send may already have been selected during revocation.
// Recheck the channel under the same lock as ranking admission.
func (c *Client) RunScores() chan int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx.Err() != nil {
		return nil
	}
	return c.scores
}

func (c *Client) FinishedRun(scores <-chan int, score int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if scores != nil && scores == c.scores && score > 0 && score <= sender.MaxRunnerScore {
		c.beginRank(int32(score), "")
	}
}

// The renderer can only request a read or a nickname change.
func (c *Client) Command(action string, value json.RawMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx.Err() != nil || c.core == nil {
		return
	}
	if action != "gamescore" && action != "gamename" && len(value) != 0 {
		return
	}
	consent := c.consent
	switch action {
	case "telemetryrefresh":
		signal(c.refresh)
		return
	case "telemetryhistory":
		c.historyOpen = c.view.Mode == "enabled" || c.view.Mode == "farewell" || c.view.Mode == "off"
		c.historyTarget, c.alertID = c.alertID, ""
		c.view.Alert = nil
		c.page(1)
		signal(c.refresh)
	case "telemetrynext":
		c.historyTarget = ""
		c.page(c.view.Position + 1)
	case "telemetryprev":
		c.historyTarget = ""
		c.page(c.view.Position - 1)
	case "telemetrysend":
		if consent == nil || !c.view.CanSend {
			return
		}
		c.view.CanSend = false
		c.view.Send = "busy"
		c.wg.Go(func() { c.send(consent) })
	case "gamescore", "leaderboard", "gamename":
		var score int32
		var name string
		if action == "gamescore" && (json.Unmarshal(value, &score) != nil || score < 1 || score > sender.MaxRunnerScore) {
			return
		}
		if action == "gamename" && (len(value) > 128 || json.Unmarshal(value, &name) != nil || !nickname.MatchString(name)) {
			return
		}
		c.beginRank(score, name)
		return
	default:
		return
	}
	signal(c.changed)
}

// Caller holds c.mu, including the check of the originating run.
func (c *Client) beginRank(score int32, name string) {
	consent := c.consent
	if consent == nil || consent.Err() != nil || !c.view.Runner || !c.ranking.Begin(score) {
		return
	}
	c.view.BoardState = "busy"
	c.wg.Go(func() { c.rank(consent, score, name) })
	signal(c.changed)
}

// A core may have revoked eligibility between polls. Forget pending
// work before asking for a fresh view. Never revoke a newer consent.
func (c *Client) authorized(consent context.Context) bool {
	status, err := c.core.status(consent)
	if consent.Err() != nil {
		return false
	}
	if err == nil && status.Enabled && !status.Farewell {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.consent == consent {
		if c.reading != nil {
			c.reading()
		}
		c.reset()
		c.view = mode("unavailable")
		signal(c.changed)
		signal(c.refresh)
	}
	return false
}

// One worker per consent. A read or rename cannot replace a finished
// score, and the reply preceding a coalesced score is never published.
func (c *Client) rank(consent context.Context, score int32, name string) {
	for {
		if !c.authorized(consent) {
			return
		}
		board, err := c.core.runner(consent, score, name)
		c.mu.Lock()
		if consent.Err() != nil || c.consent != consent {
			c.mu.Unlock()
			return
		}
		if next := c.ranking.Complete(); next > 0 {
			c.ranking.Begin(next)
			score, name = next, ""
			c.mu.Unlock()
			continue
		}
		if err != nil || board == nil || name != "" && board.Name != name {
			c.view.Board = nil
			c.view.BoardState = "failed"
		} else {
			c.view.Board = board
			c.view.BoardState = "ready"
		}
		signal(c.changed)
		c.mu.Unlock()
		return
	}
}

func (c *Client) send(consent context.Context) {
	if !c.authorized(consent) {
		return
	}
	ctx, cancel := context.WithTimeout(consent, 2*time.Minute)
	defer cancel()
	log, profiles, err := c.collect(ctx)
	var result sender.LogResult
	if err == nil && ctx.Err() == nil {
		result, err = c.core.SendLog(ctx, sender.LogRequest{Reason: "button", Log: log, Profiles: profiles})
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if consent.Err() != nil {
		return
	}
	c.view.Send = "failed"
	if err == nil {
		switch result.Outcome {
		case sender.LogSent:
			if supportNumber.MatchString(result.Number) {
				c.view.Number = result.Number
				c.receipt.last = Receipt{Number: result.Number, At: time.Now().UnixMilli()}
				c.view.Sent = localTime(c.receipt.last.At)
				c.view.Send = sender.LogSent
			} else {
				c.view.Send = sender.LogQueued
			}
		case sender.LogQueued, sender.LogRejected, sender.LogUnavailable:
			c.view.Send = result.Outcome
		}
	}
	c.view.CanSend = c.view.Send != sender.LogUnavailable
	signal(c.changed)
	signal(c.refresh)
}
