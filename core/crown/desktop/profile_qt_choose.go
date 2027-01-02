package desktop

import (
	"context"
	"os"
	"path/filepath"

	"ThroneCore/crown/desktop/storage"
)

// The owner supplies a known source. The dialog gets only its language and
// returns a decision for this call. It cannot supply a path or a report.
type qtCopyOffer struct {
	config  string
	confirm func(ctx context.Context, language string) (bool, error)
}

// Called under claim. An existing root must identify exactly one library.
// In particular, freshSource would create a missing database in place.
func chooseLibrarySource(ctx context.Context, root string, vm bool, offer *qtCopyOffer) (ProfileSource, error) {
	var zero ProfileSource
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	st, err := os.Lstat(root)
	if !os.IsNotExist(err) {
		if err != nil || !st.IsDir() || !privateLibraryEntry(root, st) {
			return zero, errProfileData
		}
		_, freshErr := os.Lstat(filepath.Join(root, "library.sqlite"))
		_, copyErr := os.Lstat(filepath.Join(root, qtCopyDB))
		switch {
		case freshErr == nil && copyErr == nil:
			return zero, storage.ErrConflict
		case freshErr == nil && os.IsNotExist(copyErr):
			return freshSource(ctx, root, freshOptions(vm))
		case copyErr == nil && os.IsNotExist(freshErr) && !vm:
			return openQtCopy(ctx, root)
		default:
			return zero, errProfileData
		}
	}
	if offer == nil {
		return freshSource(ctx, root, freshOptions(vm))
	}
	if vm || offer.confirm == nil {
		return zero, storage.ErrBlocked
	}
	report, err := preflightQtCopy(offer.config, root)
	if err != nil {
		return zero, err
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	ok, err := offer.confirm(ctx, qtDialogLanguage(report))
	if err != nil {
		return zero, err
	}
	if !ok {
		return zero, context.Canceled
	}
	return createQtCopy(ctx, root, report)
}

func preflightQtCopy(config, root string) (*storage.PreflightReport, error) {
	if !qtCopyPath(root, true) || !qtCopyPath(config, false) {
		return nil, errProfileData
	}
	source, err := os.Lstat(config)
	if err != nil || source.Mode().Type() != os.ModeDir {
		return nil, errProfileData
	}
	// Preflight itself creates temporary files. Keep them outside Qt even
	// when the same directory has a different spelling.
	parent := filepath.Dir(root)
	for p := parent; ; p = filepath.Dir(p) {
		info, err := os.Stat(p)
		if err != nil || os.SameFile(info, source) {
			return nil, storage.ErrConflict
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	report, err := storage.Preflight(config, parent, storage.DefaultSupport())
	if err != nil {
		return nil, errProfileData
	}
	_, lock := report.Inventory.Find(storage.LockFileName)
	if !lock || report.Blocked() || report.DB == nil || report.DB.Integrity != "ok" {
		return nil, storage.ErrBlocked
	}
	return report, nil
}
