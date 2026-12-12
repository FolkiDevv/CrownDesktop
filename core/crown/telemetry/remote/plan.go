package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
)

// Statuses of remote_change_result.
const (
	StatusApplied          = "applied"
	StatusPartiallySkipped = "partially_skipped"
	StatusRejected         = "rejected"
)

// Action results the applier records.
const (
	ResultDone        = "done"
	ResultStarted     = "started"
	ResultServiceOff  = "service_off"
	ResultUnavailable = "unavailable"
)

// ModeApps is «Только выбранные приложения», which the desktop does not have.
const ModeApps = "apps"

// TypeResult is the event type of the result of a change.
const TypeResult = "remote_change_result"

// Plan is what the client does with a checked change and what its remote_change_result says before the actions run.
type Plan struct {
	// ChangeID is the id of the change, or a UUID-shaped hash of the wrapper when the payload gave none.
	ChangeID string
	// N is n of the change (0: none).
	N int64
	// Kid is the kid of the wrapper, only the characters of the contract's pattern, at most 32.
	Kid string
	// Status is applied, partially_skipped or rejected. Outcome gives the final one after the actions.
	Status  string
	Reasons []string
	// Skipped are the parts not applied, key:reason (split_tunnel:not_remote).
	Skipped []string
	// Change is the change to claim and apply (nil when rejected); its Settings hold only what the desktop applies.
	Change *Change
	// Notify is true when the client shows «Настройки изменены администратором».
	Notify bool
	// EventID is the id of the one remote_change_result of this outcome.
	EventID string
}

// Apply is true when the change is to be claimed and applied.
func (p Plan) Apply() bool { return p.Change != nil }

// PlanFor turns a verdict into the plan of the desktop client.
//
// The desktop does not have «Только выбранные приложения» or the split tunnel of the phone (GLOSSARY,
// «Расхождения»): traffic_mode apps and split_tunnel are valid by the contract but not applied here; they go to
// Skipped with not_remote and the rest of the change is applied (partially_skipped). A change with nothing left to
// apply is rejected with not_remote, like a change with a key outside the list: nothing is claimed or stored.
func PlanFor(signed SignedChange, verdict Verdict) Plan {
	kid := sanitizeKid(verdict.Kid)
	if !verdict.Accepted() {
		id := verdict.ID
		if id == "" {
			id = WrapperID(signed)
		}
		return Plan{
			ChangeID: id,
			N:        verdict.N,
			Kid:      kid,
			Status:   StatusRejected,
			Reasons:  []string{verdict.Reason},
			EventID:  RejectedEventID(verdict.Reason, id),
		}
	}
	change := *verdict.Change
	var skipped []string
	if change.Settings.TrafficMode != nil && *change.Settings.TrafficMode == ModeApps {
		change.Settings.TrafficMode = nil
		skipped = append(skipped, "traffic_mode:"+ReasonNotRemote)
	}
	if change.Settings.Split != nil {
		change.Settings.Split = nil
		skipped = append(skipped, "split_tunnel:"+ReasonNotRemote)
	}
	if change.Settings.Empty() && len(change.Actions) == 0 {
		return Plan{
			ChangeID: change.ID,
			N:        change.N,
			Kid:      kid,
			Status:   StatusRejected,
			Reasons:  []string{ReasonNotRemote},
			Skipped:  skipped,
			EventID:  RejectedEventID(ReasonNotRemote, change.ID),
		}
	}
	plan := Plan{
		ChangeID: change.ID,
		N:        change.N,
		Kid:      kid,
		Status:   StatusApplied,
		Skipped:  skipped,
		Change:   &change,
		Notify:   Notifies(change.Settings.Keys(), change.Actions),
		EventID:  ResultEventID(change.ID),
	}
	if len(skipped) > 0 {
		plan.Status = StatusPartiallySkipped
		plan.Reasons = []string{ReasonNotRemote}
	}
	return plan
}

// Outcome gives status and skipped of the result once the actions ran: unapplied are the settings not applied
// (key:reason, the plan's Skipped), results the result of each action. partially_skipped when a setting was not
// applied or an action could not run (unavailable); an action skipped because the service is off (service_off) is the
// rule, not a skip of the change, so it stays applied. skipped is unapplied, then action:reason of each action not
// done, in the order of Actions.
func Outcome(unapplied []string, results map[string]string) (string, []string) {
	status := StatusApplied
	if len(unapplied) > 0 {
		status = StatusPartiallySkipped
	}
	for _, r := range results {
		if r == ResultUnavailable {
			status = StatusPartiallySkipped
		}
	}
	skipped := slices.Clone(unapplied)
	for _, action := range Actions {
		if r := results[action]; r == ResultServiceOff || r == ResultUnavailable {
			skipped = append(skipped, action+":"+r)
		}
	}
	return status, skipped
}

// Notifies is false for a change of only «прислать журнал» and «обновить подписку» (spec «Уведомление «Настройки
// изменены администратором»»).
func Notifies(settingKeys []string, actions []Action) bool {
	if len(settingKeys) > 0 {
		return true
	}
	for _, a := range actions {
		if a.Action != ActionSendLog && a.Action != ActionUpdateSubscription {
			return true
		}
	}
	return false
}

// ResultEventID is the id of the one remote_change_result of key (a change id): 32 hex.
func ResultEventID(key string) string {
	return sha256Hex("crown-remote-change-result\n" + key)[:32]
}

// RejectedEventID is the event id of a rejected change's result: per reason and change id, never the id of the
// applied result of the same (unverified) id, so a rejected copy cannot hide the real result.
func RejectedEventID(reason, changeID string) string {
	return ResultEventID("rejected:" + reason + ":" + changeID)
}

// WrapperID is a UUID-shaped change_id for a result whose change gave no id (a wrapper that never parsed).
func WrapperID(signed SignedChange) string {
	h := sha256Hex("crown-remote-change-wrapper\n" + signed.Kid + "\n" + signed.Payload + "\n" + signed.Sig)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// sanitizeKid keeps only the characters of the contract's kid pattern, at most 32: it comes from the unsigned
// wrapper and goes to the journal and the event.
func sanitizeKid(kid string) string {
	var b strings.Builder
	for i := 0; i < len(kid) && b.Len() < 32; i++ {
		c := kid[i]
		if asciiLetter(c) || asciiDigit(c) || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// actionJSON is an action in the change's own form (wire field names), kept with the history so a resumed change
// knows its actions.
type actionJSON struct {
	Action string      `json:"action"`
	Server *serverJSON `json:"server,omitempty"`
}

type serverJSON struct {
	Name string `json:"name,omitempty"`
	Auto bool   `json:"auto,omitempty"`
}

// ActionsJSON is the wire form of actions.
func ActionsJSON(actions []Action) json.RawMessage {
	list := make([]actionJSON, 0, len(actions))
	for _, a := range actions {
		item := actionJSON{Action: a.Action}
		if a.Server != nil {
			item.Server = &serverJSON{Name: a.Server.Name, Auto: a.Server.Auto}
			if a.Server.Auto {
				item.Server.Name = ""
			}
		}
		list = append(list, item)
	}
	data, _ := json.Marshal(list)
	return data
}

// ActionsOf reads ActionsJSON back; unknown actions are left out.
func ActionsOf(data json.RawMessage) []Action {
	var list []actionJSON
	if json.Unmarshal(data, &list) != nil {
		return nil
	}
	var actions []Action
	for _, item := range list {
		if !slices.Contains(Actions, item.Action) {
			continue
		}
		a := Action{Action: item.Action}
		if item.Server != nil {
			if item.Server.Auto {
				a.Server = &Server{Auto: true}
			} else if item.Server.Name != "" {
				a.Server = &Server{Name: item.Server.Name}
			}
		}
		actions = append(actions, a)
	}
	return actions
}

// Record is the history record the applier keeps with a claimed change: what the result needs (kid, reasons, the
// settings not applied), the settings with their values before and after, the actions, the result of each action that
// ended, and the steps done (the settings in effect, the notification shown). A change resumed after its process died
// runs only what Remaining gives and builds the same result from the record (Outcome of Unapplied and Results).
type Record struct {
	Kid       string            `json:"kid,omitempty"`
	Reasons   []string          `json:"reasons,omitempty"`
	Unapplied []string          `json:"unapplied,omitempty"`
	Settings  []RecordSetting   `json:"settings"`
	Actions   json.RawMessage   `json:"actions,omitempty"`
	Results   map[string]string `json:"results"`
	Effects   bool              `json:"effects,omitempty"`
	Reloaded  bool              `json:"reloaded,omitempty"`
	Notified  bool              `json:"notified,omitempty"`
	LogID     string            `json:"log_id,omitempty"`
	// Status, Skipped are the outcome, once the change is done.
	Status  string   `json:"status,omitempty"`
	Skipped []string `json:"skipped,omitempty"`
	// Iat is when the operator signed the change (the desktop core hands it to the client, #100).
	Iat int64 `json:"iat,omitempty"`
}

// RecordFor starts the record of a planned change: its kid, reasons, the settings not applied and the actions. The
// applier adds the settings with their values before and after.
func RecordFor(plan Plan) Record {
	r := Record{
		Kid:       plan.Kid,
		Reasons:   slices.Clone(plan.Reasons),
		Unapplied: slices.Clone(plan.Skipped),
		Settings:  []RecordSetting{},
		Results:   map[string]string{},
	}
	if plan.Change != nil {
		r.Actions = ActionsJSON(plan.Change.Actions)
	}
	return r
}

// clone is a deep copy: the store never shares a record's maps or slices with its callers.
func (r Record) clone() Record {
	c := r
	c.Reasons = slices.Clone(r.Reasons)
	c.Unapplied = slices.Clone(r.Unapplied)
	c.Skipped = slices.Clone(r.Skipped)
	c.Actions = slices.Clone(r.Actions)
	if r.Settings != nil {
		c.Settings = make([]RecordSetting, len(r.Settings))
		for i, s := range r.Settings {
			c.Settings[i] = RecordSetting{Key: s.Key, Before: slices.Clone(s.Before), After: slices.Clone(s.After)}
		}
	}
	if r.Results != nil {
		c.Results = make(map[string]string, len(r.Results))
		for k, v := range r.Results {
			c.Results[k] = v
		}
	}
	return c
}

// RecordSetting is one setting of the history: its key and the values before and after.
type RecordSetting struct {
	Key    string          `json:"key"`
	Before json.RawMessage `json:"before,omitempty"`
	After  json.RawMessage `json:"after,omitempty"`
}

// Remaining is what a claimed change still has to do, read from its record (each step is recorded when it ends):
// the effects (the settings into effect, the own subscriptions' interval cleared when OwnIntervals) until the record
// says Effects; the actions without a stored result, in order.
type Remaining struct {
	Effects      bool
	OwnIntervals bool
	Actions      []string
}

// RemainingOf reads Remaining from a record.
func RemainingOf(record Record) Remaining {
	effects := !record.Effects
	r := Remaining{Effects: effects}
	if effects {
		r.OwnIntervals = slices.ContainsFunc(record.Settings, func(s RecordSetting) bool { return s.Key == "sub_auto_update" })
	}
	for _, a := range ActionsOf(record.Actions) {
		if _, done := record.Results[a.Action]; !done {
			r.Actions = append(r.Actions, a.Action)
		}
	}
	return r
}
