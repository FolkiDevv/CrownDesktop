package main

import (
	"context"
	"errors"
	"strconv"

	"ThroneCore/crown/desktop"
	"ThroneCore/crown/desktop/storage"
)

type transitionOwner func(context.Context, string, int64, int64, string) (bool, error)

// Standalone VM commands never go through window activation or start the
// normal library, its background tasks or proxy recovery. The owner resolves
// all directories. Only fixed outcomes may reach the console.
func transition(ctx context.Context, vm bool, args []string, run transitionOwner) (string, int) {
	const usage = "Команда перехода недоступна. Проверьте режим стенда и аргументы в --help."
	if !vm || len(args) == 0 {
		return usage, 2
	}
	var previous, target int64
	var action, archive, result string
	switch {
	case args[0] == "--qt-check" && len(args) == 1:
		action, result = "check", "checked"
	case args[0] == "--qt-select" && len(args) == 3:
		id := func(s string) int64 {
			n, err := strconv.ParseInt(s, 10, 32)
			if err != nil || n < 1 || strconv.FormatInt(n, 10) != s {
				return 0
			}
			return n
		}
		previous, target = id(args[1]), id(args[2])
		if previous == 0 || target == 0 || previous == target {
			return usage, 2
		}
		action, result = "select", "selected"
	case args[0] == "--qt-return" && len(args) == 2 && desktop.ValidQtArchiveName(args[1]):
		action, archive, result = "return", args[1], "kept"
	default:
		return usage, 2
	}
	handover, err := run(ctx, action, previous, target, archive)
	switch {
	case errors.Is(err, storage.ErrBusy):
		return "Профиль занят. Закройте другое окно Crown и повторите попытку.", 1
	case errors.Is(err, storage.ErrBlocked):
		return "Проверка совместимости не пройдена. Переход остановлен.", 1
	case err != nil:
		return "Не удалось завершить операцию. Проверьте состояние профиля перед продолжением.", 1
	case handover:
		return "handover", 0
	default:
		return result, 0
	}
}
