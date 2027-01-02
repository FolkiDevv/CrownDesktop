package storage

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf16"
)

// THRN archives as BackupArchive.cpp writes them: "THRN", a uint32 format version, the metadata JSON as a QString,
// then a QMap<QString, QByteArray> of files, all through a little-endian Qt_6_0 QDataStream.
const (
	thrnMagic = "THRN"
	// ThrnFormatVersion is the version Go writes; it reads 1 and 2, as Qt does.
	ThrnFormatVersion  = 2
	thrnContentVersion = 2
	qtNull             = 0xFFFFFFFF
)

// Errors of a THRN read, worded as Qt's.
var (
	ErrNotThrn      = errors.New("Not a valid Throne backup file.")
	ErrThrnDamaged  = errors.New("The backup file is damaged or incomplete.")
	ErrThrnNewer    = errors.New("Unsupported backup format version: this backup may have been created with a newer version of the application.")
	ErrThrnTooLarge = errors.New("the backup file is too large")
	ErrThrnNothing  = errors.New("This backup file does not contain any restorable data.")
)

// MaxArchiveSize bounds what ReadArchive accepts; a larger archive is refused before it is read into memory.
var MaxArchiveSize int64 = 512 << 20

// Parts of a backup, as Configs::BackupParts.
type Parts struct {
	Profiles bool `json:"profiles"`
	Routes   bool `json:"routes"`
	Settings bool `json:"settings"`
	OTP      bool `json:"otp"`
	IPLists  bool `json:"ipLists"`
	Icons    bool `json:"icons"`
}

// AnyDB reports whether a part lives in the database.
func (p Parts) AnyDB() bool { return p.Profiles || p.Routes || p.Settings || p.OTP || p.IPLists }

// Any reports whether any part is set.
func (p Parts) Any() bool { return p.AnyDB() || p.Icons }

// AllParts selects everything.
var AllParts = Parts{true, true, true, true, true, true}

// Archive is a decoded THRN file. Meta keeps keys Go does not know, so a rewrite does not lose them.
type Archive struct {
	Version uint32
	Meta    map[string]json.RawMessage
	Files   map[string][]byte
}

// Parts is what the archive can restore, as BackupPartsFromMeta decides it.
func (a *Archive) Parts() Parts {
	_, hasDB := a.Files["database"]
	hasIcons := false
	for k := range a.Files {
		if strings.HasPrefix(k, "icons/") {
			hasIcons = true
			break
		}
	}
	raw, ok := a.Meta["parts"]
	if a.Version < 2 || !ok {
		return Parts{Profiles: hasDB, Routes: hasDB, Settings: hasDB, Icons: hasIcons}
	}
	// QJsonObject uses exact keys and keeps the last value. In particular,
	// a later null or string cancels an earlier true, even when another
	// part is valid. Struct decoding would fold case and retain stale flags.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Parts{}
	}
	enabled := func(key string) bool { return string(fields[key]) == "true" }
	return Parts{
		Profiles: hasDB && enabled("profiles"),
		Routes:   hasDB && enabled("routes"),
		Settings: hasDB && enabled("settings"),
		OTP:      hasDB && enabled("otp"),
		IPLists:  hasDB && enabled("ipLists"),
		Icons:    hasIcons && enabled("icons"),
	}
}

// ReadArchive decodes a THRN v1 or v2 stream of at most MaxArchiveSize bytes.
func ReadArchive(r io.Reader) (*Archive, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxArchiveSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > MaxArchiveSize {
		return nil, ErrThrnTooLarge
	}
	d := &qtReader{b: data}
	if len(data) < 4 || string(data[:4]) != thrnMagic {
		return nil, ErrNotThrn
	}
	d.p = 4
	version, ok := d.u32()
	if !ok {
		return nil, ErrNotThrn
	}
	if version < 1 || version > ThrnFormatVersion {
		return nil, fmt.Errorf("%w (version %d)", ErrThrnNewer, version)
	}
	a := &Archive{Version: version, Meta: map[string]json.RawMessage{}, Files: map[string][]byte{}}
	metaJSON, ok := d.str()
	if !ok {
		return nil, ErrThrnDamaged
	}
	n, ok := d.u32()
	if !ok {
		return nil, ErrThrnDamaged
	}
	for i := uint32(0); i < n; i++ {
		k, ok1 := d.str()
		v, ok2 := d.bytes()
		if !ok1 || !ok2 {
			return nil, ErrThrnDamaged
		}
		a.Files[k] = v
	}
	if metaJSON != "" {
		if err := json.Unmarshal([]byte(metaJSON), &a.Meta); err != nil || a.Meta == nil {
			return nil, ErrThrnDamaged
		}
	}
	if !a.Parts().Any() {
		return nil, ErrThrnNothing
	}
	return a, nil
}

// WriteArchive encodes a THRN v2 archive. meta gets backup_version and parts set from parts; other keys are kept.
func WriteArchive(w io.Writer, meta map[string]json.RawMessage, parts Parts, files map[string][]byte) error {
	m := map[string]json.RawMessage{}
	for k, v := range meta {
		m[k] = v
	}
	m["backup_version"], _ = json.Marshal(thrnContentVersion)
	m["parts"], _ = json.Marshal(parts)
	metaJSON, err := json.Marshal(m)
	if err != nil {
		return err
	}
	bw := bufio.NewWriter(w)
	bw.WriteString(thrnMagic)
	putU32(bw, ThrnFormatVersion)
	putStr(bw, string(metaJSON))
	putU32(bw, uint32(len(files)))
	// QMap iterates in key order (QString::operator<, UTF-16 code units).
	keys := sortedKeys(files)
	sort.SliceStable(keys, func(i, j int) bool { return utf16Less(keys[i], keys[j]) })
	for _, k := range keys {
		putStr(bw, k)
		putU32(bw, uint32(len(files[k])))
		bw.Write(files[k])
	}
	return bw.Flush()
}

func utf16Less(a, b string) bool {
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			return ua[i] < ub[i]
		}
	}
	return len(ua) < len(ub)
}

func putU32(w *bufio.Writer, v uint32) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	w.Write(b[:])
}

func putStr(w *bufio.Writer, s string) {
	u := utf16.Encode([]rune(s))
	putU32(w, uint32(len(u)*2))
	for _, c := range u {
		w.WriteByte(byte(c))
		w.WriteByte(byte(c >> 8))
	}
}

type qtReader struct {
	b []byte
	p int
}

func (d *qtReader) u32() (uint32, bool) {
	if len(d.b)-d.p < 4 {
		return 0, false
	}
	v := binary.LittleEndian.Uint32(d.b[d.p:])
	d.p += 4
	return v, true
}

// bytes reads a QByteArray; a null one (0xFFFFFFFF) reads as empty.
func (d *qtReader) bytes() ([]byte, bool) {
	n, ok := d.u32()
	if !ok {
		return nil, false
	}
	if n == qtNull {
		return []byte{}, true
	}
	if uint64(len(d.b)-d.p) < uint64(n) {
		return nil, false
	}
	v := bytes.Clone(d.b[d.p : d.p+int(n)])
	d.p += int(n)
	return v, true
}

func (d *qtReader) str() (string, bool) {
	n, ok := d.u32()
	if !ok {
		return "", false
	}
	if n == qtNull {
		return "", true
	}
	if n%2 != 0 || uint64(len(d.b)-d.p) < uint64(n) {
		return "", false
	}
	u := make([]uint16, n/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(d.b[d.p+2*i:])
	}
	d.p += int(n)
	return string(utf16.Decode(u)), true
}
