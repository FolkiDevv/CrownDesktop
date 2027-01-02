package main

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"ThroneCore/crown/desktop"
)

// Consume even misplaced copy flags before restart, link or VM dispatch.
// Only fixed messages may reach stderr. A decline must not start a fresh library.
func dispatchQtCopy(
	ctx context.Context, args []string, vm bool, headless string, run func(context.Context, string) error,
) (status string, code int, handled bool) {
	for _, arg := range args {
		flag, _, _ := strings.Cut(arg, "=")
		if flag != "--qt-copy" {
			continue
		}
		if err := desktop.CheckLaunch(nil, headless); err != nil {
			return desktop.MigrationHelp, 2, true
		}
		if vm || len(args) != 2 || args[0] != "--qt-copy" || !validQtConfig(args[1]) {
			return "Проверьте параметры --qt-copy в --help. На стенде эта команда недоступна.", 2, true
		}
		if err := run(ctx, args[1]); err != nil && !errors.Is(err, context.Canceled) {
			return "Не удалось открыть библиотеку Simple. Проверьте профиль Qt и повторите попытку.", 1, true
		}
		return "", 0, true
	}
	return "", 0, false
}

// Lexical only. The owner checks the filesystem after ruling out an existing library.
func validQtConfig(path string) bool {
	if !utf8.ValidString(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 || strings.Contains(path, "?") ||
		!filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Base(path) != "config" {
		return false
	}
	if runtime.GOOS == "windows" {
		drive := path[0]
		if len(filepath.VolumeName(path)) != 2 || !(drive >= 'A' && drive <= 'Z' || drive >= 'a' && drive <= 'z') {
			return false
		}
		for part := range strings.SplitSeq(path[3:], `\`) {
			if !filepath.IsLocal(part) || strings.TrimRight(part, ". ") != part || strings.ContainsAny(part, `<>"|*`) {
				return false
			}
		}
	}
	return true
}
