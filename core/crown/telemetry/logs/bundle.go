// Package logs is the Пакет журнала of the telemetry (design D9, D10; contract `POST /v1/logs`): the zip support
// gets, its `meta.json`, the cut to the 2 MiB limit, the one pending bundle and what the answers of `/v1/logs` do to
// it. Pure logic: the request is a function the caller passes ([PostFunc]), the bundle lives in memory and is saved by
// the GUI through the state section ([State.Save], [State.Load]); the core never writes a file of it (PR #63).
//
// Every text of a bundle is cleaned before it is packed: [Build] takes the cleaning as a [Redact] and makes no bundle
// without it or when it fails. The texts themselves (the log, the «Починка» report) and the cleaning come from stage 3
// (#86, #93); sending and the API are #100.
//
// The behavior follows LogBundle.kt, TelemetryLogs.kt and SupportLog.kt of FolkiDevv/Crown (ADR 0003).
package logs

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
)

const (
	// MaxBytes is the compressed size of a bundle at most (the backend refuses over 4 MiB).
	MaxBytes = 2 * 1024 * 1024

	// RawLogMax is the log taken before cleaning: its newest part (cleaning costs per line; text compresses 5-10x
	// into 2 MiB).
	RawLogMax = 3 * 1024 * 1024

	// MaxMetaBytes is the size of `meta.json` at most (the backend refuses a bigger one with 400).
	MaxMetaBytes = 64 * 1024

	// MaxIdentities is the number of pairs at most (as in `Crown-Identity`).
	MaxIdentities = 16

	// The files of a bundle: the only names the backend gets.
	MetaName   = "meta.json"
	LogName    = "log.txt"
	ReportName = "report.json"
	ConfigName = "config.json"

	// The request headers of a bundle.
	HeaderIdentity = "Crown-Identity"
	HeaderLogID    = "Crown-Log-Id"

	// fitRounds is the rounds of cutting before the log is dropped whole.
	fitRounds = 12
)

// Names are the files a bundle may hold, in their order in the zip.
var Names = []string{MetaName, LogName, ReportName, ConfigName}

// Reason is why a bundle was made (`LogMeta.reason` of the contract).
type Reason string

const (
	ReasonButton Reason = "button"
	ReasonCrash  Reason = "crash"
	ReasonRepair Reason = "repair"
	ReasonRemote Reason = "remote"
)

// Valid reports whether r is one of the contract's reasons.
func (r Reason) Valid() bool {
	switch r {
	case ReasonButton, ReasonCrash, ReasonRepair, ReasonRemote:
		return true
	}
	return false
}

// Identity is a pair «hash of an Own subscription + HWID» (contract `Identity`): the same set goes in `meta.json`
// and in the `Crown-Identity` header.
type Identity struct {
	Sub  string `json:"sub"`
	HWID string `json:"hwid"`
}

var (
	subForm  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	hwidForm = regexp.MustCompile(`^[a-zA-Z0-9=-]{10,64}$`)
	uuidForm = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// Sendable reports whether the backend accepts the pair (its `Identity` patterns); any other could not go in the
// header either.
func (i Identity) Sendable() bool { return subForm.MatchString(i.Sub) && hwidForm.MatchString(i.HWID) }

// sendable reports whether the pairs can carry a bundle: at least one, at most [MaxIdentities], each sendable.
func sendable(identities []Identity) bool {
	if len(identities) == 0 || len(identities) > MaxIdentities {
		return false
	}
	for _, identity := range identities {
		if !identity.Sendable() {
			return false
		}
	}
	return true
}

// identitiesJSON is the pairs as the header and `meta.json` carry them.
func identitiesJSON(identities []Identity) string {
	if identities == nil {
		identities = []Identity{}
	}
	text, _ := json.Marshal(identities) // a slice of string pairs always marshals
	return string(text)
}

// Meta is `meta.json` of a bundle (contract `LogMeta`). ID is also `Crown-Log-Id` and Identities also
// `Crown-Identity` ([Headers]): the backend refuses the bundle (400) when they differ. Process is the process the log
// speaks of (`ui` or `core` on the desktop; for a crash the crashed one), Exception the crash's class, MarkedT the
// crash marker's time (ms UTC). Empty or zero optional fields are left out.
type Meta struct {
	ID             string     `json:"id"`
	Identities     []Identity `json:"identities"`
	Reason         Reason     `json:"reason"`
	VC             int64      `json:"vc"`
	VN             string     `json:"vn"`
	Core           string     `json:"core"`
	Process        string     `json:"process"`
	RemoteChangeID string     `json:"remote_change_id,omitempty"`
	CrashID        string     `json:"crash_id,omitempty"`
	Exception      string     `json:"exception,omitempty"`
	MarkedT        int64      `json:"marked_t,omitempty"`
}

// ErrMeta is a meta the backend would refuse: an id that is not a UUID, pairs it does not accept, another reason.
var ErrMeta = errors.New("logs: bad meta")

// normalized is m checked and with its free fields made safe, as TelemetryLogs.build does: a remote change id that is
// not a UUID and a crash id the backend refuses are left out, the exception is cut to 256 runes; control characters
// (a NUL makes the backend refuse the bundle) are taken out of the free strings.
func (m Meta) normalized() (Meta, error) {
	switch {
	case !uuidForm.MatchString(m.ID):
		return m, fmt.Errorf("%w: id is not a UUID", ErrMeta)
	case !sendable(m.Identities):
		return m, fmt.Errorf("%w: pairs the backend refuses", ErrMeta)
	case !m.Reason.Valid():
		return m, fmt.Errorf("%w: reason %q", ErrMeta, m.Reason)
	}
	m.Identities = append([]Identity(nil), m.Identities...)
	if !uuidForm.MatchString(m.RemoteChangeID) {
		m.RemoteChangeID = ""
	}
	if len(m.CrashID) > 64 || strings.IndexFunc(m.CrashID, unicode.IsControl) >= 0 {
		m.CrashID = ""
	}
	m.VN, m.Core, m.Process = noControl(m.VN), noControl(m.Core), noControl(m.Process)
	exception := []rune(noControl(m.Exception))
	if len(exception) > 256 {
		exception = exception[:256]
	}
	m.Exception = string(exception)
	return m, nil
}

// noControl is text without its control characters.
func noControl(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

// JSON is `meta.json` of m as it goes in the zip.
func (m Meta) JSON() ([]byte, error) {
	return json.Marshal(m)
}

// Headers are the request headers of a bundle: the same id and pairs as its `meta.json`.
func Headers(id string, identities []Identity) map[string]string {
	return map[string]string{HeaderIdentity: identitiesJSON(identities), HeaderLogID: id}
}

// Tail is the newest part of text of at most max bytes, starting at a whole line, with a first line saying how much
// went. UTF-8 safe: '\n' is never inside a multibyte character.
func Tail(text []byte, max int) []byte {
	if len(text) <= max {
		return text
	}
	if max < 0 {
		max = 0
	}
	start := len(text) - max
	if start > 0 && text[start-1] != '\n' {
		if i := bytes.IndexByte(text[start:], '\n'); i >= 0 {
			start += i + 1
		} else {
			start = len(text)
		}
	}
	marker := fmt.Sprintf("[%d bytes of older log lines cut]\n", start)
	out := make([]byte, 0, len(marker)+len(text)-start)
	return append(append(out, marker...), text[start:]...)
}

// file is one file of a bundle.
type file struct {
	name string
	data []byte
}

// pack is one zip of files in this order: deflate, plain names, no zip64, no comment.
func pack(files []file) ([]byte, error) {
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	writer.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(w, flate.BestCompression)
	})
	for _, f := range files {
		if !isName(f.name) {
			return nil, fmt.Errorf("logs: not a bundle file: %s", f.name)
		}
		w, err := writer.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func isName(name string) bool {
	for _, n := range Names {
		if n == name {
			return true
		}
	}
	return false
}

// ErrTooLarge is a bundle that does not fit [MaxBytes] even without its log: then there is no bundle.
var ErrTooLarge = errors.New("logs: bundle over the limit without the log")

// assemble is the bundle of meta, the cleaned log and the cleaned extra files, at most maxBytes: the log loses lines
// from its start until the zip fits. [ErrTooLarge] when it does not fit even without the log.
func assemble(meta Meta, log []byte, extra []file, maxBytes int) ([]byte, error) {
	metaJSON, err := meta.JSON()
	if err != nil {
		return nil, err
	}
	if len(metaJSON) > MaxMetaBytes {
		return nil, fmt.Errorf("%w: meta.json over %d bytes", ErrMeta, MaxMetaBytes)
	}
	build := func(keep int) ([]byte, error) {
		files := append([]file{{MetaName, metaJSON}, {LogName, Tail(log, keep)}}, extra...)
		return pack(files)
	}
	keep := len(log)
	for range fitRounds {
		bundle, err := build(keep)
		if err != nil {
			return nil, err
		}
		if len(bundle) <= maxBytes {
			return bundle, nil
		}
		if keep == 0 {
			return nil, ErrTooLarge
		}
		// In proportion with a margin, and at least an eighth less each round, so the rounds end.
		scaled := int(float64(keep) * float64(maxBytes) / float64(len(bundle)) * 0.9)
		keep = max(min(scaled, keep-keep/8-1), 0)
	}
	bundle, err := build(0)
	if err != nil {
		return nil, err
	}
	if len(bundle) > maxBytes {
		return nil, ErrTooLarge
	}
	return bundle, nil
}

// Redact cleans one text of a bundle (the report editor of stage 3, #86): servers, subscriptions and secrets out.
type Redact func([]byte) ([]byte, error)

// ErrNoRedact is a bundle asked for without its cleaning, or whose cleaning failed: nothing unclean ever leaves.
var ErrNoRedact = errors.New("logs: no cleaning, no bundle")

// Build is the zip of a bundle: `meta.json`, `log.txt` and, when given (non-nil), `report.json` and `config.json` of
// «Починка». The log is cut to its newest [RawLogMax] bytes, then every text goes through redact; then the log loses
// lines from its start until the zip is at most [MaxBytes]. No bundle ([ErrNoRedact]) without redact or when it fails
// on any text, none ([ErrTooLarge]) when it does not fit even without the log, none ([ErrMeta]) for a meta the backend
// would refuse. `meta.json` is not cleaned: the core makes it from its own pairs, ids, version and the crash's class
// name; the caller must not put free text (a crash message) in its fields.
func Build(meta Meta, log, report, config []byte, redact Redact) ([]byte, error) {
	if redact == nil {
		return nil, ErrNoRedact
	}
	meta, err := meta.normalized()
	if err != nil {
		return nil, err
	}
	clean := func(text []byte) ([]byte, error) {
		out, err := redact(text)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrNoRedact, err)
		}
		return out, nil
	}
	cleanLog, err := clean(Tail(log, RawLogMax))
	if err != nil {
		return nil, err
	}
	var extra []file
	for _, f := range []file{{ReportName, report}, {ConfigName, config}} {
		if f.data == nil {
			continue
		}
		data, err := clean(f.data)
		if err != nil {
			return nil, err
		}
		extra = append(extra, file{f.name, data})
	}
	return assemble(meta, cleanLog, extra, MaxBytes)
}

// The files of a «Починка» archive (CrownRepairExport, #93) and the backend's limits it must meet.
const (
	repairReportJSON = "report.json"
	repairReportText = "report.txt"
	repairCoreLog    = "core.log"
	repairConfig     = "config.json"

	// maxArchiveFiles and maxUnpacked are the backend's limits of a bundle zip (16 files, 32 MiB unpacked).
	maxArchiveFiles = 16
	maxUnpacked     = 32 * 1024 * 1024
)

// ErrArchive is a «Починка» archive that cannot become a bundle: not a zip, a file of another name, a method other
// than stored or deflate, a file over the contract's limits, no `report.json`.
var ErrArchive = errors.New("logs: bad repair archive")

// FromRepairArchive is the bundle of a «Починка» archive (CrownRepairExport, #93: `report.json`, `report.txt`,
// `core.log`, `config.json`). The archive comes back from the client, and its export cleaning (#86) keeps what the
// user may see but support may not (ports, profile names), so its files go through redact as in [Build]: `core.log`
// becomes `log.txt`, cut from its start so the whole zip is at most [MaxBytes]; `report.json` and `config.json` stay
// whole; `report.txt` (the same report for a reader) is left out, as the contract's bundle has no such file;
// `meta.json` is meta with the reason `repair`. An archive with a file of another name, a directory, a duplicate, an
// encrypted or zip64 entry, more than 16 files or more than 32 MiB unpacked is refused ([ErrArchive]); without redact
// or when it fails there is no bundle ([ErrNoRedact]).
func FromRepairArchive(archive []byte, meta Meta, redact Redact) ([]byte, error) {
	if redact == nil {
		return nil, ErrNoRedact
	}
	meta.Reason = ReasonRepair
	if _, err := meta.normalized(); err != nil {
		return nil, err
	}
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrArchive, err)
	}
	if len(reader.File) > maxArchiveFiles {
		return nil, fmt.Errorf("%w: %d files", ErrArchive, len(reader.File))
	}
	files := map[string][]byte{}
	budget := int64(maxUnpacked)
	for _, f := range reader.File {
		switch f.Name {
		case repairReportJSON, repairReportText, repairCoreLog, repairConfig:
		default:
			return nil, fmt.Errorf("%w: file %q", ErrArchive, f.Name)
		}
		if _, dup := files[f.Name]; dup {
			return nil, fmt.Errorf("%w: %s twice", ErrArchive, f.Name)
		}
		if err := plainEntry(f); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrArchive, err)
		}
		if int64(f.UncompressedSize64) > budget {
			return nil, fmt.Errorf("%w: over %d bytes unpacked", ErrArchive, maxUnpacked)
		}
		data, err := readAtMost(f, budget)
		if err != nil {
			return nil, err
		}
		budget -= int64(len(data))
		files[f.Name] = data
	}
	report, ok := files[repairReportJSON]
	if !ok {
		return nil, fmt.Errorf("%w: no %s", ErrArchive, repairReportJSON)
	}
	return Build(meta, files[repairCoreLog], report, files[repairConfig], redact)
}

// plainEntry checks an entry against the backend's rules: stored or deflate, not encrypted, no zip64 sizes.
func plainEntry(f *zip.File) error {
	if f.Method != zip.Store && f.Method != zip.Deflate {
		return fmt.Errorf("method %d of %s", f.Method, f.Name)
	}
	if f.Flags&0x41 != 0 || f.UncompressedSize64 >= 0xffffffff || f.CompressedSize64 >= 0xffffffff {
		return fmt.Errorf("encrypted or zip64 %s", f.Name)
	}
	return nil
}

// readAtMost reads f whole, refusing more than budget bytes whatever its header says.
func readAtMost(f *zip.File, budget int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrArchive, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, budget+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrArchive, f.Name, err)
	}
	if int64(len(data)) > budget {
		return nil, fmt.Errorf("%w: over %d bytes unpacked", ErrArchive, maxUnpacked)
	}
	return data, nil
}
