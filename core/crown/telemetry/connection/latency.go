package connection

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"sort"
	"strings"
)

// The hourly aggregate of the own servers' delays (Crown S/telemetry/ServerLatency.kt, contract ServerLatencyEvent):
// the measurements of one hour by the device clock wait in memory and leave as one server_latency per server and
// window once the window is over; an empty window sends nothing. The windows not closed yet travel in the state blob
// the client stores (the section of this package), since the core writes no file.

// ServerLatencyType is the event type of the aggregate.
const ServerLatencyType = "server_latency"

const (
	// WindowMs is one window: an hour by the device clock.
	WindowMs = int64(60 * 60 * 1000)
	// MaxRowsPerWindow bounds the measurements of one window (an «Авто» of many members probes often): later ones
	// are dropped.
	MaxRowsPerWindow = 20_000
	// maxMs bounds one stored delay: a probe never waits this long.
	maxMs = 10 * 60 * 1000
	// maxStoredRows bounds the measurements a stored state brings back: the windows not closed are the running one and
	// the odd one a clock set back left open, never more. Checked before a row is made of the counts.
	maxStoredRows = 3 * MaxRowsPerWindow
)

// Where a delay of an own server was measured (server_latency.sources). Never «Починка», never the regime checks.
const (
	// SourceAutoCore: the running «Авто» core's own probes of its members.
	SourceAutoCore = "auto_core"
	// SourceURLTest: URL tests nobody pressed for (the «Авто» ranking, the test after a subscription update).
	SourceURLTest = "url_test"
	// SourceCurrentConnection: the check of the running connection.
	SourceCurrentConnection = "current_connection"
	// SourceManual: URL tests the user started from a server list.
	SourceManual = "manual"
)

var latencySources = map[string]bool{SourceAutoCore: true, SourceURLTest: true, SourceCurrentConnection: true, SourceManual: true}

// The kinds of a probe's error (LatencyStats.errors), never its text.
var probeErrorKinds = map[string]bool{
	"timeout": true, "dns": true, "tls": true, "refused": true, "reset": true, "unreachable": true, "other": true,
}

// LatencyRow is one measurement: Ms the delay, or -1 for a failure with its ErrorKind.
type LatencyRow struct {
	Window    int64
	Server    string
	Source    string
	Ms        int
	ErrorKind string
}

// WindowStart is the start of the window of wall ms t.
func WindowStart(t int64) int64 {
	return t - ((t%WindowMs)+WindowMs)%WindowMs
}

// ProbeErrorKind is a short kind of a probe's error, never its text (which may hold an address): timeout, dns, tls,
// refused, reset, unreachable or other.
func ProbeErrorKind(text string) string {
	text = strings.ToLower(text)
	has := func(parts ...string) bool {
		for _, part := range parts {
			if strings.Contains(text, part) {
				return true
			}
		}
		return false
	}
	switch {
	case text == "":
		return "other"
	case has("timeout", "timed out", "deadline exceeded"):
		return "timeout"
	case has("no such host", "resolve", "dns", "unknownhost"):
		return "dns"
	case has("tls", "ssl", "certificate", "handshake", "x509"):
		return "tls"
	case has("refused"):
		return "refused"
	case has("reset", "eof", "broken pipe"):
		return "reset"
	case has("unreachable", "no route"):
		return "unreachable"
	default:
		return "other"
	}
}

// Percentile is the nearest-rank percentile p (0..100) of ascending sorted.
func Percentile(sorted []int, p int) int {
	if len(sorted) == 0 {
		return 0
	}
	rank := int(math.Ceil(float64(p) / 100 * float64(len(sorted))))
	rank = min(max(rank, 1), len(sorted))
	return sorted[rank-1]
}

// LatencyStats is the LatencyStats of one source's rows.
func LatencyStats(rows []LatencyRow) Fields {
	var ok []int
	errs := map[string]int{}
	failed := 0
	for _, row := range rows {
		if row.Ms >= 0 {
			ok = append(ok, row.Ms)
			continue
		}
		failed++
		kind := row.ErrorKind
		if kind == "" {
			kind = "other"
		}
		errs[kind]++
	}
	sort.Ints(ok)
	stats := Fields{"ok": len(ok), "failed": failed}
	if len(ok) > 0 {
		stats["p50_ms"], stats["p90_ms"] = Percentile(ok, 50), Percentile(ok, 90)
		stats["min_ms"], stats["max_ms"] = ok[0], ok[len(ok)-1]
	}
	if failed > 0 {
		stats["errors"] = errs
	}
	return stats
}

// LatencyEvent is the type fields of one server's window: its rows by source.
func LatencyEvent(server string, window int64, rows []LatencyRow) Fields {
	bySource := map[string][]LatencyRow{}
	for _, row := range rows {
		bySource[row.Source] = append(bySource[row.Source], row)
	}
	sources := Fields{}
	for source, list := range bySource {
		sources[source] = LatencyStats(list)
	}
	return Fields{
		"server":       map[string]string{"name": truncate(server, MaxName)},
		"window_start": window,
		"sources":      sources,
	}
}

// LatencyEvents are the events of every window in rows, one per window and server, windows in order and servers by
// name within one.
func LatencyEvents(rows []LatencyRow) []Fields {
	type key struct {
		window int64
		server string
	}
	groups := map[key][]LatencyRow{}
	var keys []key
	for _, row := range rows {
		k := key{row.Window, row.Server}
		if _, found := groups[k]; !found {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], row)
	}
	slices.SortFunc(keys, func(a, b key) int {
		if a.window != b.window {
			if a.window < b.window {
				return -1
			}
			return 1
		}
		return strings.Compare(a.server, b.server)
	})
	events := make([]Fields, 0, len(keys))
	for _, k := range keys {
		events = append(events, LatencyEvent(k.server, k.window, groups[k]))
	}
	return events
}

// LatencyStore keeps the measurements of the windows not sent yet (Crown LatencyStore, a table of telemetry.db
// there). It has no lock of its own: the Tracker's guards it.
type LatencyStore struct {
	rows []LatencyRow
	// perWindow counts the rows of each window, for MaxRowsPerWindow.
	perWindow map[int64]int
}

// Add adds rows unless their window is full; returns how many were stored.
func (s *LatencyStore) Add(rows []LatencyRow) int {
	if s.perWindow == nil {
		s.perWindow = map[int64]int{}
	}
	stored := 0
	for _, row := range rows {
		if s.perWindow[row.Window] >= MaxRowsPerWindow {
			continue
		}
		s.rows = append(s.rows, row)
		s.perWindow[row.Window]++
		stored++
	}
	return stored
}

// Before are the rows of the windows that start before before.
func (s *LatencyStore) Before(before int64) []LatencyRow {
	var out []LatencyRow
	for _, row := range s.rows {
		if row.Window < before {
			out = append(out, row)
		}
	}
	return out
}

// DeleteBefore removes the rows of the windows that start before before.
func (s *LatencyStore) DeleteBefore(before int64) int {
	kept := s.rows[:0]
	for _, row := range s.rows {
		if row.Window >= before {
			kept = append(kept, row)
		} else {
			delete(s.perWindow, row.Window)
		}
	}
	n := len(s.rows) - len(kept)
	clear(s.rows[len(kept):])
	s.rows = kept
	return n
}

// Close turns every window that starts before before into events, one per window and server, through queue, and
// drops their rows. Returns the events made.
func (s *LatencyStore) Close(before int64, queue func(Fields)) int {
	events := LatencyEvents(s.Before(before))
	for _, fields := range events {
		queue(fields)
	}
	s.DeleteBefore(before)
	return len(events)
}

// Len is the number of rows kept.
func (s *LatencyStore) Len() int { return len(s.rows) }

// storedBucket is the rows of one window, server and source in the state blob: the delays, and the failures by kind.
type storedBucket struct {
	Window int64          `json:"window"`
	Server string         `json:"server"`
	Source string         `json:"source"`
	OK     []int          `json:"ok,omitempty"`
	Errors map[string]int `json:"errors,omitempty"`
}

var errBadLatency = errors.New("connection telemetry: the stored measurements are broken")

// save is the rows in the form of the state blob: a bucket per window, server and source, in a fixed order.
func (s *LatencyStore) save() []storedBucket {
	type key struct {
		window         int64
		server, source string
	}
	index := map[key]int{}
	var buckets []storedBucket
	for _, row := range s.rows {
		k := key{row.Window, row.Server, row.Source}
		i, found := index[k]
		if !found {
			i = len(buckets)
			index[k] = i
			buckets = append(buckets, storedBucket{Window: row.Window, Server: row.Server, Source: row.Source})
		}
		if row.Ms >= 0 {
			buckets[i].OK = append(buckets[i].OK, row.Ms)
		} else {
			if buckets[i].Errors == nil {
				buckets[i].Errors = map[string]int{}
			}
			buckets[i].Errors[row.ErrorKind]++
		}
	}
	return buckets
}

// loadLatency checks stored buckets whole before it takes them: a damaged or foreign one is an error.
func loadLatency(buckets []storedBucket) (LatencyStore, error) {
	var s LatencyStore
	perWindow := map[int64]int{}
	total := 0
	for _, b := range buckets {
		if b.Window < 0 || b.Window%WindowMs != 0 || len(b.Server) > 4*MaxName ||
			!latencySources[b.Source] || (len(b.OK) == 0 && len(b.Errors) == 0) {
			return LatencyStore{}, errBadLatency
		}
		count := len(b.OK)
		for kind, n := range b.Errors {
			if !probeErrorKinds[kind] || n <= 0 || n > MaxRowsPerWindow {
				return LatencyStore{}, errBadLatency
			}
			count += n
		}
		if perWindow[b.Window] += count; perWindow[b.Window] > MaxRowsPerWindow || total+count > maxStoredRows {
			return LatencyStore{}, errBadLatency
		}
		total += count
		var rows []LatencyRow
		for _, ms := range b.OK {
			if ms < 0 || ms > maxMs {
				return LatencyStore{}, errBadLatency
			}
			rows = append(rows, LatencyRow{Window: b.Window, Server: b.Server, Source: b.Source, Ms: ms})
		}
		kinds := make([]string, 0, len(b.Errors))
		for kind := range b.Errors {
			kinds = append(kinds, kind)
		}
		sort.Strings(kinds)
		for _, kind := range kinds {
			for range b.Errors[kind] {
				rows = append(rows, LatencyRow{Window: b.Window, Server: b.Server, Source: b.Source, Ms: -1, ErrorKind: kind})
			}
		}
		s.Add(rows)
	}
	return s, nil
}

// decodeStrict reads raw into into, refusing unknown fields and trailing data.
func decodeStrict(raw []byte, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil || decoder.More() {
		return errBadLatency
	}
	return nil
}
