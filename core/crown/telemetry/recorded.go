package telemetry

import (
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"ThroneCore/crown/telemetry/crash"
)

// recordedIDRe is the id of an event built from a record: 128 bits in 32 lowercase hex digits, as NewID.
var recordedIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

var errBadRecorded = errors.New("telemetry: a recorded event needs a 32-hex id and the core or ui process")

// EmitRecorded queues an event the core builds from a record of an exit (a crash of the client or of the core, #99).
// The record gives the id, a hash of it, so the same record reported again after a restart is a duplicate the queue
// drops; process is the process the event is of (core or ui). Before the last switch-on (happened) and while
// telemetry is off it is not queued. It returns whether the event was queued.
func (t *Telemetry) EmitRecorded(id, process, eventType string, fields any, happened time.Time) (bool, error) {
	if !recordedIDRe.MatchString(id) || (process != ProcessCore && process != ProcessUI) {
		return false, errBadRecorded
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return false, err
	}
	var previous string
	if process == ProcessCore && eventType == "crash" {
		switch f := fields.(type) {
		case crash.Fields:
			previous = f.LegacyID()
		case *crash.Fields:
			if f != nil {
				previous = f.LegacyID()
			}
		}
	}
	return t.enqueueRecorded(id, eventType, raw, process, happened, false, previous)
}

// New is a process's telemetry with the given build values on the system clocks, for a test of another package; the
// core itself uses Std.
func New(config Config) *Telemetry {
	return newTelemetry(config, time.Now, monoNow, func() NetContext { return netContext() })
}
