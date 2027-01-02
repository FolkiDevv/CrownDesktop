package desktop

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"ThroneCore/crown/desktop/storage"
)

// ValidQtArchiveName accepts one portable leaf in the private transition
// directory. Keep the same grammar even when preparing Windows data on Unix.
func ValidQtArchiveName(name string) bool {
	base, ok := strings.CutSuffix(name, ".thrn")
	if !ok || base == "" || len(name) > 200 {
		return false
	}
	for _, c := range base {
		if c != '-' && c != '_' && !unicode.IsLetter(c) && !unicode.IsDigit(c) {
			return false
		}
	}
	switch s := strings.ToUpper(base); s {
	case "CON", "PRN", "AUX", "NUL":
		return false
	default:
		return !(len(s) == 4 && (s[:3] == "COM" || s[:3] == "LPT") && s[3] >= '0' && s[3] <= '9')
	}
}

// RunQtTransition is a separate, offline VM entry for a pre-provisioned
// synthetic Qt profile. It never discovers an installed profile or starts
// the fresh library. True authorizes a manual Qt launch after the owner has
// closed. No filenames or storage diagnostics are returned to the caller.
func RunQtTransition(ctx context.Context, action string, previous, target int64, archive string) (bool, error) {
	return runQtTransition(ctx, action, previous, target, archive, (*QtReturn).RunDialog)
}

type transitionDialog func(*QtReturn, context.Context, string) (bool, error)

func transitionRoot() (string, error) {
	if os.Getenv("CROWN_LIBRARY_TEST_VM") != "1" {
		return "", errProfileData
	}
	parent, err := libraryParent()
	if err != nil || !filepath.IsAbs(parent) || filepath.Clean(parent) != parent || strings.Contains(parent, "?") {
		return "", errProfileData
	}
	return filepath.Join(parent, libraryName(true)+"-transition"), nil
}

func runQtTransition(ctx context.Context, action string, previous, target int64, archive string, dialog transitionDialog) (bool, error) {
	root, err := transitionRoot()
	if err != nil {
		return false, err
	}
	switch action {
	case "check":
		if previous != 0 || target != 0 || archive != "" {
			return false, errProfileData
		}
	case "select":
		if previous <= 0 || previous > math.MaxInt32 || target <= 0 || target > math.MaxInt32 || previous == target || archive != "" {
			return false, errProfileData
		}
	case "return":
		if previous != 0 || target != 0 || !ValidQtArchiveName(archive) || dialog == nil {
			return false, errProfileData
		}
	default:
		return false, errProfileData
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	handover, err := transitionProfile(ctx, root, action, previous, target, archive, dialog)
	switch {
	case err == nil:
		return handover, nil
	case errors.Is(err, storage.ErrBlocked):
		return false, storage.ErrBlocked
	case errors.Is(err, storage.ErrBusy):
		return false, storage.ErrBusy
	case ctx.Err() != nil:
		return false, ctx.Err()
	default:
		return false, errProfileData
	}
}

// Check every entry before Preflight reads settings or SQLite sidecars.
// A synthetic profile has private regular files and directories only.
func transitionTree(root, config string) error {
	st, err := os.Lstat(root)
	if err != nil || st.Mode().Type() != os.ModeDir || !privateLibraryEntry(root, st) {
		return errProfileData
	}
	return filepath.WalkDir(config, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil || path == config && !info.IsDir() || (!info.IsDir() && !info.Mode().IsRegular()) || !privateLibraryEntry(path, info) {
			return errProfileData
		}
		return nil
	})
}

func transitionProfile(ctx context.Context, root, action string, previous, target int64, archive string, dialog transitionDialog) (handover bool, err error) {
	config := filepath.Join(root, "config")
	dest := filepath.Join(root, archive)
	if err := transitionTree(root, config); err != nil {
		return false, err
	}
	if action == "return" {
		if _, err := os.Lstat(dest); !os.IsNotExist(err) {
			return false, errProfileData
		}
	} else {
		// Check is intentionally read-only, even for an absent .lock.
		// Preflight copies are siblings of config, never part of its inventory.
		if err := transitionCheck(config, root); err != nil {
			return false, err
		}
		if action == "check" {
			return false, ctx.Err()
		}
	}
	t, err := inspectTransition(root)
	if err != nil {
		return false, err
	}
	q, err := t.acquire(ctx, action == "select")
	if err != nil {
		return false, err
	}
	defer func() {
		if closeErr := q.session.Close(); closeErr != nil {
			handover, err = false, closeErr
		}
	}()
	if action == "select" {
		return false, q.Select(ctx, previous, target)
	}
	return t.returnDialog(ctx, q, dest, dialog)
}

// Keep the identity observed before consent. A different root, config or
// reference after a wait must start a new interaction, even at the same path.
type transitionScope struct {
	root, config, pin, ref string
	base, dir, file        os.FileInfo
}

func inspectTransition(root string) (*transitionScope, error) {
	t := &transitionScope{root: root, config: filepath.Join(root, "config"), pin: filepath.Join(root, "return.ref")}
	var err error
	if t.base, err = os.Lstat(root); err != nil || !t.base.IsDir() || !privateLibraryEntry(root, t.base) {
		return nil, errProfileData
	}
	if t.dir, err = os.Lstat(t.config); err != nil || !t.dir.IsDir() || !privateLibraryEntry(t.config, t.dir) {
		return nil, errProfileData
	}
	t.ref, err = readTransitionPin(t.pin)
	if os.IsNotExist(err) {
		// A missing reference alongside an existing backup means a lost pin,
		// interrupted first use, or a completed handover. Never pick the newest
		// backup or silently replace it with a new one.
		if _, err := os.Lstat(filepath.Join(t.config, "crown", "return")); !os.IsNotExist(err) {
			return nil, errProfileData
		}
		return t, nil
	}
	if err != nil {
		return nil, err
	}
	t.file, err = os.Lstat(t.pin)
	return t, err
}

func (t *transitionScope) unchanged() bool {
	if transitionTree(t.root, t.config) != nil {
		return false
	}
	now, err := inspectTransition(t.root)
	return err == nil && os.SameFile(t.base, now.base) && os.SameFile(t.dir, now.dir) &&
		t.ref == now.ref && (t.ref == "" || os.SameFile(t.file, now.file))
}

func (t *transitionScope) acquire(ctx context.Context, edit bool) (*QtReturn, error) {
	if ctx.Err() != nil || (!edit && t.ref == "") || !t.unchanged() {
		return nil, errProfileData
	}
	s, err := storage.Open(t.config)
	if err != nil {
		return nil, err
	}
	owned := false
	defer func() {
		if !owned {
			s.Close()
		}
	}()
	if s.Lock.WriteError != nil || ctx.Err() != nil || !t.unchanged() {
		return nil, errProfileData
	}
	if t.ref == "" {
		point, _, err := s.BeginQtChoice()
		if err != nil {
			return nil, err
		}
		t.ref = point.Reference()
		if t.ref == "" || saveTransitionPin(t.pin, t.ref) != nil {
			return nil, errProfileData
		}
		if t.file, err = os.Lstat(t.pin); err != nil {
			return nil, err
		}
	} else if edit {
		// Recheck under the same lock without minting another return point.
		if err := transitionCheck(t.config, t.root); err != nil {
			return nil, err
		}
	}
	q, err := NewQtReturn(ctx, s, t.ref)
	if err != nil {
		return nil, err
	}
	if !t.unchanged() {
		return nil, errProfileData
	}
	owned = true
	return q, nil
}

func (t *transitionScope) returnDialog(ctx context.Context, q *QtReturn, dest string, dialog transitionDialog) (bool, error) {
	if ctx.Err() != nil || !t.unchanged() {
		return false, errProfileData
	}
	handover, err := dialog(q, ctx, dest)
	if err != nil || !handover {
		return false, err
	}
	// The renderer has exited. Verify the decision under the original lock
	// before retiring only this session's pin. Preserve the local backup.
	if !t.unchanged() || q.returnPhase(ctx) != "ready" {
		return false, errProfileData
	}
	if err := os.Remove(t.pin); err != nil {
		return false, err
	}
	return true, syncTransitionRoot(t.root)
}

func transitionCheck(config, root string) error {
	report, err := storage.PreflightQtChoice(config, root)
	if err != nil {
		return err
	}
	if report.Blocked() || report.DB == nil || report.DB.Integrity != "ok" {
		return storage.ErrBlocked
	}
	return nil
}

func readTransitionPin(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || !privateLibraryEntry(path, info) || info.Size() == 0 || info.Size() > 256 {
		return "", errProfileData
	}
	f, err := os.Open(path)
	if err != nil {
		return "", errProfileData
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !os.SameFile(info, st) {
		return "", errProfileData
	}
	data, err := io.ReadAll(io.LimitReader(f, 257))
	if err != nil || int64(len(data)) != info.Size() {
		return "", errProfileData
	}
	return string(data), nil
}

// An interrupted or partial write must block a retry. Never truncate a pin.
func saveTransitionPin(path, ref string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(ref); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return syncTransitionRoot(filepath.Dir(path))
}

func syncTransitionRoot(root string) error {
	// Match storage's directory durability policy on Windows.
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(root)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
