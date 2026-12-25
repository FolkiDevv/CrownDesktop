"""Compare the #295 Markdown inventories with the Qt sources in this checkout."""

from collections import Counter
from pathlib import Path
import re
import sys
import xml.etree.ElementTree as ET


ROOT = Path(__file__).resolve().parents[2]
DOCS = "docs/design/migration/"


def read(path):
    return (ROOT / path).read_text(encoding="utf-8")


def column(document, name):
    """Read data cells only. A mention in the surrounding prose does not count."""
    result = []
    headers = []
    for line in document.splitlines():
        if not line.startswith("|"):
            headers = []
            continue
        cells = [part.strip() for part in line.strip("|").split("|")]
        if not headers:
            headers = cells
        elif name in headers and not re.fullmatch(r"[-:]+", cells[0]):
            if len(cells) != len(headers) or not all(cells):
                raise ValueError(f"{name}: incomplete row {line}")
            result.append(cells[headers.index(name)])
    if not result:
        raise ValueError(f"No data in column {name!r}")
    return result


def codes(document, name):
    return re.findall(r"`([^`\n]+)`", "\n".join(column(document, name)))


def block(source, start, end="};"):
    _, marker, tail = source.partition(start)
    body, stop, _ = tail.partition(end)
    if not marker or not stop:
        raise ValueError(f"Cannot locate {start!r} through {end!r}")
    return re.sub(r"(?m)^\s*//.*$", "", body)


def enum(source, name):
    body = block(source, name + " {")
    return re.findall(r"\b\w+\b", re.sub(r"//.*", "", body))


def protocol_inputs(registry, profiles):
    """Compare registry entries, excluding the parser's secondary dispatch decisions."""
    declared = []
    for row in re.split(r"(?=\{\s*\.id\s*=)", registry):
        ident = re.search(r'\.id\s*=\s*"([^"]+)"', row)
        if ident:
            for kind, values in re.findall(r'\.import(\w+)\s*=\s*\{([^}]+)}', row):
                declared.extend((ident[1], kind, value) for value in re.findall(r'"([^"]+)"', values))
    documented = []
    for ident, formats in zip(codes(profiles, "ID Qt"), column(profiles, "Импорт")):
        if ident == "xrayvless":  # Resolved by the parser after the vless lookup.
            continue
        for part in formats.split(" · "):
            entry = re.fullmatch(r"([SC] )?([a-z0-9+-]+(?:, [a-z0-9+-]+)*)", part)
            if entry:
                kind = {"S ": "SingBox", "C ": "Clash", None: "Schemes"}[entry[1]]
                for value in entry[2].split(", "):
                    documented.append((ident, kind, value + "://" if kind == "Schemes" else value))
    # This Qt scheme is explicitly retired, so it only appears in the exception note.
    if "`warp://`" in profiles:
        documented.append(("wireguard", "Schemes", "warp://"))
    return declared, documented


def verify(load=read):
    counts = {}

    def check(label, expected, actual, *, subset=False):
        source, matrix = Counter(expected), Counter(actual)
        if subset:  # Mixed columns also document fields outside this registry.
            matrix = Counter({k: n for k, n in matrix.items() if k in source})
        if not source or not matrix:
            raise ValueError(f"{label}: empty inventory")
        for where, items in (("Qt", source), ("matrix", matrix)):
            duplicates = sorted(k for k, n in items.items() if n > 1)
            if duplicates:
                raise ValueError(f"{label}: duplicates in {where}: {duplicates}")
        if source != matrix:
            raise ValueError(f"{label}: missing {sorted(source - matrix)}, stale {sorted(matrix - source)}")
        counts[label] = len(source)

    profiles = load(DOCS + "scope-protocols.md")
    automation = load(DOCS + "scope-automation.md")
    settings = load(DOCS + "scope-settings.md")
    actions = load(DOCS + "scope-actions.md")

    protocols = block(load("src/configs/common/Protocols.cpp"), "kProtocolsTable[] = {")
    check("protocols", re.findall(r'\.id\s*=\s*"([^"]+)"', protocols), codes(profiles, "ID Qt"))
    aliases = re.findall(r'\.id\s*=\s*"([^"]+)"\s*,\s*\.alias\s*=\s*"([^"]+)"', protocols)
    check("aliases", aliases, [(target, alias) for alias, target in re.findall(r"`([^`]+)` → `([^`]+)`", profiles)])
    check("protocol inputs", *protocol_inputs(protocols, profiles))

    router = block(load("src/api/remote/Router.cpp"), "endpoints[] = {")
    pairs = re.findall(r'\{\s*"([^"]+)"\s*,\s*"([^"]+)"', router)
    check("HTTP", [f"{verb} {path}" for verb, path in pairs], codes(automation, "Операции Qt"))

    schema = block(load("src/database/SettingsSchema.cpp"), "buildKeys() {", "\n        }")
    check("database", re.findall(r'\{\s*"([^"]+)"\s*,', schema), codes(settings, "Ключи базы Qt"))
    labels = block(load("src/crown/telemetry/SnapshotLabels.cpp"), "&Crown() {")
    check("Crown snapshot keys", re.findall(r'\{\s*"([^"]+)"\s*,', labels),
          codes(settings, "Ключи и решение"), subset=True)
    check("route rules", enum(load("include/database/entities/RouteRule.h"), "enum ruleType"),
          codes(settings, "Данные"), subset=True)

    menu = ET.fromstring(load("include/ui/mainwindow.ui"))
    palette = load("src/ui/mainWindow/mainwindow_palette.cpp")
    names = [action.attrib["name"] for action in menu.iter("action")]
    names += re.findall(r"(\w+)\s*=\s*new QAction\(", palette)
    entries = []
    for cell in column(actions, "Действия Qt и исходные назначения"):
        for item in cell.split(", "):
            entry = re.fullmatch(r"`(\w+)`(?: `(m\d+)`)?(?: \(([^)]+)\))?", item)
            if not entry:
                raise ValueError(f"Invalid menu entry {item!r}")
            entries.append(entry.groups())
    check("actions", names, [name for name, _, _ in entries])

    hotkeys = load("src/ui/mainWindow/mainwindow_hotkeys.cpp")
    bindings = re.findall(r'(\w+)->setData\(QString\("(m\d+)"\)\)', hotkeys)
    check("bindings", bindings, [(name, key) for name, key, _ in entries if key])
    shortcuts = [(a.attrib["name"], a.findtext("property[@name='shortcut']/string")) for a in menu.iter("action")]
    for name, letter in re.findall(r"(\w+)->setShortcut\(QKeySequence\(Qt::CTRL \| Qt::Key_(\w+)\)\)", palette):
        shortcuts.append((name, "Ctrl+" + letter))
    check("Qt shortcuts", [(name, key) for name, key in shortcuts if key],
          [(name, key) for name, _, key in entries if key])
    check("global hotkeys", re.findall(r'\{\s*"([^"]+)",\s*tr\(', hotkeys), codes(actions, "Действие"))

    screens = load("src/crown/ui/advanced/ClassicScreens.cpp")
    screen_rows = codes(actions, "Экран Qt")
    check("classic dialogs", re.findall(r"\{Screen::(\w+),", screens),
          [s for s in screen_rows if s not in ("AdvancedScreens", "askClassic")])
    check("settings slots", enum(load("src/crown/ui/pages/SettingsPage.h"), "enum class Slot"),
          codes(actions, "Место и результат") + [s for s in screen_rows if s == "AdvancedScreens"])

    cli = load("include/engine/headless/HeadlessCli.h")
    flags = re.findall(r'constexpr char k\w+\[\]\s*=\s*"([^"]+)"', cli)
    check("headless flags", ["--" + flag for flag in flags], codes(automation, "Вход Qt"), subset=True)
    return counts


if __name__ == "__main__":
    try:
        for label, count in verify().items():
            print(f"{label}: {count}")
    except (OSError, ValueError, ET.ParseError) as error:
        sys.exit(f"Scope verification failed: {error}")
