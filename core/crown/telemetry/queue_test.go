package telemetry

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// The queue's limits (Crown TelemetryStoreTest, without the two-process scenarios and the SQLite schema check: the
// queue lives in one process's memory).

const day = 24 * 60 * 60 * 1000

var nowT = int64(1_796_212_800_000)

// put queues an event with this id and body (a JSON string of it) at t, as the store tests insert rows.
func put(q *queue, id, body string, t int64) (insertResult, error) {
	raw, _ := json.Marshal(body)
	return q.insert(id, 42, "1.0.0-pre.3", t, nowT, func(int64) ([]byte, error) { return raw, nil })
}

// bodyOf is a body of exactly n bytes.
func bodyOf(n int) string { return strings.Repeat("x", n-2) }

func ids(events []QueuedEvent) []string {
	var out []string
	for _, e := range events {
		out = append(out, e.ID)
	}
	return out
}

func TestARepeatedIDIsIgnored(t *testing.T) {
	var q queue
	if r, _ := put(&q, "same", "one", nowT); r != inserted {
		t.Fatal(r)
	}
	if r, _ := put(&q, "same", "two", nowT); r != duplicate {
		t.Fatal(r)
	}
	rows := q.pending(10, MaxBytes)
	if len(rows) != 1 || string(rows[0].Body) != `"one"` || rows[0].VC != 42 {
		t.Fatal(rows)
	}
}

func TestSeqKeepsCountingAfterRowsAreRemoved(t *testing.T) {
	var q queue
	put(&q, "a", "", nowT)
	put(&q, "b", "", nowT)
	q.remove([]string{"a", "b"}, false)
	put(&q, "c", "", nowT)
	if rows := q.pending(1, MaxBytes); rows[0].Seq != 3 {
		t.Fatal(rows)
	}
}

func TestAnEventOver64KiBIsRejectedAndCounted(t *testing.T) {
	var q queue
	if r, err := put(&q, "max", bodyOf(MaxEventBytes), nowT); r != inserted || err != nil {
		t.Fatal(r, err)
	}
	if r, err := put(&q, "big", bodyOf(MaxEventBytes+1), nowT); r != tooBig || err != ErrEventTooBig {
		t.Fatal(r, err)
	}
	// UTF-8 bytes count, not characters.
	if r, _ := put(&q, "utf", strings.Repeat("я", 32*1024+1), nowT); r != tooBig {
		t.Fatal(r)
	}
	if len(q.events) != 1 || q.dropped != (Dropped{Rejected: 2}) {
		t.Fatal(len(q.events), q.dropped)
	}
}

// Desktop: the OS keeps no boot count, so the wall clock decides the age of every event (Crown's "another boot or an
// unknown one" case).
func TestSevenDaysCountByTheWallClock(t *testing.T) {
	var q queue
	put(&q, "old", "", nowT-7*day-1)
	put(&q, "fresh", "", nowT-6*day)
	put(&q, "old-too", "", nowT-8*day)
	if got := ids(q.pending(10, MaxBytes)); fmt.Sprint(got) != "[fresh]" {
		t.Fatal(got)
	}
	if q.dropped != (Dropped{Age: 2}) {
		t.Fatal(q.dropped)
	}
}

func TestTrimAgeDropsWhatAgedSinceItWasQueued(t *testing.T) {
	var q queue
	put(&q, "a", "", nowT)
	if n := q.trimAge(nowT + 8*day); n != 1 || len(q.events) != 0 || q.dropped.Age != 1 {
		t.Fatal(n, q.dropped)
	}
}

func TestTheOldestGoAbove5000Events(t *testing.T) {
	var q queue
	for i := 1; i <= 5003; i++ {
		put(&q, fmt.Sprint("e", i), "", nowT)
	}
	if len(q.events) != 5000 || q.events[0].ID != "e4" || q.dropped != (Dropped{Overflow: 3}) {
		t.Fatal(len(q.events), q.events[0].ID, q.dropped)
	}
}

func TestTheOldestGoAbove5MiB(t *testing.T) {
	var q queue
	// 80 events of 64 KiB are exactly 5 MiB; the 81st pushes the first out.
	for i := 1; i <= 81; i++ {
		put(&q, fmt.Sprint("e", i), bodyOf(MaxEventBytes), nowT)
	}
	if len(q.events) != 80 || q.bytes != 5<<20 || q.events[0].ID != "e2" || q.dropped.Overflow != 1 {
		t.Fatal(len(q.events), q.bytes, q.events[0].ID, q.dropped)
	}
}

func TestRemovedRowsCountAsRejectedOnlyWhenRefused(t *testing.T) {
	var q queue
	for i := 1; i <= 4; i++ {
		put(&q, fmt.Sprint("e", i), "", nowT)
	}
	if n := q.remove([]string{"e1", "e2", "unknown"}, false); n != 2 {
		t.Fatal(n)
	}
	if n := q.remove([]string{"e3", "e4"}, true); n != 2 {
		t.Fatal(n)
	}
	if q.dropped != (Dropped{Rejected: 2}) || len(q.events) != 0 || q.bytes != 0 || len(q.ids) != 0 {
		t.Fatal(q.dropped, q.bytes)
	}
}

func TestPendingGivesTheOldestVersionFirstWithinTheLimits(t *testing.T) {
	var q queue
	add := func(id string, vc int64) {
		q.insert(id, vc, "", nowT, nowT, func(int64) ([]byte, error) { return []byte(`"` + bodyOf(100) + `"`), nil })
	}
	add("a1", 1)
	add("b1", 2)
	add("a2", 1)
	add("a3", 1)
	if got := ids(q.pending(10, MaxBytes)); fmt.Sprint(got) != "[a1 a2 a3]" {
		t.Fatal(got)
	}
	if got := ids(q.pending(2, MaxBytes)); fmt.Sprint(got) != "[a1 a2]" {
		t.Fatal(got)
	}
	if got := ids(q.pending(10, 250)); fmt.Sprint(got) != "[a1 a2]" {
		t.Fatal(got)
	}
	q.remove([]string{"a1", "a2", "a3"}, false)
	if got := ids(q.pending(10, MaxBytes)); fmt.Sprint(got) != "[b1]" {
		t.Fatal(got)
	}
}

// An event over 7 days in the future (a wrong clock, or one set back since) would never age: it goes as age too.
func TestAnEventFarInTheFutureGoesAsAge(t *testing.T) {
	var q queue
	put(&q, "future", "", nowT+8*day)
	put(&q, "soon", "", nowT+6*day)
	if got := ids(q.pending(10, MaxBytes)); fmt.Sprint(got) != "[soon]" || q.dropped != (Dropped{Age: 1}) {
		t.Fatal(got, q.dropped)
	}
}
