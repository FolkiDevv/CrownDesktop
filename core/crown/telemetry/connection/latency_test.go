package connection

import (
	"encoding/json"
	"strings"
	"testing"
)

// The hourly server_latency aggregate (Crown T/telemetry/ServerLatencyTest). Crown keeps the rows in SQLite; here they
// live in memory and travel in the state blob, so the SQLite scenarios become the store's and the section's.

var t0 = int64(1_800_000_000_000) - int64(1_800_000_000_000)%WindowMs

func row(window int64, server, source string, ms int, kind string) LatencyRow {
	return LatencyRow{Window: window, Server: server, Source: source, Ms: ms, ErrorKind: kind}
}

func TestWindowsFollowTheDeviceClockHour(t *testing.T) {
	for _, c := range [][2]int64{{t0, t0}, {t0 + WindowMs - 1, t0}, {t0 + WindowMs, t0 + WindowMs}, {-1, -WindowMs}} {
		if got := WindowStart(c[0]); got != c[1] {
			t.Fatalf("WindowStart(%d) = %d, want %d", c[0], got, c[1])
		}
	}
}

func TestStatsOfOneSource(t *testing.T) {
	var rows []LatencyRow
	for _, ms := range []int{100, 200, 300, 400, 1000} {
		rows = append(rows, row(t0, "A", SourceManual, ms, ""))
	}
	rows = append(rows, row(t0, "A", SourceManual, -1, "timeout"), row(t0, "A", SourceManual, -1, "timeout"),
		row(t0, "A", SourceManual, -1, "dns"))
	assertJSON(t, `{"ok":5,"failed":3,"p50_ms":300,"p90_ms":1000,"min_ms":100,"max_ms":1000,"errors":{"dns":1,"timeout":2}}`,
		LatencyStats(rows))
	failedOnly := LatencyStats([]LatencyRow{row(t0, "A", SourceURLTest, -1, "tls")})
	if has(failedOnly, "p50_ms") {
		t.Fatal(failedOnly)
	}
}

func TestErrorKindsNeverCarryTheText(t *testing.T) {
	for text, want := range map[string]string{
		"dial tcp 203.0.113.77:8443: i/o timeout":                 "timeout",
		"lookup foreign.example.net: no such host":                "dns",
		"x509: certificate signed by unknown authority":           "tls",
		"connect: connection refused":                             "refused",
		"weird 203.0.113.77":                                      "other",
		"":                                                        "other",
		"read tcp 10.0.0.2:5000->203.0.113.77:443: read: EOF":     "reset",
		"dial tcp 203.0.113.77:443: connect: network unreachable": "unreachable",
	} {
		if got := ProbeErrorKind(text); got != want {
			t.Fatalf("%q: %s, want %s", text, got, want)
		}
	}
}

func TestOneEventPerServerAndWindowWithSources(t *testing.T) {
	// Two own servers measured by «Авто» and a manual URL test in one hour (spec scenario «Окно закрылось»).
	events := LatencyEvents([]LatencyRow{
		row(t0, "Own B", SourceAutoCore, 90, ""), row(t0, "Own A", SourceAutoCore, 120, ""),
		row(t0, "Own A", SourceManual, 150, ""), row(t0, "Own B", SourceManual, -1, "timeout"),
	})
	if len(events) != 2 {
		t.Fatal(events)
	}
	a := events[0]
	if encode(t, a["server"]) != `{"name":"Own A"}` || a["window_start"] != t0 {
		t.Fatal(a)
	}
	sources := a["sources"].(Fields)
	if len(sources) != 2 || !has(sources, SourceAutoCore) || !has(sources, SourceManual) {
		t.Fatal(sources)
	}
	if failed := events[1]["sources"].(Fields)[SourceManual].(Fields)["failed"]; failed != 1 {
		t.Fatal(events[1])
	}
}

func TestCloseSendsOnlyFinishedWindowsAndEmptiesThem(t *testing.T) {
	var store LatencyStore
	store.Add([]LatencyRow{
		row(t0, "Own A", SourceAutoCore, 120, ""),
		row(t0, "Own B", SourceCurrentConnection, 80, ""),
		row(t0+WindowMs, "Own A", SourceAutoCore, 130, ""),
	})
	var sent []Fields
	queue := func(fields Fields) { sent = append(sent, fields) }
	if n := store.Close(t0+WindowMs, queue); n != 2 {
		t.Fatal(n)
	}
	if encode(t, sent[0]["server"]) != `{"name":"Own A"}` || encode(t, sent[1]["server"]) != `{"name":"Own B"}` {
		t.Fatal(sent)
	}
	if left := store.Before(1<<63 - 1); len(left) != 1 {
		t.Fatal(left)
	}
	// An empty window sends nothing.
	if n := store.Close(t0+WindowMs, queue); n != 0 {
		t.Fatal(n)
	}
	// The debug probe closes the running window too.
	if n := store.Close(1<<63-1, queue); n != 1 || store.Len() != 0 {
		t.Fatal(n, store.Len())
	}
}

// A full window takes no more rows; the next one does.
func TestAWindowHoldsAtMostItsRows(t *testing.T) {
	var store LatencyStore
	rows := make([]LatencyRow, MaxRowsPerWindow+5)
	for i := range rows {
		rows[i] = row(t0, "Own A", SourceAutoCore, i%500, "")
	}
	if n := store.Add(rows); n != MaxRowsPerWindow {
		t.Fatal(n)
	}
	if n := store.Add([]LatencyRow{row(t0, "Own A", SourceManual, 5, ""), row(t0+WindowMs, "Own A", SourceManual, 5, "")}); n != 1 {
		t.Fatal(n)
	}
	// Closing a window frees its count.
	store.Close(t0+WindowMs, func(Fields) {})
	if n := store.Add([]LatencyRow{row(t0, "Own A", SourceManual, 5, "")}); n != 1 {
		t.Fatal(n)
	}
}

// Crown's aFileOfVersionOneGetsTheTable becomes the section: the windows not closed survive a new core process, and a
// damaged section is refused whole.
func TestTheOpenWindowsTravelInTheSection(t *testing.T) {
	var store LatencyStore
	store.Add([]LatencyRow{
		row(t0, "Own A", SourceAutoCore, 120, ""), row(t0, "Own A", SourceAutoCore, -1, "timeout"),
		row(t0, "Own A", SourceAutoCore, 130, ""), row(t0+WindowMs, "Own B", SourceManual, -1, "dns"),
	})
	raw, err := json.Marshal(store.save())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), `"window"`) != 2 {
		t.Fatalf("one bucket per window, server and source: %s", raw)
	}
	var buckets []storedBucket
	if err := json.Unmarshal(raw, &buckets); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadLatency(buckets)
	if err != nil {
		t.Fatal(err)
	}
	if encode(t, LatencyEvents(loaded.Before(1<<63-1))) != encode(t, LatencyEvents(store.Before(1<<63-1))) {
		t.Fatalf("loaded %v", loaded.rows)
	}
	for _, bad := range []storedBucket{
		{Window: t0 + 1, Server: "A", Source: SourceManual, OK: []int{1}},
		{Window: t0, Server: "A", Source: "repair", OK: []int{1}},
		{Window: t0, Server: "A", Source: SourceManual, OK: []int{-5}},
		{Window: t0, Server: "A", Source: SourceManual, Errors: map[string]int{"dial tcp 203.0.113.77": 1}},
		{Window: t0, Server: "A", Source: SourceManual, Errors: map[string]int{"timeout": MaxRowsPerWindow + 1}},
		{Window: t0, Server: "A", Source: SourceManual},
	} {
		if _, err := loadLatency([]storedBucket{bad}); err == nil {
			t.Fatalf("took %+v", bad)
		}
	}
	// An own server may have no name; the contract allows it.
	if _, err := loadLatency([]storedBucket{{Window: t0, Server: "", Source: SourceManual, OK: []int{1}}}); err != nil {
		t.Fatal(err)
	}
	// Counts never grow past a few windows' worth of rows, however many windows the state names.
	var many []storedBucket
	for i := range int64(4) {
		many = append(many, storedBucket{Window: t0 + i*WindowMs, Server: "A", Source: SourceManual,
			Errors: map[string]int{"timeout": MaxRowsPerWindow}})
	}
	if _, err := loadLatency(many); err == nil {
		t.Fatal("took more rows than a state holds")
	}
	if _, err := loadLatency(many[:3]); err != nil {
		t.Fatal(err)
	}
}
