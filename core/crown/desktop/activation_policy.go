package desktop

import (
	"errors"
	"strings"

	"ThroneCore/crown/subscription"
)

// MigrationHelp contains no command line, environment value or API key.
// Use it even when the owner process is already running. A monitoring
// client must never receive a GUI activation acknowledgement as success.
const MigrationHelp = "Эта версия Crown не поддерживает headless и Throne API. Запуск отменён. Для автоматизации используйте отдельную установку Throne. Инструкция по переходу — docs/design/migration/headless.md"

var (
	ErrAutomationRetired = errors.New(MigrationHelp)
	ErrMultipleRetired   = errors.New("Уберите параметр -many и повторите запуск. Если Crown уже работает, откроется его окно.")
	ErrDumpRetired       = errors.New("В этой поставке выгрузка конфигураций из командной строки недоступна.")
	ErrRouteRetired      = errors.New("Импорт маршрутных профилей недоступен. Настройте „Маршрутизацию“ или откройте ссылку в совместимой версии.")
)

// CheckLaunch checks a single installation's invocation before any file,
// process or IPC operation. Callers must associate service entries with
// this executable and its account before passing their arguments here.
// A leftover client key or THRONE_ADDR does not enable a server.
func CheckLaunch(args []string, headless string) error {
	switch strings.ToLower(strings.TrimSpace(headless)) {
	case "", "0", "false", "no", "off":
	default:
		return ErrAutomationRetired
	}
	var err error
	for _, arg := range args {
		name, ok := strings.CutPrefix(arg, "-")
		if !ok {
			if routeLink(arg) {
				err = ErrRouteRetired
			}
			continue
		}
		name = strings.TrimPrefix(name, "-")
		name, _, _ = strings.Cut(name, "=")
		switch name {
		case "service", "headless", "health", "check", "print-connection",
			"restart-mode", "no-resume", "no-kill-switch", "log-format",
			"api-listen", "api-key-file", "api-admin-lan", "api-allow":
			return ErrAutomationRetired
		case "many":
			err = ErrMultipleRetired
		case "dump-configs":
			err = ErrDumpRetired
		}
	}
	return err
}

func routeLink(value string) bool {
	s := strings.ToLower(strings.TrimSpace(value))
	return (strings.HasPrefix(s, "crown://") || strings.HasPrefix(s, "throne://")) &&
		subscription.Classify(value, subscription.SourceLink).Kind == subscription.PlanRoute
}
