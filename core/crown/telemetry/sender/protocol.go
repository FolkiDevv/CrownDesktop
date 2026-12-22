package sender

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"

	"ThroneCore/crown/telemetry"
	"ThroneCore/crown/telemetry/remote"
)

// The client side of the backend contract (telemetry D10, TelemetryProtocol.kt): how a packet is built and what each
// answer means. Pure: the tests run it on the contract's fixtures.

const (
	// MaxPacketEvents, MaxPacketBytes and MaxGzipBytes bound a packet: at most 500 events, kept well under the backend's
	// ceilings of 1 MiB uncompressed and 256 KiB gzipped (960 KiB of JSON, a margin of one whole event; 64 KiB gzipped,
	// which a slow link still moves within the backend's 10 s body limit). A packet whose gzip is over MaxGzipBytes is
	// halved until it fits; a single event always goes.
	MaxPacketEvents = 500
	MaxPacketBytes  = 960 << 10
	MaxGzipBytes    = 64 << 10
	// MaxPacketValues bounds the JSON values of a packet, objects and arrays included: the proxy before the backend may
	// refuse a body of more than 1000 (#270). About 50 ordinary events; a single event always goes.
	MaxPacketValues = 900
	// MaxPackets is the packets of one attempt at most; the rest of a long queue goes with the next attempts. With
	// /v1/sync and a log bundle it stays within the 20 requests the backend takes from a device at once.
	MaxPackets = 18
	// MaxSuspects is how many events refused alone (blocked) an attempt goes past before it takes the refusal for one of
	// everything and stops.
	MaxSuspects = 3
	// MaxErrorBytes is how much of an error answer is read (a tiny JSON); MaxSyncBytes of a /v1/sync 200.
	MaxErrorBytes = 4 << 10
	MaxSyncBytes  = 256 << 10
	// MaxRetryAfter cuts Retry-After (contract RetryAfter).
	MaxRetryAfter = 24 * time.Hour
	// maxSyncChanges is the changes of one /v1/sync answer taken at most.
	maxSyncChanges = 50
)

// Answer is one whole HTTP answer: the code, the body (capped) and Retry-After as given.
type Answer struct {
	Code       int
	Body       []byte
	RetryAfter string
}

// ingest is the 200 body of /v1/events (contract IngestResult).
type ingest struct{ Accepted, Duplicates, Dropped int64 }

// parseIngest reads body as {accepted, duplicates, dropped}: a JSON object whose three counts are non-negative
// integers. Anything else (a proxy's HTML page, an empty body) is not one: only a parsed body deletes events.
func parseIngest(body []byte) (ingest, bool) {
	var object map[string]json.RawMessage
	if json.Unmarshal(body, &object) != nil || object == nil {
		return ingest{}, false
	}
	count := func(key string) (int64, bool) {
		raw, found := object[key]
		if !found || bytes.HasPrefix(bytes.TrimSpace(raw), []byte(`"`)) {
			// A number in a string is not one (json.Number would take it).
			return 0, false
		}
		var number json.Number
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if decoder.Decode(&number) != nil {
			return 0, false
		}
		if n, err := number.Int64(); err == nil {
			return n, n >= 0
		}
		// 3.0 is an integer as org.json reads it.
		f, err := number.Float64()
		if err != nil || f < 0 || f != float64(int64(f)) {
			return 0, false
		}
		return int64(f), true
	}
	var result ingest
	var ok1, ok2, ok3 bool
	result.Accepted, ok1 = count("accepted")
	result.Duplicates, ok2 = count("duplicates")
	result.Dropped, ok3 = count("dropped")
	return result, ok1 && ok2 && ok3
}

// parseSync reads body as {changes: [...]} (contract SyncResponse), at most maxSyncChanges; entries that are not three
// strings are skipped. False when it is not one.
func parseSync(body []byte) ([]remote.SignedChange, bool) {
	var response struct {
		Changes *[]json.RawMessage `json:"changes"`
	}
	if json.Unmarshal(body, &response) != nil || response.Changes == nil {
		return nil, false
	}
	changes := []remote.SignedChange{}
	for i, raw := range *response.Changes {
		if i == maxSyncChanges {
			break
		}
		var item map[string]any
		if json.Unmarshal(raw, &item) != nil {
			continue
		}
		kid, ok1 := item["kid"].(string)
		payload, ok2 := item["payload"].(string)
		sig, ok3 := item["sig"].(string)
		if ok1 && ok2 && ok3 {
			changes = append(changes, remote.SignedChange{Kid: kid, Payload: payload, Sig: sig})
		}
	}
	return changes, true
}

// errorCode is `error` of an error body ({"error":"…"}), only letters, digits and _, at most 64; "" when none.
func errorCode(body []byte) string {
	var answer struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return ""
	}
	text, _ := answer.Error.(string)
	var b strings.Builder
	for _, r := range text {
		if b.Len() >= 64 {
			break
		}
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// retryAfter is Retry-After in seconds as a duration, cut to MaxRetryAfter; 0 when absent or not a positive integer
// (then the normal pause).
func retryAfter(value string) time.Duration {
	seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if errors.Is(err, strconv.ErrRange) && seconds > 0 {
		// Digits past int64: the longest pause.
		return MaxRetryAfter
	}
	if err != nil || seconds <= 0 {
		return 0
	}
	if seconds >= int64(MaxRetryAfter/time.Second) {
		return MaxRetryAfter
	}
	return time.Duration(seconds) * time.Second
}

// eventsKind is what the client does with a packet after an answer of /v1/events (D10).
type eventsKind int

const (
	// delivered: 200 with a parsed body — delete exactly the sent events.
	delivered eventsKind = iota
	// rejected: 400, 413, 422 — delete them, counted in queue_dropped.rejected.
	rejected
	// wait: 429, 503 — keep them and send nothing before Retry-After (0: the normal pause).
	wait
	// blocked: 403 without an error of the contract — not the backend but the proxy before it refused this body. Keep
	// them and send fewer at a time: the same packet would be refused forever (#270).
	blocked
	// keep: any other code, or a 200 without a parsed body — keep them, try again with the normal pause.
	keep
)

type reaction struct {
	kind  eventsKind
	code  int
	error string
	wait  time.Duration
}

// eventsReaction is the reaction to an answer of /v1/events.
func eventsReaction(answer Answer) reaction {
	switch answer.Code {
	case 200:
		if _, ok := parseIngest(answer.Body); ok {
			return reaction{kind: delivered, code: 200}
		}
		return reaction{kind: keep, code: 200}
	case 400, 413, 422:
		return reaction{kind: rejected, code: answer.Code, error: errorCode(answer.Body)}
	case 429, 503:
		return reaction{kind: wait, code: answer.Code, error: errorCode(answer.Body), wait: retryAfter(answer.RetryAfter)}
	case 403:
		if errorCode(answer.Body) == "" {
			return reaction{kind: blocked, code: 403}
		}
	}
	return reaction{kind: keep, code: answer.Code, error: errorCode(answer.Body)}
}

// syncKind is what the attempt does after the answer of /v1/sync (D10).
type syncKind int

const (
	// syncChanges: 200 with a parsed body — hand the changes over, go on.
	syncChanges syncKind = iota
	// syncStop: 429, 503 — the attempt ends here, nothing is sent before Retry-After (0: the normal pause).
	syncStop
	// syncSkip: any other code, a 200 without a parsed body too — the route works, the step is skipped.
	syncSkip
)

type syncReaction struct {
	kind    syncKind
	code    int
	error   string
	wait    time.Duration
	changes []remote.SignedChange
}

func syncReactionOf(answer Answer) syncReaction {
	switch answer.Code {
	case 200:
		if changes, ok := parseSync(answer.Body); ok {
			return syncReaction{kind: syncChanges, code: 200, changes: changes}
		}
		return syncReaction{kind: syncSkip, code: 200}
	case 429, 503:
		return syncReaction{kind: syncStop, code: answer.Code, error: errorCode(answer.Body), wait: retryAfter(answer.RetryAfter)}
	}
	return syncReaction{kind: syncSkip, code: answer.Code, error: errorCode(answer.Body)}
}

// packet is one packet ready to go: its JSON and the same gzipped, the ids of its events, built for header's route.
type packet struct {
	json   []byte
	gzip   []byte
	ids    []string
	header telemetry.BatchHeader
	events []telemetry.QueuedEvent
}

// batchJSON is header with events: the header's object, then "events": the bodies as they are queued.
func batchJSON(header telemetry.BatchHeader, events []telemetry.QueuedEvent) []byte {
	head, _ := json.Marshal(header) // a struct of strings and numbers always marshals
	var b bytes.Buffer
	b.Write(head[:len(head)-1])
	b.WriteString(`,"events":[`)
	for i, e := range events {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(e.Body)
	}
	b.WriteString("]}")
	return b.Bytes()
}

// jsonValues counts the values of a JSON text, objects and arrays included; 1 for a text that does not parse.
func jsonValues(raw []byte) int {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return 1
	}
	return countValues(value)
}

func countValues(value any) int {
	n := 1
	switch v := value.(type) {
	case map[string]any:
		for _, item := range v {
			n += countValues(item)
		}
	case []any:
		for _, item := range v {
			n += countValues(item)
		}
	}
	return n
}

// buildPacket is the packet of the oldest events (all of header's vc, oldest first) that fit MaxPacketEvents,
// MaxPacketValues, MaxPacketBytes of JSON and MaxGzipBytes gzipped; nil when none fits (one event over MaxPacketBytes
// with the header).
func buildPacket(header telemetry.BatchHeader, events []telemetry.QueuedEvent) *packet {
	empty := batchJSON(header, nil)
	total, values := len(empty), jsonValues(empty)
	count := 0
	for _, e := range events {
		size := len(e.Body)
		if count > 0 {
			size++
		}
		values += jsonValues(e.Body)
		if count == MaxPacketEvents || total+size > MaxPacketBytes || count > 0 && values > MaxPacketValues {
			break
		}
		total += size
		count++
	}
	for count > 0 {
		body := batchJSON(header, events[:count])
		zipped := gzipBytes(body)
		if len(zipped) <= MaxGzipBytes || count == 1 {
			chosen := append([]telemetry.QueuedEvent(nil), events[:count]...)
			ids := make([]string, count)
			for i, e := range chosen {
				ids[i] = e.ID
			}
			return &packet{json: body, gzip: zipped, ids: ids, header: header, events: chosen}
		}
		count /= 2
	}
	return nil
}

// on is the same events for a request on route: this packet when it was built for it, else rebuilt with that route.
// The limits are not applied again: the routes differ by a few bytes, within the margins.
func (p *packet) on(route string) *packet {
	if p.header.Route == route {
		return p
	}
	header := p.header
	header.Route = route
	body := batchJSON(header, p.events)
	return &packet{json: body, gzip: gzipBytes(body), ids: p.ids, header: header, events: p.events}
}

// droppedIn are the counts the queue_dropped events of the packet report.
func (p *packet) droppedIn() telemetry.Dropped {
	var sum telemetry.Dropped
	for _, e := range p.events {
		var event struct {
			Type     string `json:"type"`
			Age      int64  `json:"age"`
			Overflow int64  `json:"overflow"`
			Rejected int64  `json:"rejected"`
		}
		if json.Unmarshal(e.Body, &event) == nil && event.Type == typeQueueDropped {
			sum.Age += event.Age
			sum.Overflow += event.Overflow
			sum.Rejected += event.Rejected
		}
	}
	return sum
}

func gzipBytes(data []byte) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write(data) // writes to memory never fail
	_ = w.Close()
	return b.Bytes()
}

// syncRequest is the /v1/sync request (contract SyncRequest) on route, gzipped as it is sent: Content-Encoding gzip
// is required, as on /v1/events.
func syncRequest(identities []telemetry.Identity, vc, lastN int64, route string) []byte {
	body, _ := json.Marshal(struct {
		Schema     int                  `json:"schema"`
		Identities []telemetry.Identity `json:"identities"`
		VC         int64                `json:"vc"`
		LastN      int64                `json:"last_n"`
		Route      string               `json:"route,omitempty"`
	}{telemetry.Schema, identities, vc, max(lastN, 0), route})
	return gzipBytes(body)
}
