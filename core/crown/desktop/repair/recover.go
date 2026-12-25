package repair

import (
	"errors"
	"fmt"

	shared "ThroneCore/crown/repair"
)

// ErrUnknownSetting: the store does not know the key (a record of another build).
var ErrUnknownSetting = errors.New("repair: unknown setting")

// Settings reads and writes the client's settings by the keys the journal names (direct_dns, remote_dns, vpn_mtu,
// the server, inbound_socks_port...). Read returns ErrUnknownSetting for a key it does not know; any other error is
// no answer, and nothing is written then.
type Settings interface {
	Read(key string) (string, error)
	Write(key, value string) error
}

// Recovery is what RecoverInterrupted did.
type Recovery struct {
	// Restored: put back to the value before the change.
	Restored int
	// Superseded: changed since by something else (the user): the newer value stays, the record goes.
	Superseded int
	// Failed: could not be read or written; the record stays for the next start.
	Failed int
	// Dropped: a setting this build does not know; the record goes.
	Dropped int
}

// Any reports whether there was anything to recover.
func (r Recovery) Any() bool { return r.Restored+r.Superseded+r.Failed+r.Dropped > 0 }

// RecoverInterrupted runs at the start of the client, before the first connection: it puts back every change a run
// of «Починка» left in file (the client crashed or was killed before the change was kept or put back), newest first,
// compare and set — only while the setting still holds the value the run wrote, so a change the user made since
// stays. The chain rule of a setting holds. log gets one line per change; the lines name keys, never values.
//
// An unreadable file is an error and nothing is touched: the caller must not start the connection on a half-known
// state of the settings without saying so.
func RecoverInterrupted(file *JournalFile, settings Settings, log func(string)) (Recovery, error) {
	var res Recovery
	say := func(format string, args ...any) {
		if log != nil {
			log(fmt.Sprintf(format, args...))
		}
	}
	records, err := file.Records()
	if err != nil {
		return res, err
	}
	j := NewJournal(file)
	j.OnRestoreFailed = func(e *Entry, err error) {
		say("repair recovery: %s %s not put back: %s", e.Kind, e.Key, errorWord(err))
	}
	j.OnSuperseded = func(e *Entry) {
		res.Superseded++
		say("repair recovery: %s %s changed since, kept", e.Kind, e.Key)
	}
	for _, r := range records {
		if _, err := settings.Read(r.Setting); errors.Is(err, ErrUnknownSetting) {
			res.Dropped++
			say("repair recovery: unknown setting %s, dropped", r.Setting)
			_ = file.Remove(r.ID)
			continue
		}
		r := r
		_, _ = j.Record(shared.Step(r.Step), shared.Fix(r.Kind), RecordOptions{
			KeepIf:   shared.Step(r.KeepIf),
			Key:      r.Setting,
			RecordID: r.ID,
			StillOurs: func() (bool, error) {
				now, err := settings.Read(r.Setting)
				if err != nil {
					return false, err
				}
				return now == r.After, nil
			},
		}, func() error {
			if err := settings.Write(r.Setting, r.Before); err != nil {
				return err
			}
			say("repair recovery: %s %s put back", r.Kind, r.Setting)
			return nil
		})
	}
	restored := j.RestoreAll()
	res.Restored = len(restored) - res.Superseded
	res.Failed = len(j.Applied())
	return res, nil
}

// errorWord is an error for a log line without the values it may quote.
func errorWord(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, ErrUnknownSetting):
		return "unknown_setting"
	case errors.Is(err, ErrJournalUnreadable):
		return "journal_unreadable"
	default:
		return "write_failed"
	}
}
