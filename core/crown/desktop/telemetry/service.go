package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"sort"
	"sync"
	"time"

	ctel "ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
	"ThroneCore/crown/telemetry/sender"
)

// Applier applies an Удалённое изменение through the same Go services that serve the UI: the settings, the server
// choice, the reconnect, the subscription update and «Починка». The ledger records each call before and after it.
type Applier interface {
	// ApplySettings writes the settings of a change (an object of the change's keys, remote.Settings.Keys) as the
	// settings screen does; a running VPN reconnects once. unapplied are key:reason of the settings not applied.
	ApplySettings(ctx context.Context, settings json.RawMessage) (unapplied []string, reloaded bool, err error)
	// Act runs one action other than send_log: update_subscription, reconnect, select_server (server is its
	// remote.Server), run_repair. reloaded: the settings or an action before it restarted the VPN already. The result
	// is one of remote.Result*; restarted when it restarted the VPN.
	Act(ctx context.Context, action string, server *remote.Server, reloaded bool) (result string, restarted bool, err error)
	// SupportLog is the client's log for the send_log action, and its profiles as configurations to clean.
	SupportLog(ctx context.Context) (log []byte, profiles []string, err error)
}

// Notice is what the UI needs for «Настройки изменены администратором» and the history.
type Notice struct {
	ChangeID string
	Settings json.RawMessage
	Actions  []remote.Action
	Skipped  []string
	Status   string
}

// Options of a Service.
type Options struct {
	Files   Files
	Applier Applier
	// Subscriptions are the client's subscriptions with their effective HWID, as SetDevice takes them.
	Subscriptions func() []ctel.Subscription
	Device        ctel.Device
	// Notify runs once a change was answered; notify says whether the notification is due.
	Notify func(notice Notice, notify bool)
	// Now is the wall clock (tests).
	Now func() time.Time
	// PollWait is the long poll of ExportState and RemoteChanges, at most sender.MaxRemoteWait.
	PollWait time.Duration
	// Retry is the pause before a call is tried again.
	Retry time.Duration
}

// Service is the client of telemetry, without Qt: it keeps the core's state on disk, reports the device and applies
// Удалённые изменения. One Service per data directory; Run for each core process, one at a time.
type Service struct {
	o      Options
	ledger *ledger

	mu       sync.Mutex
	inFlight map[string]bool
	// fileMu serializes state writes and the handoff between core processes.
	fileMu sync.Mutex
	active *coreRun
}

// Revisions are ordered only within one Run, even if the adapter is reused.
type coreRun struct {
	Core
	saved     int64      // last revision written successfully, under fileMu
	immediate sync.Mutex // serialize fresh exports without blocking the long poll
}

var (
	// ErrStateUnreadable: the stored state exists and cannot be read; nothing is restored or written over it.
	ErrStateUnreadable = errors.New("telemetry: the stored state cannot be read")
	errNotRestored     = errors.New("telemetry: the core has not restored the state")
)

// New makes the service; an unreadable ledger is an error (nothing may be applied without it).
func New(o Options) (*Service, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.PollWait <= 0 || o.PollWait > sender.MaxRemoteWait {
		o.PollWait = sender.MaxRemoteWait
	}
	if o.Retry <= 0 {
		o.Retry = 2 * time.Second
	}
	if o.Subscriptions == nil {
		o.Subscriptions = func() []ctel.Subscription { return nil }
	}
	l, err := loadLedger(o.Files)
	if err != nil {
		return nil, err
	}
	return &Service{o: o, ledger: l, inFlight: map[string]bool{}}, nil
}

// Run serves one core process until ctx ends or a call fails for good: the stored state first, then the device,
// then the saving of the state and the poll of Удалённые изменения. A core that went away ends ctx; the next one
// gets its own Run, which restores the state again before anything else.
func (s *Service) Run(ctx context.Context, core Core) error {
	// 1. The state.
	data, err := s.o.Files.Load(StateFile)
	switch {
	case notExist(err):
		data = nil
	case errors.Is(err, errTooLarge):
		// Not a blob of the core: the state starts empty, and the next save replaces the broken file.
		log.Printf("telemetry: the stored state is larger than a state, starting empty")
		data = nil
	case err != nil:
		return errors.Join(ErrStateUnreadable, err)
	}
	if err := core.RestoreState(data); err != nil {
		return err
	}
	run := &coreRun{Core: core, saved: -1}
	s.fileMu.Lock()
	s.active = run
	s.fileMu.Unlock()
	defer func() {
		s.fileMu.Lock()
		if s.active == run {
			s.active = nil
		}
		s.fileMu.Unlock()
	}()

	// 2. The device.
	if err := s.setDevice(core); err != nil {
		return err
	}

	// 3. The state to disk and the poll.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.saveLoop(ctx, run)
	}()
	s.pollLoop(ctx, core)
	cancel()
	wg.Wait()
	return ctx.Err()
}

// DeviceChanged reports the subscriptions again (one added, removed or its HWID changed); the core turns
// telemetry on or off by them and starts the farewell after the last own one is gone.
func (s *Service) DeviceChanged() error {
	core, err := s.restoredCore()
	if err != nil {
		return err
	}
	return s.setDevice(core)
}

func (s *Service) setDevice(core Core) error {
	_, err := core.SetDevice(s.o.Subscriptions(), s.o.Device)
	return err
}

func (s *Service) restoredCore() (*coreRun, error) {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	if s.active == nil {
		return nil, errNotRestored
	}
	return s.active, nil
}

// SaveNow persists a fresh export from the restored core. An empty or stale
// export is an error: it cannot confirm that a new claim is on disk.
func (s *Service) SaveNow(ctx context.Context) error {
	core, err := s.restoredCore()
	if err != nil {
		return err
	}
	// A claim can wake RemoteChanges before the state revision advances.
	// Serialize immediate exports from the same run so an older snapshot
	// at the same revision cannot finish after a newer immediate save.
	core.immediate.Lock()
	defer core.immediate.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	revision, data, err := core.ExportState(ctx, -1, 0)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.store(core, revision, data, true)
}

func (s *Service) save(core *coreRun, revision int64, data []byte) error {
	return s.store(core, revision, data, false)
}

func (s *Service) store(core *coreRun, revision int64, data []byte, immediate bool) error {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	if s.active != core {
		return errNotRestored
	}
	// A delayed poll must never replace a fresh save on a tie. A stale
	// or empty export cannot attest to a claim being on disk.
	if !immediate && (len(data) == 0 || revision <= core.saved) {
		return nil
	}
	if len(data) == 0 || revision < 0 || revision < core.saved {
		return errors.New("telemetry: missing or stale state")
	}
	if err := s.o.Files.Save(StateFile, data); err != nil {
		return err
	}
	core.saved = revision
	return nil
}

func (s *Service) saveLoop(ctx context.Context, core *coreRun) {
	known := int64(-1)
	for ctx.Err() == nil {
		revision, data, err := core.ExportState(ctx, known, s.o.PollWait)
		if err != nil {
			if !s.sleep(ctx) {
				return
			}
			continue
		}
		if revision == known {
			continue
		}
		if err := s.save(core, revision, data); err != nil {
			log.Printf("telemetry: the state was not written: %v", err)
			if !s.sleep(ctx) {
				return
			}
			continue
		}
		known = revision
	}
}

func (s *Service) sleep(ctx context.Context) bool {
	t := time.NewTimer(s.o.Retry)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// The sender requests one missing bundle per poll. Keep its receipt local
// to this Run: a restarted sender may have lost the bundle. Until the
// answer is accepted a new request revision can signal eviction.
type logDelivery struct {
	changeID string
	revision int64
	bundle   string
	answered bool
}

func (s *Service) pollLoop(ctx context.Context, core Core) {
	known := int64(0)
	var delivery logDelivery
	for ctx.Err() == nil {
		started := time.Now()
		reply, err := core.RemoteChanges(ctx, known, s.o.PollWait)
		if err != nil {
			if !s.sleep(ctx) {
				return
			}
			continue
		}
		known = reply.Revision
		deferLogs := false
		for _, change := range reply.Changes {
			if ctx.Err() != nil {
				return
			}
			// Only the first missing bundle was named. Do not close another
			// log request until a fresh poll, or block unrelated changes.
			if deferLogs && hasLogAction(remote.ActionsOf(change.Actions)) {
				continue
			}
			if reply.LogRequest != "" && change.ID == reply.LogRequest {
				if delivery.changeID != change.ID || !delivery.answered && delivery.revision != known {
					delivery = logDelivery{changeID: change.ID, revision: known}
				}
				s.handleChange(ctx, core, change, &delivery)
				reply.LogRequest = ""
				deferLogs = true
				continue
			}
			if delivery.changeID == change.ID && delivery.bundle != "" && !delivery.answered {
				// The sender took the bundle but the ledger write failed.
				s.handleChange(ctx, core, change, &delivery)
			} else {
				s.handle(ctx, core, change)
			}
		}
		if reply.LogRequest != "" {
			s.sendLog(ctx, core, reply.LogRequest)
		}
		// A core that answers at once every time is not polled in a tight loop.
		if time.Since(started) < time.Second/4 && !s.sleep(ctx) {
			return
		}
	}
}

func hasLogAction(actions []remote.Action) bool {
	return slices.ContainsFunc(actions, func(a remote.Action) bool { return a.Action == remote.ActionSendLog })
}

// A change without a matching bundle request replays its saved answer as is.
func (s *Service) handle(ctx context.Context, core Core, change sender.RemoteChange) {
	s.handleChange(ctx, core, change, nil)
}

func (s *Service) handleChange(ctx context.Context, core Core, change sender.RemoteChange, delivery *logDelivery) {
	s.mu.Lock()
	if s.inFlight[change.ID] {
		s.mu.Unlock()
		return
	}
	s.inFlight[change.ID] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.inFlight, change.ID)
		s.mu.Unlock()
	}()

	e, known := s.ledger.get(change.ID)
	actions := remote.ActionsOf(change.Actions)
	// A completed send_log step records what an earlier sender accepted.
	// Only a renewed request for this action authorizes replacing its bundle.
	if delivery != nil && !delivery.answered && e.Steps[remote.ActionSendLog] == remote.ResultDone && hasLogAction(actions) {
		if delivery.bundle == "" {
			id, ok := s.collectLog(ctx, core, change.ID)
			if !ok {
				return // keep the row pending until the sender takes the bundle
			}
			delivery.bundle = id
		}
		e.LogID = delivery.bundle
		if e.Answer != nil {
			e.Answer.LogID = e.LogID
		}
		if err := s.ledger.put(change.ID, e); err != nil {
			return
		}
	}
	if known && e.Answer != nil {
		s.answer(core, *e.Answer, delivery)
		return
	}
	if !known {
		// 1. The core claimed the change and moved last_n: that goes to disk before anything is applied, or a crash
		// would bring the old last_n back and let the change in again.
		if err := s.SaveNow(ctx); err != nil {
			log.Printf("telemetry: remote change %s waits, the state was not stored: %v", change.ID, err)
			return
		}
		e = entry{At: s.o.Now().UnixMilli(), Steps: map[string]string{}}
		if err := s.ledger.put(change.ID, e); err != nil {
			log.Printf("telemetry: remote change %s waits, the ledger was not stored: %v", change.ID, err)
			return
		}
	}

	// 2. The settings.
	settings := change.Settings
	if hasSettings(settings) {
		if !s.step(change.ID, &e, stepSettings, func() (string, error) {
			unapplied, reloaded, err := s.o.Applier.ApplySettings(ctx, settings)
			if err != nil {
				return "", err
			}
			e.Unapplied, e.Reloaded = append(e.Unapplied, unapplied...), e.Reloaded || reloaded
			return remote.ResultDone, nil
		}) {
			return
		}
	}

	// 3. The actions in their order.
	for _, a := range actions {
		action := a
		if !s.step(change.ID, &e, action.Action, func() (string, error) {
			if action.Action == remote.ActionSendLog {
				id, ok := s.collectLog(ctx, core, change.ID)
				if !ok {
					return remote.ResultUnavailable, nil
				}
				e.LogID = id
				if delivery != nil {
					delivery.bundle = id
				}
				return remote.ResultDone, nil
			}
			result, restarted, err := s.o.Applier.Act(ctx, action.Action, action.Server, e.Reloaded)
			if err != nil {
				return "", err
			}
			e.Reloaded = e.Reloaded || restarted
			return result, nil
		}) {
			return
		}
	}

	// 4. The answer, then the notice.
	results := map[string]string{}
	for _, a := range actions {
		results[a.Action] = e.Steps[a.Action]
	}
	unapplied := slices.Clone(e.Unapplied)
	if e.Steps[stepSettings] == remote.ResultUnavailable {
		unapplied = append(unapplied, settingKeys(settings, remote.ResultUnavailable)...)
	}
	status, skipped := remote.Outcome(unapplied, results)
	result := sender.RemoteResult{ChangeID: change.ID, Status: status, Skipped: skipped, LogID: e.LogID}
	e.Answer = &result
	if err := s.ledger.put(change.ID, e); err != nil {
		log.Printf("telemetry: remote change %s: the answer was not stored: %v", change.ID, err)
		return
	}
	s.answer(core, result, delivery)
	if s.o.Notify != nil {
		s.o.Notify(Notice{ChangeID: change.ID, Settings: settings, Actions: actions, Skipped: skipped, Status: status},
			remote.Notifies(settingKeys(settings, ""), actions))
	}
}

// step runs one step at most once: stepStarted goes to the ledger first, the result after. A step found started
// (the client stopped in the middle of it) is not run again: unavailable. False when the change must wait (the
// ledger cannot be written, or the step failed before it began to change anything).
func (s *Service) step(id string, e *entry, name string, run func() (string, error)) bool {
	switch e.Steps[name] {
	case "":
	case stepStarted:
		e.Steps[name] = remote.ResultUnavailable
		return s.ledger.put(id, *e) == nil
	default:
		return true
	}
	e.Steps[name] = stepStarted
	if err := s.ledger.put(id, *e); err != nil {
		log.Printf("telemetry: remote change %s waits, the ledger was not stored: %v", id, err)
		return false
	}
	result, err := run()
	if err != nil {
		// Begun: it is not run again, as after a crash.
		log.Printf("telemetry: remote change %s: %s failed: %v", id, name, err)
		result = remote.ResultUnavailable
	}
	e.Steps[name] = result
	if err := s.ledger.put(id, *e); err != nil {
		log.Printf("telemetry: remote change %s: the ledger was not stored: %v", id, err)
		return false
	}
	return true
}

// answer sends a result a few times; one not taken goes again when the core offers the change once more.
func (s *Service) answer(core Core, result sender.RemoteResult, delivery *logDelivery) {
	for i := 0; i < 3; i++ {
		if err := core.RemoteChangeResult(result); err == nil {
			if delivery != nil {
				delivery.answered = true
			}
			return
		}
	}
	log.Printf("telemetry: remote change %s: the result was not taken, sent again later", result.ChangeID)
}

func (s *Service) collectLog(ctx context.Context, core Core, changeID string) (string, bool) {
	data, profiles, err := s.o.Applier.SupportLog(ctx)
	if err != nil {
		return "", false
	}
	res, err := core.SendLog(ctx, sender.LogRequest{Reason: "remote", Log: data, RemoteChangeID: changeID, Profiles: profiles})
	if err != nil || (res.Outcome != sender.LogSent && res.Outcome != sender.LogQueued) {
		return "", false
	}
	return res.ID, true
}

// sendLog answers log_requested: the core holds no log for a change it still waits for.
func (s *Service) sendLog(ctx context.Context, core Core, changeID string) {
	s.mu.Lock()
	busy := s.inFlight[changeID]
	s.mu.Unlock()
	if !busy {
		s.collectLog(ctx, core, changeID)
	}
}

func hasSettings(raw json.RawMessage) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && len(object) > 0
}

// settingKeys are the keys of a settings object, key:reason with a reason, in the contract's order.
func settingKeys(raw json.RawMessage, reason string) []string {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return nil
	}
	keys := make([]string, 0, len(object))
	for k := range object {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if reason != "" {
		for i := range keys {
			keys[i] += ":" + reason
		}
	}
	return keys
}
