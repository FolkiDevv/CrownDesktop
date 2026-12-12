package report

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"ThroneCore/crown/repair"
)

// MaxLog is the most of the client's log the archive keeps: a longer one is cut to its last MaxLog bytes, and
// report.txt says so.
const MaxLog = 5 << 20

// MaxConfig is the longest config the archive takes; a longer one is left out with a note.
const MaxConfig = 5 << 20

// Entries are the archive's files, in this order.
var Entries = []string{"report.txt", "report.json", "core.log", "config.json"}

// Redactor cleans a text of the archive of servers, subscriptions and secrets (core/crown/redact.Redactor). One
// instance cleans the whole archive, so a name has one label in every file.
type Redactor interface {
	RedactText(text string) string
}

// JSONRedactor also cleans a JSON document as a tree and keeps it valid JSON (redact.Redactor.RedactJSON). The JSON
// files of a Redactor without it are cleaned by RedactJSON.
type JSONRedactor interface {
	RedactJSON(text string) string
}

// Input is everything the archive is built from; nothing is read from the disk.
type Input struct {
	Results repair.Results
	// Verdict nil: the run was stopped before the end.
	Verdict *repair.Outcome
	Device  Device
	// Log: the client's log of the last minutes; Config: the final sing-box config of the connection.
	Log    string
	Config string
	// CreatedAt: when the run ended, epoch ms; names the archive.
	CreatedAt int64
}

// FileName is the archive's name: crown-repair-<local time>.zip.
func FileName(createdAt int64) string {
	return "crown-repair-" + time.UnixMilli(createdAt).Format("20060102-150405") + ".zip"
}

// Archive builds the zip of Entries, every file cleaned by redactor.
func Archive(in Input, redactor Redactor) ([]byte, error) {
	log, cut := TailLog(in.Log)
	var notes []string
	if cut {
		notes = append(notes, fmt.Sprintf("core.log: cut to its last %d MB, the client sent %d bytes", MaxLog>>20, len(in.Log)))
	}
	config := configJSON(in.Config)
	if len(in.Config) > MaxConfig {
		notes = append(notes, fmt.Sprintf("config.json: left out, the client sent %d bytes, more than %d MB", len(in.Config), MaxConfig>>20))
	}
	files := map[string]string{
		"report.txt":  Text(in.Results, in.Verdict, in.Device, in.CreatedAt, notes...),
		"report.json": JSON(in.Results, in.Verdict, in.Device, in.CreatedAt),
		"core.log":    log,
		"config.json": config,
	}
	var b bytes.Buffer
	archive := zip.NewWriter(&b)
	modified := time.UnixMilli(in.CreatedAt)
	for _, name := range Entries {
		w, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: modified})
		if err != nil {
			return nil, err
		}
		text := files[name]
		jsonRedactor, tree := redactor.(JSONRedactor)
		switch valid := json.Valid([]byte(text)); {
		case valid && tree:
			text = jsonRedactor.RedactJSON(text)
		case valid:
			text = RedactJSON(text, redactor)
		default:
			text = redactor.RedactText(text)
		}
		if _, err := w.Write([]byte(text)); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// TailLog is the log cut to its last MaxLog bytes, from the start of a line when one starts there (else of a UTF-8
// character); cut reports whether it was cut.
func TailLog(log string) (tail string, cut bool) {
	if len(log) <= MaxLog {
		return log, false
	}
	tail = log[len(log)-MaxLog:]
	if log[len(log)-MaxLog-1] == '\n' {
		return tail, true
	}
	if i := strings.IndexByte(tail, '\n'); i >= 0 && i < len(tail)-1 {
		return tail[i+1:], true
	}
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return tail, true
}

// configJSON is the config indented, or a JSON object with what is wrong with it.
func configJSON(config string) string {
	switch {
	case len(config) > MaxConfig:
		return `{"error": "config too large"}` + "\n"
	case config == "":
		return `{"error": "no config"}` + "\n"
	}
	var b bytes.Buffer
	if err := json.Indent(&b, []byte(config), "", "  "); err != nil {
		// Not JSON: kept as it came, it is cleaned all the same.
		return config
	}
	b.WriteByte('\n')
	return b.String()
}

// RedactJSON cleans a JSON text string by string: each string literal (keys too) is decoded, cleaned and written
// back, so a value that JSON escapes ("\"", "\\", "\/", "\u0026"…) is found all the same. Everything between the
// strings stays as it is.
func RedactJSON(text string, redactor Redactor) string {
	var b strings.Builder
	start := 0 // text[start:i] is not copied yet
	for i := 0; i < len(text); i++ {
		if text[i] != '"' {
			continue
		}
		end := i + 1
		for end < len(text) && text[end] != '"' {
			if text[end] == '\\' {
				end++
			}
			end++
		}
		if end >= len(text) {
			break
		}
		literal := text[i : end+1]
		var value string
		if err := json.Unmarshal([]byte(literal), &value); err == nil {
			if cleaned := redactor.RedactText(value); cleaned != value {
				encoded, _ := marshal(cleaned)
				b.WriteString(text[start:i])
				b.Write(encoded)
				start = end + 1
			}
		}
		i = end
	}
	b.WriteString(text[start:])
	return b.String()
}
