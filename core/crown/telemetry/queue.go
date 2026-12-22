package telemetry

import (
	"encoding/json"
	"errors"
	"slices"
)

// The queue in memory (Crown TelemetryStore, telemetry D5): events with their unique id, the versionCode of the
// client that recorded them and the JSON a batch carries, within the limits below. The core never writes it to disk:
// the client stores it in the state blob (state.go).

const (
	// MaxEventBytes: a bigger event is not queued and counts as rejected.
	MaxEventBytes = 64 << 10
	// MaxEvents and MaxBytes: over either the oldest events go and count as overflow.
	MaxEvents = 5000
	MaxBytes  = 5 << 20
	// MaxAgeMs: 7 days, inside the backend's 30-day `seen` window; older events go and count as age.
	MaxAgeMs = 7 * 24 * 60 * 60 * 1000
)

// ErrEventTooBig is the error of an event over MaxEventBytes; it is counted as rejected.
var ErrEventTooBig = errors.New("telemetry: the event is over 64 KiB")

// QueuedEvent is an event as the queue keeps it and Pending gives it out: Body is the event JSON with its seq.
type QueuedEvent struct {
	ID  string `json:"id"`
	Seq int64  `json:"seq"`
	VC  int64  `json:"vc"`
	// VN is the app version the event was recorded on, for the batch header (vn, core) of its vc.
	VN   string          `json:"vn"`
	T    int64           `json:"t"`
	Body json.RawMessage `json:"body"`
}

// Size is what the limits count: the body's bytes.
func (e QueuedEvent) Size() int { return len(e.Body) }

// Dropped are the counters of the events the queue dropped, for the queue_dropped event (#100).
type Dropped struct {
	Age      int64 `json:"age"`
	Overflow int64 `json:"overflow"`
	Rejected int64 `json:"rejected"`
}

// Any: one of the counters is above zero.
func (d Dropped) Any() bool { return d.Age > 0 || d.Overflow > 0 || d.Rejected > 0 }

// queue holds the events oldest first. It has no lock of its own: the package's state lock guards it.
type queue struct {
	events []QueuedEvent
	ids    map[string]bool
	bytes  int
	// seq is the last seq given out; it never goes back while the state lives, deleted rows included.
	seq     int64
	dropped Dropped
}

type insertResult int

const (
	inserted insertResult = iota
	duplicate
	tooBig
)

// insert queues an event built by build with the next seq, then applies the age and size limits at nowT.
func (q *queue) insert(id string, vc int64, vn string, t, nowT int64, build func(seq int64) ([]byte, error)) (insertResult, error) {
	if q.ids[id] {
		return duplicate, nil
	}
	body, err := build(q.seq + 1)
	if err != nil {
		return 0, err
	}
	if len(body) > MaxEventBytes {
		q.dropped.Rejected++
		return tooBig, ErrEventTooBig
	}
	q.seq++
	q.add(QueuedEvent{ID: id, Seq: q.seq, VC: vc, VN: vn, T: t, Body: body})
	q.trimAge(nowT)
	q.trimOverflow()
	return inserted, nil
}

func (q *queue) add(e QueuedEvent) {
	if q.ids == nil {
		q.ids = map[string]bool{}
	}
	q.events = append(q.events, e)
	q.ids[e.ID] = true
	q.bytes += e.Size()
}

// trimAge drops the events older than MaxAgeMs at nowT, by wall time: the desktop has no boot count to compare the
// monotonic clock within one boot. Returns how many.
func (q *queue) trimAge(nowT int64) int {
	// An event over 7 days in the future goes too: its clock was wrong, or was set back since, and it would never age.
	n := q.removeWhere(func(e QueuedEvent) bool { return nowT-e.T > MaxAgeMs || e.T-nowT > MaxAgeMs })
	q.dropped.Age += int64(n)
	return n
}

// trimOverflow keeps the newest events within MaxEvents and MaxBytes.
func (q *queue) trimOverflow() int {
	cut := 0
	for count, bytes := len(q.events), q.bytes; count > MaxEvents || bytes > MaxBytes; count-- {
		bytes -= q.events[cut].Size()
		cut++
	}
	for _, e := range q.events[:cut] {
		delete(q.ids, e.ID)
		q.bytes -= e.Size()
	}
	if cut > 0 {
		q.events = slices.Clone(q.events[cut:])
	}
	q.dropped.Overflow += int64(cut)
	return cut
}

func (q *queue) removeWhere(drop func(QueuedEvent) bool) int {
	kept := q.events[:0]
	n := 0
	for _, e := range q.events {
		if drop(e) {
			delete(q.ids, e.ID)
			q.bytes -= e.Size()
			n++
			continue
		}
		kept = append(kept, e)
	}
	clear(q.events[len(kept):])
	q.events = kept
	return n
}

// pending gives the oldest events of the oldest client version, oldest first, within maxEvents and maxBytes: a batch
// carries one version (BatchHeader.vc). The events with the ids of skip count as absent.
func (q *queue) pending(maxEvents, maxBytes int, skip ...string) []QueuedEvent {
	if maxEvents <= 0 {
		return nil
	}
	var out []QueuedEvent
	bytes, vc, found := 0, int64(0), false
	for _, e := range q.events {
		if slices.Contains(skip, e.ID) {
			continue
		}
		if !found {
			vc, found = e.VC, true
		}
		if e.VC != vc {
			continue
		}
		if len(out) == maxEvents || bytes+e.Size() > maxBytes {
			break
		}
		out = append(out, e)
		bytes += e.Size()
	}
	return out
}

// remove drops the events with these ids (sent, or refused by the backend: then rejected counts them).
func (q *queue) remove(ids []string, rejected bool) int {
	set := map[string]bool{}
	for _, id := range ids {
		if q.ids[id] {
			set[id] = true
		}
	}
	if len(set) == 0 {
		return 0
	}
	n := q.removeWhere(func(e QueuedEvent) bool { return set[e.ID] })
	if rejected {
		q.dropped.Rejected += int64(n)
	}
	return n
}

// queueSection is the queue in the state blob.
type queueSection struct {
	Seq     int64         `json:"seq"`
	Dropped Dropped       `json:"dropped"`
	Events  []QueuedEvent `json:"events"`
}

func (q *queue) save() queueSection {
	return queueSection{Seq: q.seq, Dropped: q.dropped, Events: q.events}
}

// load checks a stored queue whole before it takes it: a foreign or damaged one is an error. Each body is taken as
// encoding/json writes it (compact, HTML escaped), as the export writes it again: a stored body written otherwise would
// grow on export past the limits it was checked against.
func loadQueue(s queueSection) (queue, error) {
	var q queue
	if s.Seq < 0 || s.Dropped.Age < 0 || s.Dropped.Overflow < 0 || s.Dropped.Rejected < 0 {
		return queue{}, errBadState
	}
	q.seq, q.dropped = s.Seq, s.Dropped
	last := int64(0)
	for _, e := range s.Events {
		if body, err := json.Marshal(e.Body); err == nil && len(body) > 0 && body[0] == '{' {
			e.Body = body
		} else {
			return queue{}, errBadState
		}
		if e.ID == "" || len(e.ID) > 64 || len(e.VN) > 64 || q.ids[e.ID] || e.Seq <= last || e.Seq > s.Seq || len(e.Body) > MaxEventBytes ||
			!json.Valid(e.Body) {
			return queue{}, errBadState
		}
		last = e.Seq
		q.add(e)
	}
	if len(q.events) > MaxEvents || q.bytes > MaxBytes {
		return queue{}, errBadState
	}
	return q, nil
}
