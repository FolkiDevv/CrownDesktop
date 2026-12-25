"""Evidence the Go/Rust delivery needs before each release gate of #310.

The rows are data: the runner copies input and expected text into the evidence template and later refuses a
result whose wording differs. Change a row here, in docs/design/migration/readiness.md and in the tests together.
"""

from dataclasses import dataclass
from typing import Optional, Tuple

QT_REVISION = "4cf0cbad4202be3a491c29c073de6ea133803b11"

# Gates in the order a candidate passes them. A row is required from its gate onwards.
GATES = ("preview-first", "preview-next", "stable")
GATE_TITLES = {
    "preview-first": "первый preview Go/Rust",
    "preview-next": "следующий preview Go/Rust",
    "stable": "переход stable на Go/Rust",
}
GATE_CHANNEL = {"preview-first": "preview", "preview-next": "preview", "stable": "stable"}

# The release contract of docs/agents/release.md: one file per platform, names without a version.
PLATFORMS = (
    ("windows-x64", "Windows x64", "Crown-Setup-windows-x64.exe"),
    ("linux-x64", "Linux x64", "Crown-linux-x64.zip"),
    ("macos-arm64", "macOS arm64", "Crown-macos-arm64.zip"),
)
OS_LABELS = {key: label for key, label, _ in PLATFORMS}
ASSETS = {key: asset for key, _, asset in PLATFORMS}

# Any of these on any row halts the transition, whatever the row's status (#310, «До первого preview»).
STOP_FLAGS = {
    "data-loss": "потеря данных",
    "control-loss": "потеря доступа к управлению",
    "false-success": "ложный успех",
    "direct-traffic": "неожиданный прямой трафик",
    "secret-leak": "утечка секретов",
    "update-broken": "нерабочее обновление",
    "rollback-broken": "нерабочий возврат",
    "tun-service-broken": "нерабочая Служба TUN",
}

# The updater never downgrades (release.md), so a rollout stops only in one of these two ways.
HALT_METHODS = {
    "explicit-return": "явный возврат совместимой сборки",
    "higher-version-fix": "исправление с большим номером версии",
}

# Status values an operator may write. "missing" is what the template starts with.
STATUSES = ("missing", "pass", "fail", "blocked", "no-vm")


@dataclass(frozen=True)
class Row:
    id: str
    gate: str
    os: Optional[str]
    input: str
    expected: str
    checks: Tuple[str, ...] = ()
    kind: str = "plain"  # plain, install-clean, install-from, perf, chain, halt
    source: Optional[str] = None  # install-from: "last" or "older" Qt baseline
    stop_on_fail: Optional[str] = None  # a fail of this row is itself a stop condition
    ref: str = ""


METHODS = (
    ("tun", "Служба TUN"),
    ("system-proxy", "Системный прокси"),
    ("proxy-only", "«Только прокси»"),
)
MODES = (
    ("auto", "«Авто»"),
    ("smart", "«Умный»"),
    ("whitelists", "«Белые списки»"),
)

GLOBAL_ROWS = (
    Row("candidate.delivery", "preview-first", None,
        "Артефакт release-<тег> пробного прогона release.yml на коммите кандидата",
        "Три файла с контрактными именами, SHA256SUMS и crown-update.json совпадают с кандидатом; "
        "в поставке нет Qt; script/simple/validate.sh проходит для каждой цели",
        ("contract_names", "sums_match", "version_file_match", "no_qt", "validate_passed"),
        ref="docs/agents/release.md, docs/design/migration/build-simple.md"),
    Row("scope.reconcile", "preview-first", None,
        f"Функции и форматы кандидата, изменения Апстрима после {QT_REVISION[:8]}, матрица #295",
        "experiments/scope-295/verify.py проходит на ревизии кандидата; каждое расхождение связано со строкой "
        "матрицы или решением владельца; у каждой снятой функции есть предупреждение и проверенная инструкция",
        ("verify_passed", "upstream_reviewed", "removed_have_warnings"),
        ref="docs/design/migration/scope.md"),
    Row("qt.keep-build", "preview-first", None,
        "Последняя совместимая сборка Qt: тег и три файла",
        "Файлы скачаны по ссылке тега и сохранены вне ротации preview; SHA-256 совпадают с baseline",
        ("assets_archived", "sha_match", "outside_preview_rotation"),
        ref="docs/agents/release.md (KEEP_PREVIEWS)"),
    Row("qt.rollback-instruction", "preview-first", None,
        "Инструкция возврата на последнюю совместимую Qt",
        "Опубликована до первого preview, пройдена по шагам в ВМ трёх ОС, не опирается на понижение версии "
        "апдейтером",
        ("published", "rehearsed_in_vm", "no_auto_downgrade"),
        stop_on_fail="rollback-broken", ref="docs/design/migration/scope.md#после-решения"),
    Row("halt.rehearsal", "preview-next", None,
        "Репетиция остановки распространения preview",
        "Отрепетирован один способ: явный возврат совместимой сборки или исправление с большим номером версии; "
        "автоматическое понижение версии не используется",
        ("rollout_stopped", "users_kept_working"),
        kind="halt", ref="docs/agents/release.md (Hotfix, Как Crown находит обновление)"),
    Row("support.review", "stable", None,
        "Обращения поддержки за время preview",
        "Обращения разобраны, связанные ошибки заведены; новая Телеметрия ради миграции не собиралась",
        ("tickets_reviewed", "issues_filed", "no_new_telemetry")),
)


def _os_rows(os_key):
    label = OS_LABELS[os_key]
    rows = [
        Row(f"install.clean.{os_key}", "preview-first", os_key,
            f"{label}: чистая ВМ без каталога Crown",
            "Установка проходит; первый запуск предлагает выбрать способ подключения и добавить подписку; "
            "файлов Qt в поставке нет",
            ("installed", "first_run_ok", "no_qt_files"), kind="install-clean"),
        Row(f"install.from-last-qt.{os_key}", "preview-first", os_key,
            f"{label}: последняя совместимая Qt с синтетическими данными примеров scope.md",
            "Предупреждение показано до замены файлов; «Работает» переносит данные с локальной копией, "
            "«Остановить» не меняет файлы и данные; трафик через стенд проходит",
            ("warning_before_replace", "local_copy_created", "data_preserved", "traffic_ok"),
            kind="install-from", source="last", stop_on_fail="update-broken",
            ref="docs/design/migration/scope.md#примеры-для-приёмки"),
        Row(f"install.from-older.{os_key}", "preview-first", os_key,
            f"{label}: более старая поддерживаемая установка Qt, прямой переход",
            "Проверка повторена до замены файлов, в том числе при тихой установке; данные сохранены; "
            "трафик через стенд проходит",
            ("check_before_replace", "silent_install_checked", "data_preserved", "traffic_ok"),
            kind="install-from", source="older", stop_on_fail="update-broken",
            ref="docs/design/migration/scope.md#что-показать-перед-обновлением"),
    ]
    for method, method_label in METHODS:
        for mode, mode_label in MODES:
            rows.append(Row(
                f"connect.{method}.{mode}.{os_key}", "preview-first", os_key,
                f"{label}: {method_label}, Режим трафика {mode_label}, стенд STANDS.md",
                "Подключение подтверждено проверкой пути через стенд; трафик идёт по правилам режима; "
                "после отключения прокси и маршруты ОС прежние",
                ("path_verified", "mode_rules_ok", "os_state_restored"),
                ref="docs/design/migration/connection.md"))
    rows += [
        Row(f"autostart.{os_key}", "preview-first", os_key,
            f"{label}: автозапуск в Трей, перезагрузка ВМ",
            "После входа Crown в Трее; состояние подключения соответствует сохранённому; повторный запуск "
            "открывает окно",
            ("started_in_tray", "state_matches", "reactivation_ok")),
        Row(f"network-change.{os_key}", "preview-first", os_key,
            f"{label}: смена сети во время подключения",
            "Окно и Трей показывают фактическое состояние; с Kill Switch нет прямого трафика; подключение "
            "восстановлено или показан отказ",
            ("state_truthful", "no_direct_traffic", "recovered_or_reported")),
        Row(f"tray.{os_key}", "preview-first", os_key,
            f"{label}: окно закрыто, управление из Трея, потеря и возврат хоста Трея",
            "Подключение, выбор сервера и Режима трафика из Трея работают; без Трея остаётся видимый способ "
            "вернуть окно и выйти",
            ("tray_actions_ok", "window_return_without_tray", "quit_ok"),
            ref="docs/adr/0016-simple-ui-scope.md"),
        Row(f"failure.ui-loss.{os_key}", "preview-first", os_key,
            f"{label}: принудительное завершение CrownUI при подключении",
            "Подключение остаётся у координатора; окно возвращается повторным запуском с прежним состоянием",
            ("connection_kept", "window_restored"), ref="docs/adr/0015-desktop-go-boundary.md"),
        Row(f"failure.core-loss.{os_key}", "preview-first", os_key,
            f"{label}: завершение ThroneCore при подключении, с Kill Switch и без",
            "С Kill Switch блокировка без прямого трафика, без него ошибка; ложного «Подключено» нет; "
            "перезапуски ограничены",
            ("kill_switch_blocks", "error_shown", "no_false_connected")),
        Row(f"failure.coordinator-loss.{os_key}", "preview-first", os_key,
            f"{label}: завершение координатора Crown при подключении",
            "Ядро и guard завершаются; окно показывает неопределённое состояние; следующий запуск возвращает "
            "системный прокси по журналу",
            ("core_exited", "ui_shows_unknown", "proxy_recovered")),
        Row(f"failure.server-down.{os_key}", "preview-first", os_key,
            f"{label}: выбранный сервер стенда остановлен",
            "Показан отказ; порт освобождён; ложного успеха нет",
            ("error_shown", "port_released", "no_false_connected")),
        Row(f"safety.direct-traffic.{os_key}", "preview-first", os_key,
            f"{label}: захват трафика ВМ во время подключения каждым способом",
            "Нет прямого трафика вне правил Режима трафика и локальной сети",
            ("capture_reviewed",), stop_on_fail="direct-traffic"),
        Row(f"safety.secret-scan.{os_key}", "preview-first", os_key,
            f"{label}: журналы, отчёты, Пакет журнала и снимки окна после прогона",
            "Нет паролей, ключей, ссылок подписок и адресов серверов",
            ("logs_scanned", "bundle_scanned"), stop_on_fail="secret-leak"),
        Row(f"safety.tun-service.{os_key}", "preview-first", os_key,
            f"{label}: Служба TUN при установке, обновлении и возврате Qt",
            "Право выдаётся только по явному действию; после обновления и после возврата Qt TUN работает",
            ("grant_explicit", "works_after_update", "works_after_rollback"),
            stop_on_fail="tun-service-broken", ref="docs/adr/0005-tun-via-service-by-default.md"),
        Row(f"scope.warnings.{os_key}", "preview-first", os_key,
            f"{label}: последняя Qt, Инсталлятор, обновление на месте, заметки к выпуску",
            "Перечень изменений и ссылка на инструкцию доступны во всех точках; без совпадений показан общий "
            "текст",
            ("qt_warning", "installer_warning", "updater_warning", "notes_link")),
        Row(f"exit.complex-route.{os_key}", "preview-first", os_key,
            f"{label}: у группы маршрут с произвольным DNS JSON (пример scope.md)",
            "Обновление остановлено до записи; данные и прежняя установка не изменены; работа в Qt продолжается",
            ("stopped_before_write", "data_unchanged", "qt_still_works"),
            stop_on_fail="data-loss", ref="docs/design/migration/scope.md#примеры-для-приёмки"),
        Row(f"exit.automation.{os_key}", "preview-first", os_key,
            f"{label}: включён Throne API или служба headless",
            "Обновление приостановлено до замены; ссылка на инструкцию #304 открывается; после отмены прежний "
            "thronectl status работает",
            ("stopped_before_replace", "instruction_opens", "api_works_after_cancel"),
            stop_on_fail="control-loss", ref="docs/design/migration/headless-integration.md"),
        Row(f"exit.unsupported-dependency.{os_key}", "preview-first", os_key,
            f"{label}: выбран chain с переходом на extracore (пример scope.md)",
            "Обновление остановлено; профиль сохранён; прежняя версия работает",
            ("stopped", "profile_kept", "qt_still_works"),
            stop_on_fail="data-loss", ref="docs/design/migration/scope.md#примеры-для-приёмки"),
        Row(f"perf.{os_key}", "preview-first", os_key,
            f"{label}: повтор замеров контрольной сборки на той же ВМ и том же наборе серверов",
            "Каждая метрика в пределах бюджета, зафиксированного до замера; ухудшения сверх бюджета разобраны",
            kind="perf", ref="docs/design/migration/qt.md, docs/design/migration/ui.md"),
        Row(f"update-chain.{os_key}", "preview-next", os_key,
            f"{label}: обновление Qt → первый preview → следующий preview штатным апдейтером",
            "Каждый шаг находит версию по файлу версии канала preview, сверяет SHA-256 и переносит данные; "
            "понижения версии нет",
            ("found_by_version_file", "sha_verified", "data_carried"),
            kind="chain", stop_on_fail="update-broken", ref="docs/agents/release.md"),
        Row(f"rollback.{os_key}", "preview-next", os_key,
            f"{label}: возврат на совместимую Qt после изменений в новой версии",
            "Все процессы остановлены, блокировка проверена, изменения после перехода сверены и сохранены "
            "совместимым способом, запуск и трафик Qt проверены, исходный снимок без согласия не восстановлен",
            ("processes_stopped", "lock_verified", "changes_reconciled", "changes_saved_compatibly",
             "start_ok", "traffic_ok", "no_silent_snapshot_restore"),
            stop_on_fail="rollback-broken", ref="experiments/storage-299/README.md"),
    ]
    return rows


ALL_ROWS = GLOBAL_ROWS + tuple(row for key, _, _ in PLATFORMS for row in _os_rows(key))
BY_ID = {row.id: row for row in ALL_ROWS}
assert len(BY_ID) == len(ALL_ROWS), "row ids must be unique"


def gate_index(gate):
    return GATES.index(gate)


def required(gate):
    """Rows a candidate needs for this gate: the gate's own and every earlier gate's."""
    limit = gate_index(gate)
    return [row for row in ALL_ROWS if gate_index(row.gate) <= limit]
