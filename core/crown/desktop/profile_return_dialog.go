package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ThroneCore/crown/desktop/storage"
)

// RunDialog asks whether to return the owned profile to Qt. The coordinator
// must first quiesce the profile (including background writers) and choose a
// new absolute export path outside the profile. It retains the session until
// the renderer exits. A true result authorizes closing the session for Qt.
// After any error, reopen and inspect the profile before resuming work:
// losing the renderer does not roll back a confirmed restore.
func (q *QtReturn) RunDialog(ctx context.Context, exportPath string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if q == nil || q.session == nil || q.point == nil || storage.RequireHeld(q.session.Lock, q.session.ConfigDir) != nil {
		return false, storage.ErrConflict
	}
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	lang := q.dialogLanguage()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	u, err := launchRenderer(filepath.Dir(exe), nil, false, lang, "--qt-return")
	if err != nil {
		return false, err
	}
	defer u.close()
	go u.read(frameLimit, frame)
	return q.serveReturnDialog(ctx, exportPath, u.frames, func(line string) bool { return u.send(line) })
}

// A language lookup must never gate recovery. Keep scratch outside config.
func (q *QtReturn) dialogLanguage() string {
	config := q.session.ConfigDir
	root := filepath.Dir(config)
	if storage.RequireHeld(q.session.Lock, config) != nil || root == config || transitionTree(root, config) != nil {
		return ""
	}
	r, err := storage.Preflight(config, root, storage.DefaultSupport())
	if err != nil {
		return ""
	}
	return qtDialogLanguage(r)
}

func (q *QtReturn) returnPhase(ctx context.Context) string {
	plan, err := q.Plan(ctx)
	switch {
	case err != nil:
		return "failed"
	case plan.DeviceChanged:
		return "blocked"
	case plan.Compatible:
		return "ready"
	case slices.Contains(plan.Choices, "restore-return-point"):
		return "incompatible"
	default:
		return "blocked"
	}
}

// Each choice belongs to the last frame sent to this renderer. No path,
// profile content, reference or diagnostic crosses the pipe. A renderer
// can request a review only after this session created its own export.
func (q *QtReturn) serveReturnDialog(ctx context.Context, exportPath string, frames <-chan string, send func(string) bool) (bool, error) {
	phase := q.returnPhase(ctx)
	var choice storage.ReturnChoice
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		var token [16]byte
		rand.Read(token[:])
		id := hex.EncodeToString(token[:])
		if !send("RETURN 1 " + id + " " + phase) {
			return false, errUI
		}
		var action string
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case reply, ok := <-frames:
			if !ok || len(reply) >= 128 {
				return false, errUI
			}
			var valid bool
			action, valid = strings.CutPrefix(reply, "CHOOSE 1 "+id+" ")
			if !valid {
				return false, errUI
			}
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		switch {
		case action == "keep" && phase != "restored":
			return false, nil
		case phase == "ready" && action == "handover":
			if q.returnPhase(ctx) == "ready" {
				return true, nil
			}
			phase = "failed"
		case (phase == "incompatible" || phase == "blocked") && action == "export":
			if q.returnPhase(ctx) != phase {
				phase = "failed"
				continue
			}
			var err error
			choice, err = q.session.ExportForReturn(exportPath)
			switch {
			case err != nil:
				phase = "failed"
			case phase == "blocked":
				phase = "saved-blocked"
			default:
				phase = "saved"
			}
		case phase == "saved" && action == "review":
			if q.returnPhase(ctx) == "incompatible" && choice.ExportIntact() {
				phase = "confirm"
			} else {
				phase = "failed"
			}
		case phase == "confirm" && action == "back":
			phase = "saved"
		case phase == "confirm" && action == "restore":
			choice.Confirmed = true
			if q.returnPhase(ctx) != "incompatible" {
				phase = "failed"
				continue
			}
			if err := q.Restore(ctx, choice); err != nil {
				phase = "failed"
			} else {
				phase = "restored"
			}
		case phase == "restored" && action == "finish":
			if q.returnPhase(ctx) != "ready" {
				return false, storage.ErrConflict
			}
			return true, nil
		default:
			return false, errUI
		}
	}
}
