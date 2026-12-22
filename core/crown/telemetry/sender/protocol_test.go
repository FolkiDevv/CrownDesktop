package sender

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"ThroneCore/crown/telemetry"
)

// The bodies of the contract's fixtures parse as the sender reads them.
func TestTheFixturesParse(t *testing.T) {
	if got, ok := parseIngest([]byte(fixture(t, "events.200.json"))); !ok || got.Accepted != 2 || got.Duplicates != 1 {
		t.Fatal(got, ok)
	}
	changes, ok := parseSync([]byte(fixture(t, "sync.200.json")))
	if !ok || len(changes) == 0 || changes[0].Kid == "" || changes[0].Payload == "" || changes[0].Sig == "" {
		t.Fatal(changes, ok)
	}
	if changes, ok := parseSync([]byte(fixture(t, "sync.200.empty.json"))); !ok || len(changes) != 0 {
		t.Fatal(changes, ok)
	}
	for name, code := range map[string]string{
		"events.400.json": "bad_envelope", "events.429.json": "rate_limited", "sync.503.json": "overloaded",
	} {
		if got := errorCode([]byte(fixture(t, name))); got != code {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestParseIngest(t *testing.T) {
	for body, ok := range map[string]bool{
		`{"accepted":1,"duplicates":0,"dropped":0}`:   true,
		`{"accepted":1.0,"duplicates":0,"dropped":0}`: true,
		`{"accepted":1.5,"duplicates":0,"dropped":0}`: false,
		`{"accepted":-1,"duplicates":0,"dropped":0}`:  false,
		`{"accepted":"1","duplicates":0,"dropped":0}`: false,
		`{"accepted":1,"duplicates":0}`:               false,
		`[]`:                                          false,
		`null`:                                        false,
		``:                                            false,
		`<html>`:                                      false,
		`{"accepted":1,"duplicates":0,"dropped":0,"x":1}`: true,
	} {
		if _, got := parseIngest([]byte(body)); got != ok {
			t.Errorf("%q: %v", body, got)
		}
	}
}

func TestParseSync(t *testing.T) {
	many := `{"changes":[` + strings.Repeat(`{"kid":"t1","payload":"p","sig":"s"},`, maxSyncChanges+5)
	many = strings.TrimSuffix(many, ",") + `]}`
	if changes, ok := parseSync([]byte(many)); !ok || len(changes) != maxSyncChanges {
		t.Fatal(len(changes), ok)
	}
	if changes, ok := parseSync([]byte(`{"changes":[{"kid":1,"payload":"p","sig":"s"},"x",{"kid":"t1","payload":"p","sig":"s"}]}`)); !ok || len(changes) != 1 {
		t.Fatal(changes, ok)
	}
	for _, body := range []string{`{}`, `{"changes":null}`, `[]`, `oops`} {
		if _, ok := parseSync([]byte(body)); ok {
			t.Errorf("%q parsed", body)
		}
	}
}

func TestRetryAfter(t *testing.T) {
	for value, want := range map[string]time.Duration{
		"": 0, "0": 0, "-5": 0, "abc": 0, "Wed, 21 Oct 2015 07:28:00 GMT": 0, "120": 2 * time.Minute, " 60 ": time.Minute,
		"86399": 86399 * time.Second, "86400": MaxRetryAfter, "99999999999999999999": MaxRetryAfter, "-99999999999999999999": 0, "9999999": MaxRetryAfter,
	} {
		if got := retryAfter(value); got != want {
			t.Errorf("%q: %v", value, got)
		}
	}
}

func queuedEvents(n, size int) []telemetry.QueuedEvent {
	events := make([]telemetry.QueuedEvent, n)
	for i := range events {
		body := `{"id":"` + strings.Repeat("a", 32) + `","type":"x","pad":"` + strings.Repeat("p", size) + `"}`
		events[i] = telemetry.QueuedEvent{ID: string(rune('a'+i%26)) + strings.Repeat("0", 31), Body: []byte(body)}
	}
	return events
}

func gunzip(t *testing.T, data []byte) []byte {
	t.Helper()
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A packet is the header with the events, gzip, at most MaxPacketEvents and MaxPacketBytes of JSON, halved until its
// gzip fits MaxGzipBytes; an event over a packet alone makes none.
func TestBuildPacket(t *testing.T) {
	header := telemetry.BatchHeader{Schema: 1, VC: 1, VN: "1.0.0", Core: "1.0.0", ABI: "amd64", Route: "direct"}
	p := buildPacket(header, queuedEvents(3, 10))
	if p == nil || len(p.ids) != 3 {
		t.Fatal(p)
	}
	var batch map[string]any
	if err := json.Unmarshal(gunzip(t, p.gzip), &batch); err != nil {
		t.Fatal(err)
	}
	if batch["route"] != "direct" || len(batch["events"].([]any)) != 3 || batch["vn"] != "1.0.0" {
		t.Fatal(batch)
	}
	core := p.on("core")
	if err := json.Unmarshal(gunzip(t, core.gzip), &batch); err != nil || batch["route"] != "core" || len(core.ids) != 3 {
		t.Fatal(batch, err)
	}

	full := buildPacket(header, queuedEvents(MaxPacketEvents, 10))
	if values := jsonValues(full.json); values > MaxPacketValues || values < MaxPacketValues-4 {
		t.Fatal(len(full.ids), values)
	}
	// A single event goes whatever its values.
	many := telemetry.QueuedEvent{ID: strings.Repeat("0", 32), Body: []byte(`{"list":[0` + strings.Repeat(",0", 2*MaxPacketValues) + `]}`)}
	if p := buildPacket(header, []telemetry.QueuedEvent{many, many}); p == nil || len(p.ids) != 1 {
		t.Fatal(p)
	}
	big := buildPacket(header, queuedEvents(40, 40<<10))
	if big == nil || len(big.json) > MaxPacketBytes || len(big.gzip) > MaxGzipBytes || len(big.ids) == 0 || len(big.ids) >= 40 {
		t.Fatal(len(big.ids), len(big.json), len(big.gzip))
	}
	if p := buildPacket(header, queuedEvents(1, MaxPacketBytes)); p != nil {
		t.Fatal("an event over a packet alone made one")
	}
}

// The counts of the queue_dropped events in a packet.
func TestDroppedIn(t *testing.T) {
	header := telemetry.BatchHeader{Schema: 1, VC: 1, VN: "1.0.0", Core: "1.0.0", ABI: "amd64"}
	events := []telemetry.QueuedEvent{
		{ID: strings.Repeat("1", 32), Body: []byte(`{"type":"queue_dropped","age":1,"overflow":2,"rejected":3}`)},
		{ID: strings.Repeat("2", 32), Body: []byte(`{"type":"connect_attempt","age":100}`)},
		{ID: strings.Repeat("3", 32), Body: []byte(`{"type":"queue_dropped","overflow":5}`)},
	}
	got := buildPacket(header, events).droppedIn()
	if got != (telemetry.Dropped{Age: 1, Overflow: 7, Rejected: 3}) {
		t.Fatalf("%+v", got)
	}
}
