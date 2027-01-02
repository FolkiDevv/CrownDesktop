// Package telemetry is the base of Crown's telemetry in the core (FolkiDevv/CrownDesktop#96, Crown S/telemetry/):
// the build values, the own subscriptions and their identity pairs, the envelope of an event, the queue in memory
// and the state blob the client stores. Sending (#100), crashes (#99) and the events of the connection (#101) build
// on it.
//
// Telemetry is on only when the build has the backend's address and the client reported an own subscription
// (SetDevice); otherwise nothing is queued. The core writes no file of it, elevated or not (PR #63): the client keeps
// the state through ExportState and RestoreState.
//
// Throne's code reaches it at one hook point: core/main.go calls Setup next to crownapi.Setup. core/crown/api answers
// the CrownTelemetry methods with it.
package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"runtime"
	"slices"
	"sync"
	"time"
)

// ClientTypes are the event types the client may record (CrownTelemetryRecord): the settings snapshot (#104) and the
// updates of own subscriptions (#103). Its other events come through their own methods.
var ClientTypes = map[string]bool{
	"settings_snapshot":   true,
	"subscription_update": true,
}

// Transition is what a SetDevice did to the switch.
type Transition int

const (
	NoChange Transition = iota
	// TurnedOn: an own subscription appeared.
	TurnedOn
	// TurnedOff: the last own subscription is gone; the farewell send starts (#100).
	TurnedOff
)

// Device is what the client reported of the device in its last SetDevice.
type Device struct {
	AppVersion string
	OSVersion  string
	Model      string
}

// SendStatus is the part of CrownTelemetryStatus the sender (#100) fills.
type SendStatus struct {
	LastDeliveryT   int64
	LastFailureT    int64
	LastFailureKind string
	LogPending      bool
	Farewell        bool
}

// Status is CrownTelemetryStatus.
type Status struct {
	Enabled       bool
	PendingEvents int
	SendStatus
}

// Telemetry is the state of one core process; the package functions use the process's one.
type Telemetry struct {
	now  func() time.Time
	mono func() int64
	net  func() NetContext

	access   sync.Mutex
	config   Config
	device   Device
	sw       switchState
	queue    queue
	revision int64
	changed  chan struct{}
	// Lifetime of the current Runner identities. Never restored or used by the farewell.
	runnerConsent context.Context
	revokeRunner  context.CancelFunc
	// restoreClosed: SetDevice came, or the state was restored: Restore is refused from then on.
	restoreClosed bool
	// restoring is held by RestoreState for the whole restore and by SetDevice, so the two never overlap: the RPC
	// server runs each call in its own goroutine, and a SetDevice sent before the restore answered waits for it.
	restoring sync.Mutex

	// onTransition runs after a SetDevice turned telemetry on or off, outside the lock (#100: the farewell send).
	onTransition func(Transition)
	// sendStatus gives the sender's part of Status (#100).
	sendStatus func() SendStatus
	// deviceSet: a SetDevice came, so the app version of the events is known.
	deviceSet bool
	// onQueued runs after an event went into the queue, outside the lock, with the queue's length (#100: the trigger
	// of 500 events).
	onQueued func(pending int)
	// sections are the state sections of this Telemetry alone (AddSection), guarded by sectionsAccess.
	sections map[string]Section
}

// NewAt is New with these clocks, for the tests of the sender: the core uses Std.
func NewAt(config Config, now func() time.Time, mono func() int64, net func() NetContext) *Telemetry {
	return newTelemetry(config, now, mono, net)
}

func newTelemetry(config Config, now func() time.Time, mono func() int64, net func() NetContext) *Telemetry {
	return &Telemetry{
		now: now, mono: mono, net: net, config: config,
		// Another number in every process, as AutoState.revision: a client compares it for a difference only.
		revision: now().UnixNano(),
		changed:  make(chan struct{}),
	}
}

var std = newTelemetry(Config{}, time.Now, monoNow, func() NetContext { return netContext() })

// Std is the process's telemetry.
func Std() *Telemetry { return std }

// Setup reads the build values; core/main.go calls it before the core serves its socket.
func Setup() {
	config := ParseConfig(buildURL, buildDomains, buildKeys)
	std.access.Lock()
	std.config = config
	std.access.Unlock()
	if config.Configured() {
		log.Println("telemetry: the build has a backend; on with an own subscription")
	} else {
		log.Println("telemetry: off, the build has no backend")
	}
}

// bumpLocked marks a change of the state for ExportState's long poll.
func (t *Telemetry) bumpLocked() {
	t.revision++
	close(t.changed)
	t.changed = make(chan struct{})
}

// Changed marks a change of another package's section: the client stores the state again.
func (t *Telemetry) Changed() {
	t.access.Lock()
	t.bumpLocked()
	t.access.Unlock()
}

// Enabled: the build has the backend's address and an own subscription is reported.
func (t *Telemetry) Enabled() bool {
	t.access.Lock()
	defer t.access.Unlock()
	return t.enabledLocked()
}

// The saved switch records the previous process's decision. Keep it
// intact for setDevice to detect a withdrawal, but never treat it as
// permission before this process has reconciled its first roster.
func (t *Telemetry) enabledLocked() bool {
	return t.deviceSet && t.config.Configured() && t.sw.Enabled
}

// Config is the build values in effect.
func (t *Telemetry) Config() Config {
	t.access.Lock()
	defer t.access.Unlock()
	return t.config
}

// IsOwn answers CrownTelemetryIsOwn: which urls are own subscriptions, by the build's host hashes; it works without
// the backend's address too.
func (t *Telemetry) IsOwn(urls []string) []bool {
	hashes := t.Config().DomainHashes
	own := make([]bool, len(urls))
	for i, u := range urls {
		own[i] = IsOwn(u, hashes)
	}
	return own
}

// SetDevice answers CrownTelemetrySetDevice: the switch follows the own subscriptions among subs (Crown
// TelemetryStore.reconcile). On when one is own: the pairs are replaced, and the first switch-on sets on_since. Off
// when none is left; the pairs stay for the farewell send. Returns whether telemetry is on.
func (t *Telemetry) SetDevice(subs []Subscription, device Device) bool {
	enabled, _ := t.setDevice(subs, device)
	return enabled
}

func (t *Telemetry) setDevice(subs []Subscription, device Device) (bool, Transition) {
	t.restoring.Lock()
	t.access.Lock()
	t.restoreClosed = true
	t.device = device
	t.deviceSet = true
	transition := NoChange
	pairsChanged := false
	if t.config.Configured() {
		hashes := t.config.DomainHashes
		if anyOwn(subs, hashes) {
			pairs := Identities(subs, hashes)
			if !slices.Equal(pairs, t.sw.Pairs) {
				t.sw.Pairs = pairs
				pairsChanged = true
			}
			if !t.sw.Enabled {
				t.sw.Enabled = true
				t.sw.OnSince = t.now().UnixMilli()
				transition = TurnedOn
			}
		} else if t.sw.Enabled {
			t.sw.Enabled = false
			transition = TurnedOff
		}
		// One new revision for the whole change.
		if pairsChanged || transition != NoChange {
			if t.revokeRunner != nil {
				t.revokeRunner()
				t.runnerConsent, t.revokeRunner = nil, nil
			}
			t.bumpLocked()
		}
	}
	enabled := t.enabledLocked()
	hook := t.onTransition
	t.access.Unlock()
	// The hook runs under restoring, so the hooks of two SetDevice calls come in the order of their transitions.
	if transition != NoChange {
		log.Printf("telemetry: %s", map[Transition]string{TurnedOn: "on", TurnedOff: "off"}[transition])
		if hook != nil {
			hook(transition)
		}
	}
	t.restoring.Unlock()
	return enabled, transition
}

// Device is what the client reported in its last SetDevice.
func (t *Telemetry) Device() Device {
	t.access.Lock()
	defer t.access.Unlock()
	return t.device
}

// DeviceSet: a SetDevice came in this process (a restored state alone does not count).
func (t *Telemetry) DeviceSet() bool {
	t.access.Lock()
	defer t.access.Unlock()
	return t.deviceSet
}

// Pairs are the identity pairs of the own subscriptions; they stay after telemetry went off, for the farewell.
func (t *Telemetry) Pairs() []Identity {
	t.access.Lock()
	defer t.access.Unlock()
	return slices.Clone(t.sw.Pairs)
}

// RunnerConsent snapshots the pairs and their lifetime under the same lock.
// Switching off and back on invalidates old requests even for identical pairs
// and even within one millisecond. A farewell's retained pairs never qualify.
func (t *Telemetry) RunnerConsent() ([]Identity, context.Context) {
	t.access.Lock()
	defer t.access.Unlock()
	if !t.enabledLocked() || len(t.sw.Pairs) == 0 {
		return nil, nil
	}
	if t.runnerConsent == nil {
		t.runnerConsent, t.revokeRunner = context.WithCancel(context.Background())
	}
	return slices.Clone(t.sw.Pairs), t.runnerConsent
}

// OnSince is the wall ms of the last switch-on, 0 for never.
func (t *Telemetry) OnSince() int64 {
	t.access.Lock()
	defer t.access.Unlock()
	return t.sw.OnSince
}

// Emit queues an event of the core. It never waits on the network or the disk and never panics; while telemetry is off
// it does nothing. The first event after a change of the physical network reads its adapter kind for net.type
// (GetAdaptersAddresses on Windows, /sys on Linux), a local call of about a millisecond; later ones take it cached.
// fields is the type's own fields: a struct or a map that marshals to a JSON object, nil for none.
func Emit(eventType string, fields any) { std.Emit(eventType, fields) }

// Emit: see the package function.
func (t *Telemetry) Emit(eventType string, fields any) { t.EmitAt(eventType, fields, time.Time{}) }

// EmitAt is Emit for an event about something that happened at happened, earlier than now (a crash found at the next
// start, #99): before the last switch-on it is not queued. A zero happened is now. Like Emit, it queues nothing before
// the client's first SetDevice (the app version is unknown until then), even when the restored state is on: #99 emits
// the crash it finds at start after that.
func (t *Telemetry) EmitAt(eventType string, fields any, happened time.Time) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("telemetry: %s not queued: %v", eventType, r)
		}
	}()
	if !t.Enabled() {
		return
	}
	var raw []byte
	if fields != nil {
		var err error
		if raw, err = json.Marshal(fields); err != nil {
			log.Printf("telemetry: %s not queued: %v", eventType, err)
			return
		}
	}
	if _, err := t.enqueue("", eventType, raw, ProcessCore, happened); err != nil {
		log.Printf("telemetry: %s not queued: %v", eventType, err)
	}
}

var errBadType = errors.New("telemetry: the client may not record this event type")

// Record answers CrownTelemetryRecord: an event of the client (process ui). A type it may not record, fields that are
// not a JSON object or an event over 64 KiB are errors; while telemetry is off nothing is queued.
func (t *Telemetry) Record(eventType string, fieldsJSON []byte) (bool, error) {
	if !typeRe.MatchString(eventType) || !ClientTypes[eventType] {
		return false, errBadType
	}
	if len(fieldsJSON) > MaxEventBytes {
		t.access.Lock()
		// Counted only where a valid event would have been queued.
		if t.enabledLocked() && t.deviceSet {
			t.queue.dropped.Rejected++
			t.bumpLocked()
		}
		t.access.Unlock()
		return false, ErrEventTooBig
	}
	return t.enqueue("", eventType, fieldsJSON, ProcessUI, time.Time{})
}

// enqueue stamps the envelope and queues the event while telemetry is on; id "" is a new random id.
func (t *Telemetry) enqueue(id, eventType string, fields []byte, process string, happened time.Time) (bool, error) {
	return t.enqueueID(id, eventType, fields, process, happened, false)
}

// enqueueID queues the event with id ("" is a new random one): while telemetry is on, or with whileOff only while it is
// off (the farewell). An id already queued is not queued again.
func (t *Telemetry) enqueueID(id, eventType string, fields []byte, process string, happened time.Time, whileOff bool) (bool, error) {
	return t.enqueueRecorded(id, eventType, fields, process, happened, whileOff, "")
}

// Check the previous representation under the same lock as insertion.
// A migrated tail may already have been accepted before the client's
// folder could retire it. A prior id never selects the new event's id.
func (t *Telemetry) enqueueRecorded(id, eventType string, fields []byte, process string, happened time.Time, whileOff bool, previous string) (bool, error) {
	if !typeRe.MatchString(eventType) {
		return false, errBadType
	}
	if len(fields) > 0 && !json.Valid(fields) {
		return false, errNotObject
	}
	if t.Enabled() == whileOff || whileOff && !t.DeviceSet() {
		return false, nil
	}
	net := t.net()
	now := t.now()
	t.access.Lock()
	// Neither normal events nor a farewell may precede the first roster.
	if !t.config.Configured() || t.enabledLocked() == whileOff || !t.deviceSet ||
		(!happened.IsZero() && happened.UnixMilli() < t.sw.OnSince) {
		t.access.Unlock()
		return false, nil
	}
	if previous != "" && t.queue.ids[previous] {
		t.access.Unlock()
		return false, nil
	}
	if id == "" {
		id = NewID()
	}
	e := envelope{ID: id, Type: eventType, T: now.UnixMilli(), Mono: t.mono(), Process: process, Net: net}
	result, err := t.queue.insert(e.ID, VersionCode(t.device.AppVersion), t.device.AppVersion, e.T, e.T, func(seq int64) ([]byte, error) {
		e.Seq = seq
		return e.body(fields)
	})
	if result == tooBig || result == inserted {
		t.bumpLocked()
	}
	pending, hook := len(t.queue.events), t.onQueued
	t.access.Unlock()
	if result == inserted && hook != nil {
		hook(pending)
	}
	return result == inserted, err
}

// EmitID queues an event of the core with this id (32 lowercase hex digits or a UUID) while telemetry is on: an event
// with a fixed id (remote_change_result) goes once however often it is emitted. Returns whether it was queued now.
func (t *Telemetry) EmitID(id, eventType string, fields any) (bool, error) {
	raw, err := marshalFields(fields)
	if err != nil {
		return false, err
	}
	return t.enqueueID(id, eventType, raw, ProcessCore, time.Time{}, false)
}

// EmitWhileOff queues an event of the core while telemetry is off and the build has its backend: the one event of the
// farewell send, which goes with the stored pairs. Returns its id, "" when nothing was queued.
func (t *Telemetry) EmitWhileOff(eventType string, fields any) (string, error) {
	raw, err := marshalFields(fields)
	if err != nil {
		return "", err
	}
	id := NewID()
	queued, err := t.enqueueID(id, eventType, raw, ProcessCore, time.Time{}, true)
	if !queued {
		id = ""
	}
	return id, err
}

func marshalFields(fields any) ([]byte, error) {
	if fields == nil {
		return nil, nil
	}
	return json.Marshal(fields)
}

// TrimAge drops the queued events over MaxAgeMs now, counted as age (an attempt does it before it sends).
func (t *Telemetry) TrimAge() int {
	t.access.Lock()
	defer t.access.Unlock()
	n := t.queue.trimAge(t.now().UnixMilli())
	if n > 0 {
		t.bumpLocked()
	}
	return n
}

// AddDropped adds counts back to the counters: a queue_dropped event the backend refused gives its counts back, so
// they go out again with the next one.
func (t *Telemetry) AddDropped(counts Dropped) {
	t.access.Lock()
	defer t.access.Unlock()
	d := &t.queue.dropped
	d.Age, d.Overflow, d.Rejected = d.Age+max(counts.Age, 0), d.Overflow+max(counts.Overflow, 0), d.Rejected+max(counts.Rejected, 0)
	t.bumpLocked()
}

// ClearAfterFarewell ends the farewell send: the queue (its seq stays), the counters and the pairs go. Nothing is
// cleared before roster reconciliation or if telemetry came back on.
func (t *Telemetry) ClearAfterFarewell() bool {
	t.access.Lock()
	defer t.access.Unlock()
	if !t.deviceSet || t.enabledLocked() {
		return false
	}
	t.queue = queue{seq: t.queue.seq}
	t.sw.Pairs = nil
	t.bumpLocked()
	return true
}

// SetQueueHook sets the hook that runs after an event went into the queue, outside the state lock, with the queue's
// length (#100: the trigger of 500 events). It must only hand the work on.
func (t *Telemetry) SetQueueHook(onQueued func(pending int)) {
	t.access.Lock()
	defer t.access.Unlock()
	t.onQueued = onQueued
}

// Pending gives the oldest events of the oldest client version for one batch (#100), without the ids of skip.
func (t *Telemetry) Pending(maxEvents, maxBytes int, skip ...string) []QueuedEvent {
	t.access.Lock()
	defer t.access.Unlock()
	return t.queue.pending(maxEvents, maxBytes, skip...)
}

// Delete removes the events the backend took.
func (t *Telemetry) Delete(ids []string) int { return t.remove(ids, false) }

// Reject removes the events the backend refused and counts them as rejected.
func (t *Telemetry) Reject(ids []string) int { return t.remove(ids, true) }

func (t *Telemetry) remove(ids []string, rejected bool) int {
	t.access.Lock()
	defer t.access.Unlock()
	n := t.queue.remove(ids, rejected)
	if n > 0 {
		t.bumpLocked()
	}
	return n
}

// Dropped are the counters of the dropped events.
func (t *Telemetry) Dropped() Dropped {
	t.access.Lock()
	defer t.access.Unlock()
	return t.queue.dropped
}

// SubtractDropped takes reported (a queue_dropped event now queued) off the counters; later drops stay counted.
func (t *Telemetry) SubtractDropped(reported Dropped) {
	t.access.Lock()
	defer t.access.Unlock()
	d := &t.queue.dropped
	d.Age, d.Overflow, d.Rejected = max(d.Age-reported.Age, 0), max(d.Overflow-reported.Overflow, 0),
		max(d.Rejected-reported.Rejected, 0)
	t.bumpLocked()
}

// SetHooks sets the sender's hooks (#100): onTransition runs after a SetDevice turned telemetry on or off (the farewell
// send), in the order of the transitions and outside the state lock, so it must not call SetDevice or RestoreState and
// should only hand the work on; sendStatus gives the sender's part of Status. Either may be nil.
func (t *Telemetry) SetHooks(onTransition func(Transition), sendStatus func() SendStatus) {
	t.access.Lock()
	defer t.access.Unlock()
	t.onTransition, t.sendStatus = onTransition, sendStatus
}

// Header is the header of a batch of events of version vc sent now (#100), without the route. vn and core are those the
// queued events of vc were recorded on (the events of an earlier app version stay after an update), the current
// version when none is queued. Without identity pairs (own subscriptions without a shortUuid or a HWID the contract
// takes) the contract refuses the batch: the sender sends nothing while Identities is empty.
func (t *Telemetry) Header(vc int64) BatchHeader {
	t.access.Lock()
	defer t.access.Unlock()
	version := t.device.AppVersion
	for _, e := range t.queue.events {
		if e.VC == vc && e.VN != "" {
			version = e.VN
			break
		}
	}
	identities := slices.Clone(t.sw.Pairs)
	if identities == nil {
		identities = []Identity{}
	}
	return BatchHeader{
		Schema:     Schema,
		Identities: identities,
		VC:         vc,
		VN:         version,
		// The desktop core ships with the client, one version for both.
		Core:      version,
		Model:     t.device.Model,
		ABI:       runtime.GOARCH,
		SentT:     t.now().UnixMilli(),
		SentMono:  t.mono(),
		Platform:  Platform(),
		OSVersion: t.device.OSVersion,
	}
}

// Status answers CrownTelemetryStatus.
func (t *Telemetry) Status() Status {
	t.access.Lock()
	status := Status{Enabled: t.enabledLocked(), PendingEvents: len(t.queue.events)}
	send := t.sendStatus
	t.access.Unlock()
	if send != nil {
		status.SendStatus = send()
	}
	return status
}

// MaxStateWait caps the long poll of ExportState, under the client's 30-second call timeout.
const MaxStateWait = 20 * time.Second

// ExportState answers CrownTelemetryExportState: the blob to store and its revision. With wait > 0 it answers once
// the revision differs from known, or after wait (capped at MaxStateWait). Without the backend's address the blob is
// empty: there is nothing to keep.
func (t *Telemetry) ExportState(ctx context.Context, known int64, wait time.Duration) (int64, []byte, error) {
	wait = min(wait, MaxStateWait)
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		for {
			t.access.Lock()
			revision, changed := t.revision, t.changed
			t.access.Unlock()
			if revision != known {
				break
			}
			select {
			case <-changed:
				continue
			case <-timer.C:
			case <-ctx.Done():
				return 0, nil, ctx.Err()
			}
			break
		}
	}
	t.access.Lock()
	revision := t.revision
	if !t.config.Configured() {
		t.access.Unlock()
		return revision, nil, nil
	}
	parts := map[string]json.RawMessage{}
	sw, err := json.Marshal(t.sw)
	if err == nil {
		parts[switchSection] = sw
		parts[queueSectionName], err = json.Marshal(t.queue.save())
	}
	t.access.Unlock()
	if err != nil {
		return 0, nil, err
	}
	for name, section := range t.registeredSections() {
		raw, err := section.Save()
		if err != nil {
			return 0, nil, err
		}
		if raw != nil {
			parts[name] = raw
		}
	}
	data, err := encodeBlob(parts)
	if err != nil {
		return 0, nil, err
	}
	return revision, data, nil
}

// RestoreState answers CrownTelemetryRestoreState: once, before the first SetDevice and the first event. An empty
// blob restores nothing. A broken or foreign one is an error, and every section starts empty.
func (t *Telemetry) RestoreState(data []byte) error {
	t.restoring.Lock()
	defer t.restoring.Unlock()
	t.access.Lock()
	if t.restoreClosed {
		t.access.Unlock()
		return errRestoreClosed
	}
	t.restoreClosed = true
	configured := t.config.Configured()
	t.access.Unlock()
	if len(data) == 0 || !configured {
		return nil
	}
	parts, err := decodeBlob(data)
	var sw switchState
	var q queue
	if err == nil {
		var stored queueSection
		if err = decodeSection(parts[switchSection], &sw); err == nil {
			err = checkSwitch(sw)
		}
		if err == nil {
			if err = decodeSection(parts[queueSectionName], &stored); err == nil {
				q, err = loadQueue(stored)
			}
		}
	}
	others := t.registeredSections()
	if err == nil {
		for name, section := range others {
			if raw, found := parts[name]; found {
				if err = section.Load(raw); err != nil {
					err = errBadState
					break
				}
			}
		}
	}
	if err != nil {
		for _, section := range others {
			_ = section.Load(nil)
		}
		return errBadState
	}
	t.access.Lock()
	// A blob stored long ago may hold events past MaxAgeMs: they go now, counted as age, before Pending gives them out.
	q.trimAge(t.now().UnixMilli())
	t.sw, t.queue = sw, q
	t.bumpLocked()
	t.access.Unlock()
	return nil
}

func checkSwitch(sw switchState) error {
	if sw.OnSince < 0 || len(sw.Pairs) > MaxIdentities {
		return errBadState
	}
	for _, pair := range sw.Pairs {
		if !hashRe.MatchString(pair.Sub) || !ValidHWID(pair.HWID) {
			return errBadState
		}
	}
	return nil
}
