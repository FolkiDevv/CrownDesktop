package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// LockMode is the owner mode Go writes into Qt's lock file.
const LockMode = "crown-go"

// ErrBlocked means a preflight found a blocker: nothing was changed.
var ErrBlocked = errors.New("storage: the transfer is blocked")

// DeviceSettingKeys are the settings of Scope::Device in SettingsSchema.cpp: they stay with this device, never go
// into a user export and survive a partial restore.
var DeviceSettingKeys = []string{"webdav_server", "webdav_user", "webdav_pass", "webdav_path", "webdav_use_proxy",
	"device_id", "device_name", "sub_announce_seen", "system_proxy_enabled", "tun_mode_enabled", "remember_enable",
	"disable_mixed_inbound", "tun_local_proxy", "inbound_address", "inbound_socks_port", "random_inbound_port",
	"inbound_auth", "inbound_user", "inbound_pass"}

// PreflightReport is the result of a read-only compatibility check.
type PreflightReport struct {
	Inventory Inventory
	Owner     *Owner
	DB        *DBReport
	Findings  []Finding
	qt        *qtSource
}

// Blocked reports whether the transfer must stop before any change.
func (p *PreflightReport) Blocked() bool {
	for _, f := range p.Findings {
		if f.Severity == Blocker {
			return true
		}
	}
	return p.DB != nil && p.DB.Blocked()
}

// Preflight checks configDir without writing into it: copies go to workDir (outside the config directory).
func Preflight(configDir, workDir string, support Support) (*PreflightReport, error) {
	inv, err := TakeInventory(configDir)
	if err != nil {
		return nil, err
	}
	rep := &PreflightReport{Inventory: inv}
	db := filepath.Join(configDir, "crown.db")
	info, statErr := os.Lstat(db)
	hasDB := statErr == nil && (info.Size() > 0 || exists(db+"-wal"))
	source := identifyQtSource(inv)
	data, settingsErr := readCrownSettings(configDir)
	if settingsErr != nil {
		rep.Findings = append(rep.Findings, Finding{Blocker, "crown_settings", "the Crown settings cannot be read"})
	} else if finding := support.settingsBlocker(data, hasDB); finding != nil {
		rep.Findings = append(rep.Findings, *finding)
	}
	if o, ok := ReadOwner(configDir); ok {
		rep.Owner = &o
	}
	for _, e := range inv.Entries {
		if e.Class == ClassUnknown {
			rep.Findings = append(rep.Findings, Finding{Warning, "unknown_entry", e.Path + " is not known and is kept as it is"})
		}
		if e.Kind == "link" {
			rep.Findings = append(rep.Findings, Finding{Blocker, "link", e.Path + " is a link: exclusive ownership of its target cannot be confirmed"})
		}
	}
	if _, err := os.Stat(journalPath(configDir)); err == nil {
		rep.Findings = append(rep.Findings, Finding{Warning, "journal", "an unfinished change journal waits for recovery"})
	}
	if err := ensureSpace(workDir, inv.Size("")*2+1<<20); err != nil {
		rep.Findings = append(rep.Findings, Finding{Blocker, "space", err.Error()})
		return rep, nil
	}
	if errors.Is(statErr, os.ErrNotExist) && !exists(db+"-wal") && !exists(db+"-journal") {
		return rep, nil
	}
	if statErr != nil || !info.Mode().IsRegular() {
		rep.Findings = append(rep.Findings, Finding{Blocker, "database", "the Crown database cannot be read"})
		return rep, nil
	}
	tmp, err := os.MkdirTemp(workDir, "crown-preflight-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	snap, err := SnapshotDatabase(db, filepath.Join(tmp, "crown.db"))
	if errors.Is(err, ErrSourceChanged) {
		rep.Findings = append(rep.Findings, Finding{Blocker, "busy", "another owner is writing the database"})
		return rep, nil
	}
	if err != nil {
		rep.Findings = append(rep.Findings, Finding{Blocker, "snapshot", err.Error()})
		return rep, nil
	}
	rep.DB, err = ValidateDatabase(snap.Path, support)
	if err == nil && source != nil && !rep.Blocked() {
		source.sums = snap.Sources
		if data != nil {
			source.sums[crownSettings] = fmt.Sprintf("%x", sha256.Sum256(data))
		}
		rep.qt = source
	}
	return rep, err
}

// Session is Go's exclusive ownership of a config directory.
type Session struct {
	ConfigDir string
	Lock      *Lock
	Recovered RecoverResult
}

// Open takes the lock and finishes an interrupted change. Without exclusive ownership it returns an error and
// writes nothing.
func Open(configDir string) (*Session, error) {
	if info, err := os.Stat(configDir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("storage: %s is not a directory", configDir)
	}
	l, err := Acquire(configDir, LockMode)
	if err != nil {
		return nil, err
	}
	s := &Session{ConfigDir: l.ConfigDir(), Lock: l}
	if s.Recovered, err = Recover(l, s.ConfigDir); err != nil {
		l.Release()
		return nil, err
	}
	return s, nil
}

// Close releases the lock, handing the directory back to whoever starts next (Qt included).
func (s *Session) Close() error { return s.Lock.Release() }

// ReturnPoint is the reversal backup made before Go's first change: every file as Qt left it, device data
// included, kept inside the config directory and never exported.
type ReturnPoint struct {
	reference string            // set only after saving or loading the pinned manifest
	Dir       string            `json:"-"`
	Created   int64             `json:"created"`
	Files     map[string]string `json:"files"`  // path -> SHA-256 of the copy
	Tables    []string          `json:"tables"` // crown.db tables at the time
}

// Begin runs the preflight under the lock, stops on a blocker, and makes the return point.
func (s *Session) Begin(support Support) (*ReturnPoint, *PreflightReport, error) {
	if err := RequireHeld(s.Lock, s.ConfigDir); err != nil {
		return nil, nil, err
	}
	// The preflight works outside the config directory: a blocked transfer leaves no trace in it.
	work, err := os.MkdirTemp("", "crown-preflight-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(work)
	return s.beginLocked(support, work)
}

// The caller holds the config lock and owns work until verification finishes.
// A pending removal on Windows must not leave scratch entries in the point.
func (s *Session) beginLocked(support Support, work string) (*ReturnPoint, *PreflightReport, error) {
	rep, err := Preflight(s.ConfigDir, work, support)
	if err != nil {
		return nil, nil, err
	}
	if rep.Blocked() {
		return nil, rep, ErrBlocked
	}
	if err := ensureSpace(s.ConfigDir, rep.Inventory.Size("")+1<<20); err != nil {
		return nil, rep, err
	}
	root := filepath.Join(s.ConfigDir, "crown", returnDirName)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, rep, err
	}
	rp := &ReturnPoint{Created: time.Now().Unix(), Files: map[string]string{}}
	rp.Dir = filepath.Join(root, time.Now().UTC().Format(pointTime))
	if err := os.Mkdir(rp.Dir, 0o700); err != nil {
		return nil, rep, err
	}
	fail := func(err error) (*ReturnPoint, *PreflightReport, error) {
		os.RemoveAll(rp.Dir)
		return nil, rep, err
	}
	for _, e := range rep.Inventory.Entries {
		if e.Dir || e.Class == ClassControl || e.Kind == "link" || strings.HasPrefix(e.Path, "crown/"+returnDirName+"/") {
			continue
		}
		dst := filepath.Join(rp.Dir, "files", filepath.FromSlash(e.Path))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return fail(err)
		}
		src := filepath.Join(s.ConfigDir, filepath.FromSlash(e.Path))
		if e.Kind == "database" && e.Size > 0 {
			if _, err := snapshotDatabase(src, dst, work); err != nil {
				return fail(err)
			}
		} else if _, err := copyFile(src, dst); err != nil {
			var pathErr *os.PathError
			if runtime.GOOS == "windows" && errors.As(err, &pathErr) && pathErr.Path == src && vanishedSQLiteTemp(e.Path, err) {
				continue
			}
			return fail(err)
		}
		sum, err := fileSHA256(dst)
		if err != nil {
			return fail(err)
		}
		rp.Files[e.Path] = sum
	}
	if rep.DB != nil {
		rp.Tables = sortedKeys(rep.DB.Tables)
	}
	data, _ := json.MarshalIndent(rp, "", " ")
	if err := writeAtomic(filepath.Join(rp.Dir, "manifest.json"), data); err != nil {
		return fail(err)
	}
	rp.reference = returnReference(rp.Dir, data)
	if err := s.verifyReturnPoint(rp); err != nil {
		return fail(err)
	}
	return rp, rep, nil
}

// Snapshot makes a validated copy of the live crown.db in dir (outside Qt's files) for Go to change.
func (s *Session) Snapshot(dir string, support Support) (*Snapshot, *DBReport, error) {
	if err := RequireHeld(s.Lock, s.ConfigDir); err != nil {
		return nil, nil, err
	}
	snap, err := SnapshotDatabase(filepath.Join(s.ConfigDir, "crown.db"), filepath.Join(dir, "crown.db"))
	if err != nil {
		return nil, nil, err
	}
	rep, err := ValidateDatabase(snap.Path, support)
	if err != nil {
		return nil, nil, err
	}
	if snap.keep, err = takeConserved(snap.Path, support); err != nil {
		return nil, nil, err
	}
	return snap, rep, nil
}

// ErrConflict means the live database changed after the copy a change was made on.
var ErrConflict = errors.New("storage: the database changed since the copy this change was made on")

// ReplaceDatabase puts a changed copy in place of crown.db, together with the other files, through the journal.
// base is the snapshot the copy came from; the live database must still match it. The new copy must pass
// validation without a blocker. Qt's WAL is checkpointed first, so no stale -wal applies to the new file.
//
// Records Go does not run, tables it does not know and the device settings must come out unchanged
// (ErrNotConserved). crown.json in other is merged into the current file: fields Go does not set are kept.
func (s *Session) ReplaceDatabase(base *Snapshot, changed string, other map[string][]byte, support Support) error {
	return s.replaceDatabase(base, changed, other, support, conservation{})
}

func (s *Session) replaceDatabase(base *Snapshot, changed string, other map[string][]byte, support Support, allow conservation) error {
	if err := RequireHeld(s.Lock, s.ConfigDir); err != nil {
		return err
	}
	if base == nil || base.keep == nil {
		return errors.New("storage: a change needs a base taken by Session.Snapshot")
	}
	for rel := range other {
		// Only these companion files are portable. Deny aliases on
		// case-insensitive filesystems, SQLite side files and device data.
		if rel != crownSettings && !(strings.HasPrefix(rel, "icons/") && qtIcon(strings.TrimPrefix(rel, "icons/"))) {
			return fmt.Errorf("storage: %s is not written by a change", rel)
		}
	}
	live := filepath.Join(s.ConfigDir, "crown.db")
	if err := s.checkSources(base); err != nil {
		return err
	}
	// A caller may still have the working copy open in WAL mode. Fold
	// its committed pages into a private image and validate the same
	// bytes that will be installed, never just the main file.
	tmp, err := os.MkdirTemp("", "crown-candidate-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	candidate, err := SnapshotDatabase(changed, filepath.Join(tmp, "crown.db"))
	if err != nil {
		return err
	}
	changed = candidate.Path
	rep, err := ValidateDatabase(changed, support)
	if err != nil {
		return err
	}
	if rep.Blocked() {
		return fmt.Errorf("%w: %s", ErrBlocked, firstBlocker(rep.Findings))
	}
	after, err := takeConserved(changed, support)
	if err != nil {
		return err
	}
	if err := base.keep.check(after, allow); err != nil {
		return err
	}
	data, err := os.ReadFile(changed)
	if err != nil {
		return err
	}
	files := map[string][]byte{"crown.db": data}
	current, err := readCrownSettings(s.ConfigDir)
	if err != nil {
		return err
	}
	for k, v := range other {
		if k == crownSettings {
			if v, err = MergeCrownJSON(current, v); err != nil {
				return err
			}
			current = v
		}
		files[k] = v
	}
	if finding := support.settingsBlocker(current, true); finding != nil {
		return fmt.Errorf("%w: %s", ErrBlocked, finding.Code)
	}
	if err := checkpointLive(live); err != nil {
		return err
	}
	return CommitFiles(s.Lock, s.ConfigDir, files)
}

// Include appearances and disappearances of SQLite side files in the comparison.
func (s *Session) checkSources(base *Snapshot) error {
	for _, name := range []string{"crown.db", "crown.db-wal", "crown.db-journal"} {
		path := filepath.Join(s.ConfigDir, name)
		want, known := base.Sources[name]
		info, err := os.Lstat(path)
		if !known && name != "crown.db" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !known || !info.Mode().IsRegular() {
			return ErrConflict
		}
		if got, err := fileSHA256(path); err != nil || got != want {
			return ErrConflict
		}
	}
	return nil
}

// checkpointLive folds Qt's WAL into crown.db and removes it, as Qt does on a clean close. Only under the lock.
func checkpointLive(path string) error {
	if !exists(path+"-wal") && !exists(path+"-journal") {
		return nil
	}
	db, err := openSQLite(path)
	if err != nil {
		return err
	}
	var busy, pages, written int
	err = db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &pages, &written)
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if busy != 0 || pages != written {
		return ErrConflict
	}
	if info, err := os.Stat(path + "-wal"); err == nil && info.Size() > 0 {
		return errors.New("storage: the WAL could not be checkpointed")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// SQLite owns both side files. If they persist after Close, another
	// reader can still be using the original database.
	if exists(path+"-wal") || exists(path+"-shm") {
		return ErrConflict
	}
	return nil
}

// ReturnPlan says whether Qt can take the data back as it is.
type ReturnPlan struct {
	// Compatible: Qt reads the current data; returning is releasing the lock.
	Compatible bool
	// DeviceChanged cannot be resolved by restoring portable data.
	DeviceChanged bool
	// Incompatible lists what Go added that Qt does not know (tables outside Qt's schema and the return point).
	Incompatible []string
	// Choices are offered when not compatible. Nothing is chosen automatically: no silent roll back to the older
	// return point.
	Choices []string
}

// PlanReturn compares the current data with Qt's schema and the return point.
func (s *Session) PlanReturn(rp *ReturnPoint, workDir string) (*ReturnPlan, error) {
	if err := RequireHeld(s.Lock, s.ConfigDir); err != nil {
		return nil, err
	}
	if rp == nil {
		return nil, ErrConflict
	}
	// A damaged point must not authorize a handover or offer a restore.
	if err := s.verifyReturnPoint(rp); err != nil || rp.Files["crown.db"] == "" {
		return &ReturnPlan{Incompatible: []string{"the return point could not be verified"}, Choices: []string{"export", "keep-go"}}, nil
	}
	tmp, err := os.MkdirTemp(workDir, "crown-return-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	// The plan reports what Qt can read, not what Go can run: Go's support is not checked here.
	snap, rep, err := s.Snapshot(tmp, Support{})
	if err != nil {
		return nil, err
	}
	plan := &ReturnPlan{}
	before := map[string]bool{}
	for _, t := range rp.Tables {
		before[t] = true
		if _, ok := rep.Tables[t]; !ok {
			plan.Incompatible = append(plan.Incompatible, "missing table "+t)
		}
	}
	for _, t := range rep.UnknownTables {
		if !before[t] {
			plan.Incompatible = append(plan.Incompatible, "table "+t)
		}
	}
	if rep.Integrity != "ok" {
		plan.Incompatible = append(plan.Incompatible, "integrity: "+rep.Integrity)
	}
	if rep.Integrity == "ok" {
		// SQLite must never open the original return point or any neighbours of it.
		rpDB, err := s.copyReturnDB(rp, tmp)
		if err != nil {
			return nil, err
		}
		changes, changed, err := returnValueChanges(rpDB, rep, snap.Path)
		if err != nil {
			return nil, err
		}
		plan.DeviceChanged = changed
		plan.Incompatible = append(plan.Incompatible, changes...)
	}
	plan.Compatible = len(plan.Incompatible) == 0
	if !plan.Compatible {
		plan.Choices = []string{"export", "keep-go", "restore-return-point"}
	}
	return plan, nil
}

// ReturnChoice is the user's explicit decision for an incompatible return.
type ReturnChoice struct {
	// ExportPath is where the current data was exported first; required, so nothing new is lost silently.
	ExportPath string
	Confirmed  bool
	// Only the interactive flow requires the exact new archive it displayed.
	exportDigest string
}

// ExportIntact checks the archive produced by this dialog, independent of
// the portable data comparison that RestoreReturnPoint must still perform.
func (c ReturnChoice) ExportIntact() bool {
	if c.exportDigest == "" {
		return false
	}
	info, err := os.Lstat(c.ExportPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxArchiveSize {
		return false
	}
	digest, err := fileSHA256(c.ExportPath)
	return err == nil && digest == c.exportDigest
}

func (s *Session) copyReturnDB(rp *ReturnPoint, tmp string) (string, error) {
	data, err := s.readReturnFile(rp, "crown.db")
	if err != nil {
		return "", err
	}
	if len(data) == 0 {
		return "", ErrConflict
	}
	path := filepath.Join(tmp, "saved.db")
	return path, os.WriteFile(path, data, 0o600)
}

// RestoreReturnPoint restores portable Qt data only on explicit confirmation
// after a complete export. The local backup also contains device files,
// queues, repair state and caches. None of those should be replayed.
func (s *Session) RestoreReturnPoint(rp *ReturnPoint, choice ReturnChoice) error {
	if !choice.Confirmed || choice.ExportPath == "" || !exists(choice.ExportPath) {
		return errors.New("storage: restoring the return point needs an export of the current data and a confirmed choice")
	}
	if err := RequireHeld(s.Lock, s.ConfigDir); err != nil {
		return err
	}
	if err := s.checkExportLocation(choice.ExportPath); err != nil {
		return err
	}
	if rp == nil || choice.exportDigest != "" && !choice.ExportIntact() {
		return ErrConflict
	}
	if err := s.verifyReturnPoint(rp); err != nil {
		return err
	}
	info, err := os.Lstat(choice.ExportPath)
	if err != nil || !info.Mode().IsRegular() {
		return ErrConflict
	}
	f, err := os.Open(choice.ExportPath)
	if err != nil {
		return err
	}
	if !singleReturnFile(f) {
		f.Close()
		return ErrConflict
	}
	archive, err := ReadArchive(f)
	f.Close()
	if err != nil {
		return fmt.Errorf("storage: the export of the current data cannot be read back: %w", err)
	}
	// Compare the portable contents, not timestamps in the THRN header.
	// Rebuild them while we hold the same exclusive session as the restore.
	tmp, err := os.MkdirTemp("", "crown-restore-point-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	base, err := s.exportBase(AllParts, tmp)
	if err != nil {
		return err
	}
	// Strip only a copy. We need the device fields of the exact snapshot
	// used for the export comparison, including committed WAL pages.
	full := filepath.Join(tmp, "current.db")
	if _, err := copyFile(base.db.Path, full); err != nil {
		return err
	}
	current, parts, err := s.exportContents(AllParts, base)
	if err != nil {
		return err
	}
	if archive.Parts() != parts || len(archive.Files) != len(current) {
		return ErrConflict
	}
	for path, data := range current {
		if saved, ok := archive.Files[path]; !ok || !bytes.Equal(saved, data) {
			return ErrConflict
		}
	}
	files, err := s.returnFiles(rp, tmp, full, base.settings)
	if err != nil {
		return err
	}
	if choice.exportDigest != "" && !choice.ExportIntact() {
		return ErrConflict
	}
	if err := s.checkSources(base.db); err != nil {
		return err
	}
	if now, err := readCrownSettings(s.ConfigDir); err != nil || !bytes.Equal(now, base.settings) {
		return ErrConflict
	}
	if err := checkpointLive(filepath.Join(s.ConfigDir, "crown.db")); err != nil {
		return err
	}
	return CommitFiles(s.Lock, s.ConfigDir, files)
}

func (s *Session) returnFiles(rp *ReturnPoint, tmp, full string, settings []byte) (map[string][]byte, error) {
	saved, err := s.copyReturnDB(rp, tmp)
	if err != nil {
		return nil, err
	}
	// An unchanged profile ID does not imply the same traffic mode,
	// managed routing or service choices. Compare the portable preference
	// objects before substituting the current device's connection method.
	files := map[string][]byte{}
	clearResume := settings != nil
	if _, ok := rp.Files[crownSettings]; ok {
		raw, err := s.readReturnFile(rp, crownSettings)
		if err != nil {
			return nil, err
		}
		if files[crownSettings], err = returnCrownJSON(raw, settings); err != nil {
			return nil, err
		}
		clearResume = true
		if settings != nil {
			before, err := portableSettings(settings)
			if err != nil {
				return nil, err
			}
			after, err := portableSettings(raw)
			if err != nil {
				return nil, err
			}
			clearResume = !bytes.Equal(before, after)
		}
	}
	if err := prepareReturnDatabaseWithResume(saved, full, clearResume); err != nil {
		return nil, err
	}
	// Fold committed changes before checking and installing the same image.
	final, err := SnapshotDatabase(saved, filepath.Join(tmp, "final.db"))
	if err != nil {
		return nil, err
	}
	report, err := ValidateDatabase(final.Path, Support{})
	if err != nil {
		return nil, err
	}
	if report.Integrity != "ok" {
		return nil, ErrConflict
	}
	for _, finding := range report.Findings {
		if finding.Code == "entity_ids_behind" || finding.Code == "entity_ids_rows" || finding.Code == "active_otp" {
			return nil, ErrConflict
		}
	}
	data, err := os.ReadFile(final.Path)
	if err != nil {
		return nil, err
	}
	files["crown.db"] = data
	for rel := range rp.Files {
		if name, ok := strings.CutPrefix(rel, "icons/"); ok && qtIcon(name) {
			if files[rel], err = s.readReturnFile(rp, rel); err != nil {
				return nil, err
			}
		}
	}
	return files, nil
}

// Export writes a user export (THRN v2): portable parts only, device settings removed.
func (s *Session) Export(path string, parts Parts, workDir string) error {
	return s.export(path, parts, workDir, writeAtomic)
}

// ExportForReturn never replaces an existing backup. The returned choice
// still requires a separate confirmation before it can restore anything.
func (s *Session) ExportForReturn(path string) (ReturnChoice, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ReturnChoice{}, ErrConflict
	}
	c := ReturnChoice{ExportPath: path}
	err := s.export(path, AllParts, "", func(name string, data []byte) error {
		if int64(len(data)) > MaxArchiveSize {
			return ErrThrnTooLarge
		}
		c.exportDigest = fmt.Sprintf("%x", sha256.Sum256(data))
		if err := writeSynced(name, data); err != nil {
			return err
		}
		return syncDir(filepath.Dir(name))
	})
	if err != nil {
		return ReturnChoice{}, err
	}
	if !c.ExportIntact() {
		return ReturnChoice{}, ErrConflict
	}
	return c, nil
}

func (s *Session) export(path string, parts Parts, workDir string, write func(string, []byte) error) error {
	if err := RequireHeld(s.Lock, s.ConfigDir); err != nil {
		return err
	}
	if err := s.checkExportLocation(path); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(workDir, "crown-export-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	base, err := s.exportBase(parts, tmp)
	if err != nil {
		return err
	}
	files, held, err := s.exportContents(parts, base)
	if err != nil {
		return err
	}
	if !held.Any() {
		return errors.New("There is nothing to back up")
	}
	var buf bytes.Buffer
	meta := map[string]json.RawMessage{}
	meta["created_at"], _ = json.Marshal(time.Now().Format(time.ANSIC))
	if err := WriteArchive(&buf, meta, held, files); err != nil {
		return err
	}
	return write(path, buf.Bytes())
}

func (s *Session) checkExportLocation(path string) error {
	config, err := filepath.EvalSymlinks(s.ConfigDir)
	if err != nil {
		return err
	}
	parent, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return err
	}
	parent, err = filepath.EvalSymlinks(parent)
	if err != nil {
		return err
	}
	config, err = filepath.Abs(config)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(config, parent); err == nil && filepath.IsLocal(rel) {
		return errors.New("storage: keep the export outside the configuration folder")
	}
	return nil
}

type exportBase struct {
	db       *Snapshot
	settings []byte
}

func (s *Session) exportBase(parts Parts, tmp string) (exportBase, error) {
	var base exportBase
	var err error
	if parts.Settings {
		base.settings, err = readCrownSettings(s.ConfigDir)
		if err != nil {
			return base, err
		}
	}
	if parts.AnyDB() {
		base.db, _, err = s.Snapshot(tmp, DefaultSupport())
	}
	return base, err
}

// exportContents consumes the private database copy in base.
func (s *Session) exportContents(parts Parts, base exportBase) (map[string][]byte, Parts, error) {
	files := map[string][]byte{}
	held := parts
	held.Icons = false
	if base.settings != nil {
		data, err := portableSettings(base.settings)
		if err != nil {
			return nil, Parts{}, err
		}
		files[crownSettings] = data
	}
	if parts.AnyDB() {
		snap := base.db
		var err error
		if err := stripForExport(snap.Path, parts); err != nil {
			return nil, Parts{}, err
		}
		if files["database"], err = os.ReadFile(snap.Path); err != nil {
			return nil, Parts{}, err
		}
	}

	if parts.Icons {
		dir := filepath.Join(s.ConfigDir, "icons")
		info, err := os.Lstat(dir)
		if err == nil {
			if !info.IsDir() {
				return nil, Parts{}, ErrLinkEscape
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				return nil, Parts{}, err
			}
			for _, entry := range entries {
				if !entry.Type().IsRegular() {
					continue
				}
				data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
				if err != nil {
					return nil, Parts{}, err
				}
				files["icons/"+entry.Name()] = data
				held.Icons = true
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, Parts{}, err
		}
	}
	return files, held, nil
}

var partTables = map[string][]string{
	"profiles": {"profiles", "groups_order", "groups"},
	"routes":   {"route_rules", "route_profiles"},
	"settings": {"settings", "markers"},
	"otp":      {"otp_profiles"},
	"ipLists":  {"ip_list_entries", "ip_scans", "ip_lists"},
}

func partOn(p Parts, name string) bool {
	switch name {
	case "profiles":
		return p.Profiles
	case "routes":
		return p.Routes
	case "settings":
		return p.Settings
	case "otp":
		return p.OTP
	}
	return p.IPLists
}

// stripForExport repeats Database::backupSelective on a copy: parts left out and device settings are wiped.
func stripForExport(path string, parts Parts) error {
	db, err := openSQLite(path)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA secure_delete = ON"); err != nil {
		return err
	}
	tables, _ := queryStrings(db, "SELECT name FROM sqlite_master WHERE type='table'")
	have := map[string]bool{}
	for _, t := range tables {
		have[t] = true
	}
	for name, list := range partTables {
		if partOn(parts, name) {
			continue
		}
		for _, t := range list {
			if have[t] {
				if _, err := db.Exec("DELETE FROM " + quoteIdent(t)); err != nil {
					return err
				}
			}
		}
	}
	if parts.Settings && have["settings"] {
		for _, k := range DeviceSettingKeys {
			if _, err := db.Exec("DELETE FROM settings WHERE key = ?", k); err != nil {
				return err
			}
		}
	}
	_, err = db.Exec("VACUUM")
	return err
}
