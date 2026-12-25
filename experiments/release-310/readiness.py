"""Judge the release readiness evidence of a Go/Rust candidate (#310).

The runner only reads: release files, an evidence JSON and the files it names. It never builds, publishes,
starts the app or contacts the network, and it never decides on a release: an owner decision is evidence too.

    readiness.py rows      [--gate G] [--json]
    readiness.py candidate --commit SHA --sums SHA256SUMS --version-file crown-update.json --built-at TIME --out F
    readiness.py template  --candidate F --gate G --out F
    readiness.py check     --candidate F --evidence F --gate G --evidence-root DIR [--repo DIR] [--now TIME]
                           [--out REPORT.md] [--json]

Exit codes: 0 evidence complete and an approved owner decision recorded, 1 rejected, 2 usage or format error,
3 a stop condition, 4 evidence complete but no owner decision yet.
"""

import argparse
import hashlib
import json
import re
import subprocess
import sys
from dataclasses import asdict
from datetime import datetime, timezone
from pathlib import Path, PurePosixPath

sys.path.insert(0, str(Path(__file__).resolve().parent))
import matrix as M  # noqa: E402

FORMAT = 1
ROOT = Path(__file__).resolve().parents[2]
OK, REJECTED, USAGE, STOP, AWAITING = 0, 1, 2, 3, 4

HEX40 = re.compile(r"[0-9a-f]{40}")
HEX64 = re.compile(r"[0-9a-f]{64}")
VERSION = re.compile(r"(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-pre\.([1-9]\d*))?")

STATE_TITLES = {
    "accepted": "принято",
    "missing": "нет результата",
    "gap": "пробел: нет ВМ",
    "failed": "провал",
    "blocked": "заблокировано",
    "rejected": "не принято",
}
VERDICT_TITLES = {
    OK: "Доказательства полны, решение владельца «одобрено» записано",
    REJECTED: "Отклонено",
    STOP: "Переход остановлен",
    AWAITING: "Доказательства полны, ждём отдельного решения владельца",
}


class FormatError(Exception):
    """The input cannot be read as the runner's format at all."""


# ---------------------------------------------------------------- input helpers


def load_json(path):
    def no_duplicates(pairs):
        keys = [key for key, _ in pairs]
        duplicates = sorted({key for key in keys if keys.count(key) > 1})
        if duplicates:
            raise FormatError(f"{path}: повторяющиеся ключи {duplicates}")
        return dict(pairs)

    try:
        return json.loads(Path(path).read_text(encoding="utf-8"), object_pairs_hook=no_duplicates)
    except (OSError, UnicodeDecodeError, json.JSONDecodeError) as error:
        raise FormatError(f"{path}: {error}") from error


def write_new(path, text):
    """Reports and templates are new files: never overwrite evidence."""
    try:
        with open(path, "x", encoding="utf-8", newline="\n") as handle:
            handle.write(text)
    except FileExistsError as error:
        raise FormatError(f"{path} уже существует, выберите новое имя") from error


def parse_time(value):
    """ISO 8601 with an explicit zone, as UTC. Returns None for anything else."""
    if not isinstance(value, str) or not value:
        return None
    try:
        moment = datetime.fromisoformat(value[:-1] + "+00:00" if value.endswith("Z") else value)
    except ValueError:
        return None
    if moment.tzinfo is None:
        return None
    return moment.astimezone(timezone.utc)


def version_key(version):
    """Order as the updater does: 1.0.0-pre.N < 1.0.0 < 1.0.1-pre.1."""
    match = VERSION.fullmatch(version or "")
    if not match:
        return None
    major, minor, patch, pre = match.groups()
    return int(major), int(minor), int(patch), 0 if pre else 1, int(pre or 0)


def channel_of(version):
    return "preview" if "-pre." in version else "stable"


def tag_version(tag):
    return tag[1:] if isinstance(tag, str) and tag.startswith("v") and version_key(tag[1:]) else None


def sha256_file(path):
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


# ---------------------------------------------------------------- candidate


def parse_sums(text):
    sums = {}
    for line in text.splitlines():
        if not line.strip():
            continue
        match = re.fullmatch(r"([0-9a-fA-F]{64}) [ *](.+)", line.strip())
        if not match:
            raise FormatError(f"SHA256SUMS: строка не в формате sha256sum: {line!r}")
        name = match.group(2)
        if name in sums:
            raise FormatError(f"SHA256SUMS: {name} повторяется")
        sums[name] = match.group(1).lower()
    return sums


def make_candidate(commit, sums_path, version_path, built_at):
    """Identify a candidate by its commit and the three release files, as release.yml assembles them."""
    sums = parse_sums(Path(sums_path).read_text(encoding="utf-8"))
    document = load_json(version_path)
    version = document.get("version")
    candidate = {
        "format": FORMAT,
        "commit": commit,
        "version": version,
        "tag": document.get("tag"),
        "channel": document.get("channel"),
        "built_at": built_at,
        "assets": sums,
        "sources": {"sums_sha256": sha256_file(sums_path), "version_file_sha256": sha256_file(version_path)},
    }
    problems = candidate_problems(candidate)
    if document.get("format") != 1:
        problems.append("crown-update.json: format не 1")
    files = document.get("files")
    if not isinstance(files, list):
        problems.append("crown-update.json: нет списка files")
    else:
        listed = {item.get("name"): item.get("sha256") for item in files if isinstance(item, dict)}
        if listed != sums:
            problems.append("crown-update.json: файлы или SHA-256 расходятся с SHA256SUMS")
    if problems:
        raise FormatError("; ".join(problems))
    return candidate


def candidate_problems(candidate):
    problems = []
    if not isinstance(candidate, dict):
        return ["кандидат не объект"]
    if candidate.get("format") != FORMAT:
        problems.append("кандидат: format не 1")
    if not HEX40.fullmatch(str(candidate.get("commit"))):
        problems.append("кандидат: commit не полный SHA-1 в нижнем регистре")
    version = candidate.get("version")
    if version_key(version) is None:
        problems.append(f"кандидат: версия {version!r} не MAJOR.MINOR.PATCH[-pre.N]")
    else:
        if candidate.get("tag") != "v" + version:
            problems.append("кандидат: тег не равен v<версия>")
        if candidate.get("channel") != channel_of(version):
            problems.append("кандидат: канал не соответствует версии")
    if parse_time(candidate.get("built_at")) is None:
        problems.append("кандидат: built_at не время ISO 8601 с зоной")
    assets = candidate.get("assets")
    if not isinstance(assets, dict) or set(assets) != set(M.ASSETS.values()):
        problems.append("кандидат: нужны ровно три файла с контрактными именами " + ", ".join(M.ASSETS.values()))
    elif not all(HEX64.fullmatch(str(value)) for value in assets.values()):
        problems.append("кандидат: SHA-256 файлов не 64 hex в нижнем регистре")
    return problems


# ---------------------------------------------------------------- template


def empty_row(spec, candidate):
    build = {"commit": candidate["commit"]}
    if spec.os:
        build.update(asset=M.ASSETS[spec.os], sha256=candidate["assets"][M.ASSETS[spec.os]])
    row = {
        "id": spec.id,
        "os": spec.os,
        "input": spec.input,
        "expected": spec.expected,
        "status": "missing",
        "build": build,
        "actual": "",
        "evidence": [],
        "owner": "",
        "recorded_at": None,
        "stop_flags": [],
    }
    if spec.os:
        row.update(vm="", os_version="")
    if spec.checks:
        row["checks"] = {name: None for name in spec.checks}
    if spec.kind in ("install-clean", "install-from"):
        row["from"] = None
    if spec.kind == "perf":
        row.update(vm_baseline="", server_set="", control_build="", metrics=[])
    if spec.kind == "chain":
        row["chain"] = []
    if spec.kind == "halt":
        row["method"] = None
    return row


def template(candidate, gate):
    problems = candidate_problems(candidate)
    if problems:
        raise FormatError("; ".join(problems))
    if candidate["channel"] != M.GATE_CHANNEL[gate]:
        raise FormatError(f"рубеж {gate} требует кандидата канала {M.GATE_CHANNEL[gate]}")
    unset_build = {"tag": None, "commit": None, "assets": {asset: None for asset in M.ASSETS.values()}}
    return {
        "format": FORMAT,
        "gate": gate,
        "candidate": candidate,
        "baseline": {
            "qt_revision": M.QT_REVISION,
            "qt_last_compatible": dict(unset_build, assets=dict(unset_build["assets"])),
            "qt_older_supported": dict(unset_build, assets=dict(unset_build["assets"])),
        },
        "budgets": {"fixed_at": None, "ref": None, "metrics": {key: {} for key in M.OS_LABELS}},
        "rows": [empty_row(spec, candidate) for spec in M.required(gate)],
        "blockers": [],
        "previews": [],
        "report": None,
        "decisions": [],
    }


# ---------------------------------------------------------------- judge


class Judge:
    def __init__(self, candidate, evidence, gate, root, repo=ROOT, now=None):
        self.candidate = candidate
        self.evidence = evidence
        self.gate = gate
        self.root = Path(root).resolve()
        self.repo = Path(repo)
        self.now = now or datetime.now(timezone.utc)
        self.built_at = parse_time(candidate.get("built_at"))
        self.gate_problems = []
        self.results = {}
        self.stop = {}  # flag -> row ids
        self.decision = None
        self.notes = []

    # -- references

    def ref_problem(self, ref, label):
        if not isinstance(ref, dict):
            return f"{label}: нужна ссылка {{path, sha256}}"
        path, digest = ref.get("path"), ref.get("sha256")
        if not isinstance(path, str) or not path or "\\" in path:
            return f"{label}: путь должен быть относительным и с /"
        parts = PurePosixPath(path)
        if parts.is_absolute() or ".." in parts.parts or re.match(r"[A-Za-z]:", path):
            return f"{label}: путь {path} выходит за каталог доказательств"
        if not HEX64.fullmatch(str(digest)):
            return f"{label}: SHA-256 {path} не 64 hex в нижнем регистре"
        target = (self.root / path).resolve()
        try:
            target.relative_to(self.root)
        except ValueError:
            return f"{label}: {path} ведёт за каталог доказательств"
        if not target.is_file():
            return f"{label}: файла {path} нет в каталоге доказательств"
        if sha256_file(target) != digest:
            return f"{label}: SHA-256 {path} не совпадает"
        return None

    def time_problem(self, value, label, not_before=None, early="раньше сборки кандидата, результат устарел"):
        moment = parse_time(value)
        if moment is None:
            return f"{label}: нужно время ISO 8601 с зоной"
        if moment > self.now:
            return f"{label}: время из будущего"
        if not_before is not None and moment < not_before:
            return f"{label}: {early}"
        return None

    def section(self, name):
        value = self.evidence.get(name)
        return value if isinstance(value, dict) else {}

    # -- whole evidence

    def run(self):
        evidence, candidate = self.evidence, self.candidate
        self.gate_problems += candidate_problems(candidate)
        if not isinstance(evidence, dict) or evidence.get("format") != FORMAT:
            raise FormatError("доказательства: format не 1")
        if evidence.get("gate") != self.gate:
            self.gate_problems.append(f"доказательства собраны для рубежа {evidence.get('gate')!r}, а не {self.gate}")
        if evidence.get("candidate") != candidate:
            self.gate_problems.append("кандидат в доказательствах не совпадает с файлом кандидата")
        if candidate.get("channel") != M.GATE_CHANNEL[self.gate]:
            self.gate_problems.append(f"рубеж {self.gate} требует кандидата канала {M.GATE_CHANNEL[self.gate]}")
        if self.section("baseline").get("qt_revision") != M.QT_REVISION:
            self.gate_problems.append(f"базовая ревизия Qt не {M.QT_REVISION}")
        self.judge_rows()
        self.judge_previews()
        self.judge_blockers()
        if self.gate == "stable":
            self.judge_report()
        self.judge_decision()
        if self.decision and not self.complete():
            self.notes.append("решение владельца записано при неполных доказательствах")
        return self

    def judge_rows(self):
        rows = self.evidence.get("rows")
        if not isinstance(rows, list):
            raise FormatError("доказательства: rows не список")
        by_id = {}
        for row in rows:
            if not isinstance(row, dict) or not isinstance(row.get("id"), str):
                raise FormatError("доказательства: строка без id")
            if row["id"] in by_id:
                self.gate_problems.append(f"строка {row['id']} повторяется")
            if row["id"] not in M.BY_ID:
                self.gate_problems.append(f"строки {row['id']} нет в матрице")
            by_id[row["id"]] = row
        needed = {spec.id for spec in M.required(self.gate)}
        for row_id, row in by_id.items():
            spec = M.BY_ID.get(row_id)
            if spec is None:
                continue
            state, reasons, flags = self.judge_row(spec, row)
            for flag in flags:
                self.stop.setdefault(flag, []).append(row_id)
            if row_id in needed:
                self.results[row_id] = (state, reasons)
            elif flags:
                self.notes.append(f"{row_id} не требуется для рубежа, но сообщает стоп-условие")
        for spec in M.required(self.gate):
            if spec.id not in by_id:
                self.results[spec.id] = ("missing", ["строки нет в доказательствах"])

    def judge_row(self, spec, row):
        reasons, flags = [], set()
        raw_flags = row.get("stop_flags", [])
        if not isinstance(raw_flags, list):
            reasons.append("stop_flags не список")
            raw_flags = []
        for flag in raw_flags:
            if isinstance(flag, str) and flag in M.STOP_FLAGS:
                flags.add(flag)
            else:
                reasons.append(f"неизвестное стоп-условие {flag!r}")
        status = row.get("status")
        if status not in M.STATUSES:
            return "rejected", reasons + [f"неизвестный статус {status!r}"], flags
        if row.get("os") != spec.os:
            reasons.append("ОС строки не совпадает с матрицей")
        if row.get("input") != spec.input or row.get("expected") != spec.expected:
            reasons.append("вход или ожидаемое изменены относительно матрицы")
        if status == "fail" and spec.stop_on_fail:
            flags.add(spec.stop_on_fail)
        if status in ("fail", "blocked", "no-vm") and not str(row.get("owner") or "").strip():
            reasons.append("не указан ответственный за расхождение")
        if status == "missing":
            return "missing", reasons, flags
        if status == "no-vm":
            return "gap", reasons or ["нет ВМ для ОС: пробел в проверках"], flags
        if status in ("fail", "blocked"):
            state = "failed" if status == "fail" else "blocked"
            return state, reasons + [str(row.get("actual") or "без описания")], flags
        reasons += self.pass_problems(spec, row)
        return ("rejected" if reasons else "accepted"), reasons, flags

    def pass_problems(self, spec, row):
        problems = []
        build = row.get("build") if isinstance(row.get("build"), dict) else {}
        if build.get("commit") != self.candidate.get("commit"):
            problems.append("сборка не кандидат: другой коммит")
        if spec.os:
            asset = M.ASSETS[spec.os]
            if build.get("asset") != asset or build.get("sha256") != self.candidate.get("assets", {}).get(asset):
                problems.append(f"сборка не кандидат: файл {asset} или его SHA-256 другие")
            for field in ("vm", "os_version"):
                if not str(row.get(field) or "").strip():
                    problems.append(f"не указано поле {field}")
        problem = self.time_problem(row.get("recorded_at"), "recorded_at", self.built_at)
        if problem:
            problems.append(problem)
        if not str(row.get("actual") or "").strip():
            problems.append("фактический результат пуст")
        refs = row.get("evidence")
        if not isinstance(refs, list) or not refs:
            problems.append("нет доказательств")
        else:
            problems += [p for p in (self.ref_problem(ref, "доказательство") for ref in refs) if p]
        checks = row.get("checks") if isinstance(row.get("checks"), dict) else {}
        if set(checks) != set(spec.checks):
            problems.append("набор проверок отличается от матрицы")
        failed = [name for name in spec.checks if checks.get(name) is not True]
        if failed:
            problems.append("не подтверждены проверки: " + ", ".join(failed))
        kind = getattr(self, "kind_" + spec.kind.replace("-", "_"), None)
        if kind:
            problems += kind(spec, row)
        return problems

    # -- kinds

    def kind_install_clean(self, spec, row):
        return [] if row.get("from") is None else ["чистая установка не должна иметь from"]

    def baseline_build(self, source):
        key = "qt_last_compatible" if source == "last" else "qt_older_supported"
        build = self.section("baseline").get(key)
        return key, build if isinstance(build, dict) else {}

    def baseline_problems(self, source):
        key, build = self.baseline_build(source)
        problems = []
        version = tag_version(build.get("tag"))
        if version is None:
            problems.append(f"baseline.{key}: тег не задан или не v<версия>")
        if not HEX40.fullmatch(str(build.get("commit"))):
            problems.append(f"baseline.{key}: commit не задан")
        assets = build.get("assets") if isinstance(build.get("assets"), dict) else {}
        if set(assets) != set(M.ASSETS.values()) or not all(HEX64.fullmatch(str(v)) for v in assets.values()):
            problems.append(f"baseline.{key}: нужны SHA-256 трёх файлов")
        if source == "older" and version:
            last = tag_version(self.baseline_build("last")[1].get("tag"))
            if last and version_key(version) >= version_key(last):
                problems.append("baseline: старая поддерживаемая версия не старее последней совместимой")
        if version and version_key(version) >= version_key(self.candidate.get("version")):
            problems.append(f"baseline.{key}: версия Qt не старее кандидата, обновление стало бы понижением")
        return problems

    def kind_install_from(self, spec, row):
        problems = self.baseline_problems(spec.source)
        key, build = self.baseline_build(spec.source)
        origin = row.get("from") if isinstance(row.get("from"), dict) else {}
        asset = M.ASSETS[spec.os]
        if origin.get("tag") != build.get("tag") or origin.get("sha256") != (build.get("assets") or {}).get(asset):
            problems.append(f"from не совпадает с baseline.{key} для {asset}")
        return problems

    def kind_perf(self, spec, row):
        problems = []
        budgets = self.section("budgets")
        fixed_at = parse_time(budgets.get("fixed_at"))
        recorded_at = parse_time(row.get("recorded_at"))
        if fixed_at is None:
            return ["бюджеты не зафиксированы: нет budgets.fixed_at"]
        if fixed_at > self.now:
            problems.append("budgets.fixed_at: время из будущего")
        if recorded_at is not None and fixed_at >= recorded_at:
            problems.append("бюджеты зафиксированы не до замера")
        problem = self.ref_problem(budgets.get("ref"), "решение о бюджетах")
        if problem:
            problems.append(problem)
        metrics_by_os = budgets.get("metrics") if isinstance(budgets.get("metrics"), dict) else {}
        limits = metrics_by_os.get(spec.os) if isinstance(metrics_by_os.get(spec.os), dict) else {}
        if not limits:
            problems.append("для ОС нет бюджетов метрик")
        for field in ("vm_baseline", "server_set", "control_build"):
            if not str(row.get(field) or "").strip():
                problems.append(f"не указано поле {field}")
        if str(row.get("vm_baseline") or "") != str(row.get("vm") or ""):
            problems.append("замер не на той ВМ, что контрольная сборка")
        metrics = row.get("metrics") if isinstance(row.get("metrics"), list) else []
        seen = set()
        for metric in metrics:
            name = metric.get("name") if isinstance(metric, dict) else None
            limit = limits.get(name) if isinstance(name, str) and isinstance(limits.get(name), dict) else None
            if limit is None:
                problems.append(f"метрика {name!r} без бюджета")
                continue
            seen.add(name)
            values = [metric.get("baseline"), metric.get("candidate"), limit.get("max")]
            if not all(isinstance(v, (int, float)) and not isinstance(v, bool) for v in values):
                problems.append(f"метрика {name}: baseline, candidate и max должны быть числами")
                continue
            if metric.get("unit") != limit.get("unit"):
                problems.append(f"метрика {name}: единица не совпадает с бюджетом")
            if metric["candidate"] > limit["max"]:
                analysis = self.ref_problem(metric.get("analysis"), f"разбор ухудшения {name}")
                if analysis:
                    problems.append(f"метрика {name} сверх бюджета без разбора ({analysis})")
        missing = sorted(set(limits) - seen)
        if missing:
            problems.append("не измерены метрики: " + ", ".join(missing))
        return problems

    def kind_chain(self, spec, row):
        chain = row.get("chain")
        if not isinstance(chain, list) or len(chain) < 3:
            return ["chain: нужны тег Qt, хотя бы один опубликованный preview и тег кандидата"]
        problems = []
        last_tag = self.baseline_build("last")[1].get("tag")
        if chain[0] != last_tag:
            problems.append("chain начинается не с последней совместимой Qt")
        if chain[-1] != self.candidate.get("tag"):
            problems.append("chain заканчивается не кандидатом")
        approvals = self.approved_previews()
        approved = {item["tag"] for item in approvals}
        if any(not isinstance(tag, str) or tag not in approved for tag in chain[1:-1]):
            problems.append("chain проходит через preview без одобренного решения")
        if self.gate == "stable":
            gates = {item["gate"] for item in approvals if item["tag"] in chain[1:-1]}
            if gates != {"preview-first", "preview-next"}:
                problems.append("chain для stable проходит через первый и следующий preview")
        keys = [version_key(tag_version(tag)) for tag in chain]
        if None in keys or any(a >= b for a, b in zip(keys, keys[1:])):
            problems.append("chain: версии не строго растут, понижения версии не бывает")
        return problems

    def kind_halt(self, spec, row):
        method = row.get("method")
        if method not in M.HALT_METHODS:
            return [f"method {method!r}: допустимы {', '.join(M.HALT_METHODS)}; автоматического понижения нет"]
        return []

    # -- gate-level evidence

    def decisions(self):
        items = self.evidence.get("decisions")
        if not isinstance(items, list):
            raise FormatError("доказательства: decisions не список")
        return [item for item in items if isinstance(item, dict)]

    def approved_previews(self):
        """Previews published before this candidate, each with its own approved preview decision."""
        previews = self.evidence.get("previews")
        if not isinstance(previews, list):
            raise FormatError("доказательства: previews не список")
        result = []
        for item in previews:
            if not isinstance(item, dict) or tag_version(item.get("tag")) is None:
                continue
            matching = [d for d in self.decisions() if d.get("gate") in ("preview-first", "preview-next")
                        and d.get("commit") == item.get("commit") and d.get("version") == tag_version(item.get("tag"))
                        and d.get("outcome") == "approved" and not self.ref_problem(d.get("ref"), "решение")]
            if matching:
                result.append(dict(item, gate=matching[0]["gate"]))
        return result

    def judge_previews(self):
        previews = self.evidence.get("previews")
        if not isinstance(previews, list):
            raise FormatError("доказательства: previews не список")
        approved = self.approved_previews()
        if len(approved) != len(previews):
            self.gate_problems.append("в previews есть выпуск без одобренного решения о preview")
        own = version_key(self.candidate.get("version"))
        for item in previews:
            version = tag_version(item.get("tag")) if isinstance(item, dict) else None
            if version is None or channel_of(version) != "preview" or own is None or version_key(version) >= own:
                self.gate_problems.append(f"preview {item!r}: не более ранний тег v<версия>-pre.N")
        gates = [item["gate"] for item in approved]
        versions = [version_key(tag_version(item["tag"])) for item in approved]
        if len(set(versions)) != len(versions):
            self.gate_problems.append("теги одобренных preview должны быть разными")
        first = [v for v, gate in zip(versions, gates) if gate == "preview-first"]
        if len(first) > 1 or any(v <= first[0] for v, gate in zip(versions, gates) if first and gate == "preview-next"):
            self.gate_problems.append("нужен один первый preview, каждый следующий должен быть новее")
        if self.gate == "preview-first" and previews:
            self.gate_problems.append("первый preview Go/Rust уже записан: используйте рубеж preview-next")
        if self.gate == "preview-next" and "preview-first" not in gates:
            self.gate_problems.append("нет одобренного первого preview Go/Rust")
        if self.gate == "stable" and ("preview-first" not in gates or "preview-next" not in gates):
            self.gate_problems.append("для stable нужны два одобренных preview: первый и следующий")

    def judge_blockers(self):
        blockers = self.evidence.get("blockers")
        if not isinstance(blockers, list):
            raise FormatError("доказательства: blockers не список")
        for blocker in blockers:
            name = blocker.get("id") if isinstance(blocker, dict) else None
            if not name:
                self.gate_problems.append("блокирующая ошибка без id")
                continue
            if blocker.get("state") != "fixed":
                self.gate_problems.append(f"блокирующая ошибка {name} не устранена")
                continue
            fixed_in = blocker.get("fixed_in")
            if not HEX40.fullmatch(str(fixed_in)) or not self.is_ancestor(fixed_in, self.candidate.get("commit")):
                self.gate_problems.append(f"{name}: исправление {fixed_in!r} не входит в коммит кандидата")
            rechecks = blocker.get("recheck_rows")
            if not isinstance(rechecks, list) or not rechecks:
                self.gate_problems.append(f"{name}: не указаны строки перепроверки")
                continue
            for row_id in rechecks:
                if self.results.get(row_id, ("missing",))[0] != "accepted":
                    self.gate_problems.append(f"{name}: перепроверка {row_id} не принята")

    def is_ancestor(self, older, newer):
        try:
            result = subprocess.run(["git", "-C", str(self.repo), "merge-base", "--is-ancestor", older, newer],
                                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=False)
        except OSError:
            return False
        return result.returncode == 0

    def judge_report(self):
        report = self.evidence.get("report")
        if not isinstance(report, dict):
            self.gate_problems.append("отчёт о готовности не опубликован")
            return
        problem = self.ref_problem(report, "отчёт о готовности")
        if problem:
            self.gate_problems.append(problem)
        if report.get("commit") != self.candidate.get("commit"):
            self.gate_problems.append("отчёт о готовности относится к другому кандидату")
        if not str(report.get("published_url") or "").startswith("https://"):
            self.gate_problems.append("у отчёта о готовности нет опубликованного адреса https://")
        problem = self.time_problem(report.get("published_at"), "отчёт: published_at", self.built_at)
        if problem:
            self.gate_problems.append(problem)

    def judge_decision(self):
        same_commit = [d for d in self.decisions() if d.get("commit") == self.candidate.get("commit")]
        mine = [d for d in same_commit if d.get("gate") == self.gate]
        if len(mine) != len(same_commit):
            self.notes.append("решения других рубежей для этого коммита не учитываются")
        if not mine:
            return
        if len(mine) > 1:
            self.gate_problems.append("для рубежа и кандидата записано несколько решений")
            return
        decision = mine[0]
        problems = []
        if decision.get("version") != self.candidate.get("version"):
            problems.append("решение: версия не кандидата")
        if decision.get("outcome") not in ("approved", "rejected"):
            problems.append("решение: outcome должен быть approved или rejected")
        if not str(decision.get("decided_by") or "").strip():
            problems.append("решение: не указан decided_by")
        problem = self.ref_problem(decision.get("ref"), "решение")
        if problem:
            problems.append(problem)
        latest = [parse_time(row.get("recorded_at")) for row in self.evidence.get("rows", []) if isinstance(row, dict)]
        if self.gate == "stable" and isinstance(self.evidence.get("report"), dict):
            latest.append(parse_time(self.evidence["report"].get("published_at")))
        latest = max([moment for moment in latest if moment] or [self.built_at])
        problem = self.time_problem(decision.get("decided_at"), "решение: decided_at", latest,
                                    "принято раньше последнего результата или отчёта")
        if problem:
            problems.append(problem)
        self.gate_problems += problems
        self.decision = decision

    # -- verdict

    def complete(self):
        return not self.gate_problems and all(state == "accepted" for state, _ in self.results.values())

    def verdict(self):
        if self.stop:
            return STOP
        if not self.complete():
            return REJECTED
        if self.decision is None:
            return AWAITING
        return OK if self.decision.get("outcome") == "approved" else REJECTED

    def summary(self):
        counts = {state: 0 for state in STATE_TITLES}
        for state, _ in self.results.values():
            counts[state] += 1
        verdict = self.verdict()
        return {
            "verdict": verdict,
            "verdict_title": VERDICT_TITLES[verdict],
            "gate": self.gate,
            "candidate": {key: self.candidate.get(key) for key in ("commit", "version", "tag", "channel")},
            "counts": counts,
            "stop": {flag: rows for flag, rows in sorted(self.stop.items())},
            "gate_problems": self.gate_problems,
            "notes": self.notes,
            "rows": [{"id": spec.id, "state": self.results[spec.id][0], "reasons": self.results[spec.id][1]}
                     for spec in M.required(self.gate)],
        }


# ---------------------------------------------------------------- output


def cell(text):
    return str(text if text not in (None, "") else "—").replace("|", "\\|").replace("\n", " ")


def markdown(judge):
    data = judge.summary()
    candidate = judge.candidate
    rows = {row.get("id"): row for row in judge.evidence.get("rows", []) if isinstance(row, dict)}
    lines = [
        f"# Готовность {cell(candidate.get('tag'))}: {M.GATE_TITLES[judge.gate]}",
        "",
        f"**{data['verdict_title']}** (код {data['verdict']}). Отчёт собран `experiments/release-310/readiness.py` "
        "по файлам доказательств. Он не заменяет решение владельца и не публикует выпуск.",
        "",
        f"- Коммит: `{cell(candidate.get('commit'))}`, версия `{cell(candidate.get('version'))}`, "
        f"канал {cell(candidate.get('channel'))}, сборка {cell(candidate.get('built_at'))}",
    ]
    for asset in M.ASSETS.values():
        lines.append(f"- `{asset}`: `{cell((candidate.get('assets') or {}).get(asset))}`")
    counts = ", ".join(f"{STATE_TITLES[state]} {count}" for state, count in data["counts"].items())
    lines += ["", f"Строк для рубежа: {len(data['rows'])}. {counts}.", ""]
    if data["stop"]:
        lines.append("## Стоп-условия")
        lines.append("")
        for flag, row_ids in data["stop"].items():
            lines.append(f"- {M.STOP_FLAGS[flag]}: {', '.join(row_ids)}")
        lines.append("")
    if data["gate_problems"] or data["notes"]:
        lines += ["## Рубеж", ""]
        lines += [f"- {problem}" for problem in data["gate_problems"]]
        lines += [f"- Заметка: {note}" for note in data["notes"]]
        lines.append("")
    if judge.decision:
        d = judge.decision
        lines += ["## Решение владельца", "",
                  f"{cell(d.get('outcome'))}, {cell(d.get('decided_by'))}, {cell(d.get('decided_at'))}, "
                  f"`{cell((d.get('ref') or {}).get('path'))}`", ""]
    lines += ["## Строки", "",
              "| Строка | ОС | Сборка | Вход | Ожидаемое | Фактическое | Доказательство | Ответственный | Итог |",
              "|---|---|---|---|---|---|---|---|---|"]
    for item in data["rows"]:
        spec, row = M.BY_ID[item["id"]], rows.get(item["id"], {})
        build = row.get("build") if isinstance(row.get("build"), dict) else {}
        built = f"{str(build.get('commit') or '')[:12]} {str(build.get('sha256') or '')[:12]}".strip()
        refs = [ref.get("path") for ref in (row.get("evidence") if isinstance(row.get("evidence"), list) else [])
                if isinstance(ref, dict)]
        verdict = STATE_TITLES[item["state"]]
        if item["reasons"] and item["state"] != "accepted":
            verdict += ": " + "; ".join(item["reasons"])
        lines.append("| " + " | ".join(cell(value) for value in (
            spec.id, M.OS_LABELS.get(spec.os, "все"), built, spec.input, spec.expected, row.get("actual"),
            ", ".join(refs), row.get("owner"), verdict)) + " |")
    return "\n".join(lines) + "\n"


def rows_markdown(gate):
    lines = ["| Строка | Рубеж | ОС | Вход | Ожидаемое | Проверки |", "|---|---|---|---|---|---|"]
    for spec in M.required(gate):
        lines.append("| " + " | ".join(cell(value) for value in (
            spec.id, spec.gate, M.OS_LABELS.get(spec.os, "все"), spec.input, spec.expected,
            ", ".join(spec.checks) or spec.kind)) + " |")
    return "\n".join(lines) + "\n"


# ---------------------------------------------------------------- CLI


def main(argv=None):
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = parser.add_subparsers(dest="command", required=True)

    rows = commands.add_parser("rows", help="перечислить строки матрицы для рубежа")
    rows.add_argument("--gate", choices=M.GATES, default="stable")
    rows.add_argument("--json", action="store_true")

    candidate = commands.add_parser("candidate", help="опознать кандидата по SHA256SUMS и crown-update.json")
    candidate.add_argument("--commit", required=True)
    candidate.add_argument("--sums", required=True)
    candidate.add_argument("--version-file", required=True)
    candidate.add_argument("--built-at", required=True)
    candidate.add_argument("--out", required=True)

    blank = commands.add_parser("template", help="пустой файл доказательств для кандидата и рубежа")
    blank.add_argument("--candidate", required=True)
    blank.add_argument("--gate", choices=M.GATES, required=True)
    blank.add_argument("--out", required=True)

    check = commands.add_parser("check", help="проверить доказательства")
    check.add_argument("--candidate", required=True)
    check.add_argument("--evidence", required=True)
    check.add_argument("--gate", choices=M.GATES, required=True)
    check.add_argument("--evidence-root", required=True)
    check.add_argument("--repo", default=str(ROOT))
    check.add_argument("--now", help="время проверки ISO 8601, по умолчанию текущее")
    check.add_argument("--out", help="записать отчёт Markdown в новый файл")
    check.add_argument("--json", action="store_true")

    args = parser.parse_args(argv)
    try:
        if args.command == "rows":
            if args.json:
                print(json.dumps([asdict(spec) for spec in M.required(args.gate)], ensure_ascii=False, indent=2))
            else:
                print(rows_markdown(args.gate), end="")
            return OK
        if args.command == "candidate":
            write_new(args.out, json.dumps(make_candidate(args.commit, args.sums, args.version_file, args.built_at),
                                           ensure_ascii=False, indent=2) + "\n")
            return OK
        if args.command == "template":
            write_new(args.out, json.dumps(template(load_json(args.candidate), args.gate),
                                           ensure_ascii=False, indent=2) + "\n")
            return OK
        now = parse_time(args.now) if args.now else None
        if args.now and now is None:
            raise FormatError("--now: нужно время ISO 8601 с зоной")
        if not Path(args.evidence_root).is_dir():
            raise FormatError(f"{args.evidence_root}: нет каталога доказательств")
        judge = Judge(load_json(args.candidate), load_json(args.evidence), args.gate, args.evidence_root,
                      args.repo, now).run()
        report = markdown(judge)
        if args.out:
            write_new(args.out, report)
        if args.json:
            print(json.dumps(judge.summary(), ensure_ascii=False, indent=2))
        elif not args.out:
            print(report, end="")
        else:
            print(VERDICT_TITLES[judge.verdict()])
        return judge.verdict()
    except FormatError as error:
        print(f"ошибка: {error}", file=sys.stderr)
        return USAGE


if __name__ == "__main__":
    sys.exit(main())
