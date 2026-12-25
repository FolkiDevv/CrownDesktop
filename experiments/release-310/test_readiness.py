"""Synthetic evidence only: every value below is made up for the tests and proves nothing about a release."""

import copy
import hashlib
import io
import json
import subprocess
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from datetime import datetime, timezone
from pathlib import Path

import matrix as M
import readiness as R

BUILT = "2027-01-01T00:00:00Z"
BUDGETS_FIXED = "2027-01-01T01:00:00Z"
RECORDED = "2027-01-02T00:00:00Z"
PUBLISHED = "2027-01-03T00:00:00Z"
DECIDED = "2027-01-04T00:00:00Z"
NOW = datetime(2027, 1, 5, tzinfo=timezone.utc)
VERSIONS = {"preview-first": "1.1.0-pre.1", "preview-next": "1.1.0-pre.2", "stable": "1.1.0"}


def sha(text):
    return hashlib.sha256(text.encode()).hexdigest()


def fake_assets(seed):
    return {asset: sha(seed + asset) for asset in M.ASSETS.values()}


class World:
    """A complete, accepted evidence set for one gate, built in a temporary evidence root."""

    def __init__(self, gate, commit="c" * 40, repo=None):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        self.gate = gate
        self.repo = repo or self.root
        version = VERSIONS[gate]
        self.candidate = {
            "format": 1, "commit": commit, "version": version, "tag": "v" + version,
            "channel": M.GATE_CHANNEL[gate], "built_at": BUILT, "assets": fake_assets(version),
            "sources": {"sums_sha256": sha("sums"), "version_file_sha256": sha("version")},
        }
        self.evidence = R.template(self.candidate, gate)
        self.ref = self.file("result.txt", "synthetic result")
        baseline = self.evidence["baseline"]
        baseline["qt_last_compatible"] = {"tag": "v1.0.0-pre.8", "commit": "1" * 40, "assets": fake_assets("pre.8")}
        baseline["qt_older_supported"] = {"tag": "v1.0.0-pre.5", "commit": "2" * 40, "assets": fake_assets("pre.5")}
        self.evidence["budgets"] = {
            "fixed_at": BUDGETS_FIXED, "ref": self.file("budgets.md", "synthetic budgets"),
            "metrics": {key: {"start_ms": {"max": 100, "unit": "ms"}} for key in M.OS_LABELS},
        }
        previews = [("preview-first", "1.1.0-pre.1", "d" * 40), ("preview-next", "1.1.0-pre.2", "e" * 40)]
        for preview_gate, preview_version, preview_commit in previews[:M.gate_index(gate)]:
            self.evidence["previews"].append({"tag": "v" + preview_version, "commit": preview_commit})
            self.evidence["decisions"].append(self.decision(preview_gate, preview_commit, preview_version))
        for row in self.evidence["rows"]:
            self.fill(M.BY_ID[row["id"]], row)
        if gate == "stable":
            self.evidence["report"] = dict(self.file("report.md", "synthetic report"), commit=commit,
                                           published_url="https://example.invalid/report", published_at=PUBLISHED)

    def file(self, name, text):
        (self.root / name).write_text(text, encoding="utf-8")
        return {"path": name, "sha256": sha(text)}

    def decision(self, gate, commit, version, outcome="approved", decided_at=DECIDED):
        return {"gate": gate, "commit": commit, "version": version, "outcome": outcome,
                "decided_by": "synthetic owner", "decided_at": decided_at,
                "ref": self.file(f"decision-{gate}-{commit[:4]}.md", "synthetic decision " + gate)}

    def decide(self, outcome="approved"):
        self.evidence["decisions"].append(
            self.decision(self.gate, self.candidate["commit"], self.candidate["version"], outcome))

    def fill(self, spec, row):
        row.update(status="pass", actual="synthetic", evidence=[dict(self.ref)], recorded_at=RECORDED)
        if spec.os:
            row.update(vm="vm-" + spec.os, os_version="synthetic")
        if spec.checks:
            row["checks"] = {name: True for name in spec.checks}
        if spec.kind == "install-from":
            build = self.evidence["baseline"]["qt_last_compatible" if spec.source == "last" else "qt_older_supported"]
            row["from"] = {"tag": build["tag"], "sha256": build["assets"][M.ASSETS[spec.os]]}
        if spec.kind == "perf":
            row.update(vm_baseline="vm-" + spec.os, server_set="synthetic set", control_build="synthetic qt",
                       metrics=[{"name": "start_ms", "unit": "ms", "baseline": 80, "candidate": 90}])
        if spec.kind == "chain":
            row["chain"] = ["v1.0.0-pre.8"] + [p["tag"] for p in self.evidence["previews"]] + [self.candidate["tag"]]
        if spec.kind == "halt":
            row["method"] = "higher-version-fix"

    def row(self, row_id):
        return next(row for row in self.evidence["rows"] if row["id"] == row_id)

    def judge(self):
        return R.Judge(copy.deepcopy(self.candidate), copy.deepcopy(self.evidence), self.gate, self.root,
                       self.repo, NOW).run()

    def close(self):
        self.tmp.cleanup()


class Base(unittest.TestCase):
    gate = "preview-first"

    def setUp(self):
        self.world = World(self.gate)
        self.addCleanup(self.world.close)

    def verdict(self):
        return self.world.judge().verdict()

    def state(self, row_id):
        judge = self.world.judge()
        return judge.results[row_id]

    def assertRow(self, row_id, state, reason=""):
        actual, reasons = self.state(row_id)
        self.assertEqual(actual, state, reasons)
        if reason:
            self.assertRegex("; ".join(reasons), reason)

    def assertGate(self, reason, verdict=R.REJECTED):
        judge = self.world.judge()
        self.assertEqual(judge.verdict(), verdict, judge.gate_problems)
        self.assertRegex("; ".join(judge.gate_problems), reason)


class Matrix(unittest.TestCase):
    def test_counts(self):
        self.assertEqual(len(M.required("preview-first")), 85)
        self.assertEqual(len(M.required("preview-next")), 92)
        self.assertEqual(len(M.required("stable")), 93)

    def test_every_os_has_methods_modes_and_sources(self):
        for os_key in M.OS_LABELS:
            ids = {row.id for row in M.ALL_ROWS if row.os == os_key}
            for method, _ in M.METHODS:
                for mode, _ in M.MODES:
                    self.assertIn(f"connect.{method}.{mode}.{os_key}", ids)
            for name in ("install.clean", "install.from-last-qt", "install.from-older", "update-chain", "rollback",
                         "autostart", "network-change", "tray", "perf"):
                self.assertIn(f"{name}.{os_key}", ids)

    def test_stop_on_fail_names_a_stop_flag(self):
        for row in M.ALL_ROWS:
            self.assertIn(row.stop_on_fail, (None, *M.STOP_FLAGS), row.id)
            self.assertIn(row.gate, M.GATES, row.id)


class Candidate(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.dir = Path(self.tmp.name)
        self.assets = fake_assets("x")

    def write(self, sums, files, version="1.1.0-pre.1", tag="v1.1.0-pre.1", channel="preview"):
        (self.dir / "SHA256SUMS").write_text("".join(f"{v}  {k}\n" for k, v in sums.items()), encoding="utf-8")
        document = {"format": 1, "version": version, "tag": tag, "channel": channel, "notes": "",
                    "files": [{"name": k, "sha256": v, "size": 1} for k, v in files.items()]}
        (self.dir / "crown-update.json").write_text(json.dumps(document), encoding="utf-8")

    def make(self):
        return R.make_candidate("c" * 40, self.dir / "SHA256SUMS", self.dir / "crown-update.json", BUILT)

    def test_identified(self):
        self.write(self.assets, self.assets)
        candidate = self.make()
        self.assertEqual(candidate["assets"], self.assets)
        self.assertEqual(candidate["channel"], "preview")

    def test_version_file_disagrees_with_sums(self):
        self.write(self.assets, dict(self.assets, **{"Crown-linux-x64.zip": "0" * 64}))
        with self.assertRaisesRegex(R.FormatError, "расходятся"):
            self.make()

    def test_renamed_asset(self):
        assets = dict(self.assets)
        assets["Crown-simple-test-linux-x64.zip"] = assets.pop("Crown-linux-x64.zip")
        self.write(assets, assets)
        with self.assertRaisesRegex(R.FormatError, "контрактными"):
            self.make()

    def test_channel_must_follow_version(self):
        self.write(self.assets, self.assets, channel="stable")
        with self.assertRaisesRegex(R.FormatError, "канал"):
            self.make()

    def test_template_refuses_other_channel(self):
        self.write(self.assets, self.assets)
        with self.assertRaisesRegex(R.FormatError, "канала stable"):
            R.template(self.make(), "stable")


class PreviewFirst(Base):
    def test_template_is_all_missing(self):
        world = self.world
        world.evidence = R.template(world.candidate, "preview-first")
        judge = world.judge()
        self.assertEqual(judge.verdict(), R.REJECTED)
        self.assertEqual(judge.summary()["counts"]["missing"], 85)

    def test_complete_awaits_owner(self):
        self.assertEqual(self.verdict(), R.AWAITING)

    def test_approved_decision(self):
        self.world.decide()
        self.assertEqual(self.verdict(), R.OK)

    def test_owner_rejected(self):
        self.world.decide("rejected")
        self.assertEqual(self.verdict(), R.REJECTED)

    def test_decision_before_last_result(self):
        self.world.decide()
        self.world.evidence["decisions"][-1]["decided_at"] = "2027-01-01T12:00:00Z"
        self.assertGate("раньше последнего результата")

    def test_decision_while_incomplete_is_noted(self):
        self.world.decide()
        self.world.evidence["rows"].pop()
        judge = self.world.judge()
        self.assertEqual(judge.verdict(), R.REJECTED)
        self.assertIn("решение владельца записано при неполных доказательствах", judge.notes)

    def test_missing_row(self):
        self.world.evidence["rows"] = [r for r in self.world.evidence["rows"] if r["id"] != "tray.linux-x64"]
        self.assertRow("tray.linux-x64", "missing")
        self.assertEqual(self.verdict(), R.REJECTED)

    def test_unknown_row(self):
        self.world.evidence["rows"].append(dict(self.world.row("tray.linux-x64"), id="tray.freebsd"))
        self.assertGate("нет в матрице")

    def test_other_commit(self):
        self.world.row("autostart.windows-x64")["build"]["commit"] = "f" * 40
        self.assertRow("autostart.windows-x64", "rejected", "другой коммит")

    def test_other_asset_hash(self):
        self.world.row("autostart.macos-arm64")["build"]["sha256"] = "0" * 64
        self.assertRow("autostart.macos-arm64", "rejected", "Crown-macos-arm64.zip")

    def test_evidence_candidate_differs(self):
        self.world.evidence["candidate"] = dict(self.world.candidate, version="1.1.0-pre.9")
        self.assertGate("не совпадает с файлом кандидата")

    def test_stale_result(self):
        self.world.row("tray.windows-x64")["recorded_at"] = "2026-12-31T23:00:00Z"
        self.assertRow("tray.windows-x64", "rejected", "устарел")

    def test_future_result(self):
        self.world.row("tray.windows-x64")["recorded_at"] = "2027-02-01T00:00:00Z"
        self.assertRow("tray.windows-x64", "rejected", "из будущего")

    def test_time_without_zone(self):
        self.world.row("tray.windows-x64")["recorded_at"] = "2027-01-02T00:00:00"
        self.assertRow("tray.windows-x64", "rejected", "с зоной")

    def test_failing(self):
        row = self.world.row("failure.ui-loss.linux-x64")
        row.update(status="fail", actual="окно не вернулось", owner="#999")
        self.assertRow("failure.ui-loss.linux-x64", "failed", "окно не вернулось")
        self.assertEqual(self.verdict(), R.REJECTED)

    def test_failing_without_owner(self):
        self.world.row("failure.ui-loss.linux-x64").update(status="fail", owner="")
        self.assertRow("failure.ui-loss.linux-x64", "failed", "ответственный")

    def test_blocked(self):
        self.world.row("tray.macos-arm64").update(status="blocked", owner="#308", actual="ждёт #308")
        self.assertRow("tray.macos-arm64", "blocked")

    def test_no_vm_is_a_gap(self):
        for row in self.world.evidence["rows"]:
            if row["os"] == "macos-arm64":
                row.update(status="no-vm", owner="владелец ВМ")
        judge = self.world.judge()
        self.assertEqual(judge.verdict(), R.REJECTED)
        self.assertEqual(judge.summary()["counts"]["gap"], 27)

    def test_stop_flag_on_passing_row(self):
        self.world.row("connect.tun.smart.windows-x64")["stop_flags"] = ["data-loss"]
        judge = self.world.judge()
        self.assertEqual(judge.verdict(), R.STOP)
        self.assertEqual(judge.stop, {"data-loss": ["connect.tun.smart.windows-x64"]})

    def test_stop_overrides_owner_approval(self):
        self.world.decide()
        self.world.row("tray.linux-x64")["stop_flags"] = ["control-loss"]
        self.assertEqual(self.verdict(), R.STOP)

    def test_failed_safety_row_stops(self):
        self.world.row("safety.direct-traffic.linux-x64").update(status="fail", owner="#1")
        judge = self.world.judge()
        self.assertEqual(judge.verdict(), R.STOP)
        self.assertIn("direct-traffic", judge.stop)

    def test_unknown_stop_flag(self):
        self.world.row("tray.linux-x64")["stop_flags"] = ["minor"]
        self.assertRow("tray.linux-x64", "rejected", "неизвестное стоп-условие")

    def test_changed_expectation(self):
        self.world.row("tray.linux-x64")["expected"] = "Трей есть"
        self.assertRow("tray.linux-x64", "rejected", "изменены")

    def test_unconfirmed_check(self):
        self.world.row("exit.automation.windows-x64")["checks"]["api_works_after_cancel"] = False
        self.assertRow("exit.automation.windows-x64", "rejected", "api_works_after_cancel")

    def test_evidence_hash(self):
        self.world.row("tray.linux-x64")["evidence"] = [{"path": "result.txt", "sha256": "0" * 64}]
        self.assertRow("tray.linux-x64", "rejected", "не совпадает")

    def test_evidence_missing_file(self):
        self.world.row("tray.linux-x64")["evidence"] = [{"path": "gone.txt", "sha256": "0" * 64}]
        self.assertRow("tray.linux-x64", "rejected", "нет в каталоге")

    def test_evidence_outside_root(self):
        self.world.row("tray.linux-x64")["evidence"] = [{"path": "../result.txt", "sha256": "0" * 64}]
        self.assertRow("tray.linux-x64", "rejected", "выходит за каталог")

    def test_no_evidence(self):
        self.world.row("tray.linux-x64")["evidence"] = []
        self.assertRow("tray.linux-x64", "rejected", "нет доказательств")

    def test_install_from_other_qt(self):
        self.world.row("install.from-last-qt.linux-x64")["from"]["tag"] = "v1.0.0-pre.7"
        self.assertRow("install.from-last-qt.linux-x64", "rejected", "baseline.qt_last_compatible")

    def test_older_install_not_older(self):
        self.world.evidence["baseline"]["qt_older_supported"]["tag"] = "v1.0.0-pre.9"
        for row in self.world.evidence["rows"]:
            if row["id"].startswith("install.from-older."):
                row["from"]["tag"] = "v1.0.0-pre.9"
        self.assertRow("install.from-older.linux-x64", "rejected", "не старее последней")

    def test_unset_baseline(self):
        self.world.evidence["baseline"]["qt_last_compatible"]["tag"] = None
        self.assertRow("install.from-last-qt.windows-x64", "rejected", "тег не задан")

    def test_budgets_not_fixed(self):
        self.world.evidence["budgets"]["fixed_at"] = None
        self.assertRow("perf.linux-x64", "rejected", "не зафиксированы")

    def test_budgets_fixed_after_measurement(self):
        self.world.evidence["budgets"]["fixed_at"] = "2027-01-03T00:00:00Z"
        self.assertRow("perf.linux-x64", "rejected", "не до замера")

    def test_no_budget_for_os(self):
        self.world.evidence["budgets"]["metrics"]["macos-arm64"] = {}
        self.assertRow("perf.macos-arm64", "rejected", "нет бюджетов")

    def test_over_budget_without_analysis(self):
        self.world.row("perf.linux-x64")["metrics"][0]["candidate"] = 120
        self.assertRow("perf.linux-x64", "rejected", "сверх бюджета без разбора")

    def test_over_budget_with_analysis(self):
        metric = self.world.row("perf.linux-x64")["metrics"][0]
        metric.update(candidate=120, analysis=self.world.file("analysis.md", "synthetic analysis"))
        self.assertRow("perf.linux-x64", "accepted")

    def test_unmeasured_metric(self):
        self.world.evidence["budgets"]["metrics"]["linux-x64"]["memory_mb"] = {"max": 1, "unit": "MB"}
        self.assertRow("perf.linux-x64", "rejected", "не измерены метрики: memory_mb")

    def test_other_vm_than_control(self):
        self.world.row("perf.linux-x64")["vm_baseline"] = "another vm"
        self.assertRow("perf.linux-x64", "rejected", "не на той ВМ")

    def test_first_preview_already_recorded(self):
        self.world.evidence["previews"].append({"tag": "v1.0.9-pre.1", "commit": "9" * 40})
        self.assertGate("используйте рубеж preview-next")

    def test_open_blocker(self):
        self.world.evidence["blockers"].append({"id": "#999", "state": "open"})
        self.assertGate("#999 не устранена")

    def test_malformed_sections_are_reported(self):
        self.world.evidence["baseline"] = []
        self.world.evidence["budgets"] = {"fixed_at": BUDGETS_FIXED, "metrics": []}
        self.world.row("perf.linux-x64")["metrics"] = [{"name": ["start_ms"]}]
        judge = self.world.judge()
        self.assertEqual(judge.verdict(), R.REJECTED)
        self.assertIn("базовая ревизия Qt", "; ".join(judge.gate_problems))
        self.assertRow("perf.linux-x64", "rejected", "без бюджета")

    def test_wrong_gate_in_evidence(self):
        self.world.evidence["gate"] = "stable"
        self.assertGate("для рубежа 'stable'")


class PreviewNext(Base):
    gate = "preview-next"

    def test_complete(self):
        self.world.decide()
        self.assertEqual(self.verdict(), R.OK)

    def test_needs_approved_first_preview(self):
        self.world.evidence["decisions"][0]["outcome"] = "rejected"
        self.assertGate("без одобренного решения")

    def test_chain_through_unknown_preview(self):
        self.world.row("update-chain.linux-x64")["chain"][1] = "v1.0.9-pre.3"
        self.assertRow("update-chain.linux-x64", "rejected", "без одобренного решения")

    def test_chain_downgrade(self):
        self.world.row("update-chain.linux-x64")["chain"] = ["v1.0.0-pre.8", "v1.1.0-pre.1", "v1.0.0-pre.9",
                                                             "v1.1.0-pre.2"]
        self.assertRow("update-chain.linux-x64", "rejected", "не строго растут")

    def test_failed_chain_stops(self):
        self.world.row("update-chain.windows-x64").update(status="fail", owner="#309")
        self.assertEqual(self.verdict(), R.STOP)

    def test_auto_downgrade_is_not_a_halt(self):
        self.world.row("halt.rehearsal")["method"] = "auto-downgrade"
        self.assertRow("halt.rehearsal", "rejected", "автоматического понижения нет")

    def test_rollback_restoring_snapshot(self):
        self.world.row("rollback.macos-arm64")["checks"]["no_silent_snapshot_restore"] = False
        self.assertRow("rollback.macos-arm64", "rejected", "no_silent_snapshot_restore")


class Stable(Base):
    gate = "stable"

    def test_complete(self):
        self.world.decide()
        self.assertEqual(self.verdict(), R.OK)

    def test_preview_decision_is_not_a_stable_decision(self):
        self.world.evidence["decisions"].append(self.world.decision(
            "preview-next", self.world.candidate["commit"], self.world.candidate["version"]))
        judge = self.world.judge()
        self.assertEqual(judge.verdict(), R.AWAITING)
        self.assertIn("решения других рубежей для этого коммита не учитываются", judge.notes)

    def test_two_previews_needed(self):
        self.world.evidence["previews"].pop()
        self.world.evidence["decisions"].pop()
        self.assertGate("два одобренных preview")

    def test_repeated_preview_version_with_different_commit(self):
        first, second = self.world.evidence["previews"]
        second["tag"] = first["tag"]
        self.world.evidence["decisions"][1]["version"] = first["tag"][1:]
        self.assertGate("теги одобренных preview должны быть разными")

    def test_next_preview_cannot_predate_first(self):
        decisions = self.world.evidence["decisions"]
        decisions[0]["gate"], decisions[1]["gate"] = "preview-next", "preview-first"
        self.assertGate("каждый следующий должен быть новее")

    def test_stable_chain_must_include_both_preview_gates(self):
        self.world.row("update-chain.linux-x64")["chain"].pop(2)
        self.assertRow("update-chain.linux-x64", "rejected", "первый и следующий preview")

    def test_report_needed(self):
        self.world.evidence["report"] = None
        self.assertGate("не опубликован")

    def test_report_of_other_candidate(self):
        self.world.evidence["report"]["commit"] = "f" * 40
        self.assertGate("другому кандидату")

    def test_decision_before_report(self):
        self.world.decide()
        self.world.evidence["report"]["published_at"] = "2027-01-04T12:00:00Z"
        self.assertGate("раньше последнего результата или отчёта")

    def test_two_decisions(self):
        self.world.decide()
        self.world.decide("rejected")
        self.assertGate("несколько решений")


class Blockers(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        repo = Path(self.tmp.name)

        def git(*args):
            return subprocess.run(["git", "-c", "user.name=test", "-c", "user.email=test@example.invalid",
                                   "-c", "commit.gpgsign=false", "-C", str(repo), *args],
                                  check=True, capture_output=True, text=True).stdout.strip()

        git("init", "-q")
        git("commit", "-q", "--allow-empty", "-m", "fix")
        self.fix = git("rev-parse", "HEAD")
        git("commit", "-q", "--allow-empty", "-m", "candidate")
        self.world = World("preview-first", commit=git("rev-parse", "HEAD"), repo=repo)
        self.addCleanup(self.world.close)
        git("checkout", "-q", "--orphan", "other")
        git("commit", "-q", "--allow-empty", "-m", "elsewhere")
        self.elsewhere = git("rev-parse", "HEAD")

    def blocker(self, fixed_in, rechecks=("tray.linux-x64",)):
        self.world.evidence["blockers"] = [{"id": "#1", "state": "fixed", "fixed_in": fixed_in,
                                            "recheck_rows": list(rechecks)}]
        return self.world.judge()

    def test_fixed_and_rechecked(self):
        judge = self.blocker(self.fix)
        self.assertEqual(judge.verdict(), R.AWAITING, judge.gate_problems)

    def test_fix_not_in_candidate(self):
        self.assertIn("не входит в коммит кандидата", "; ".join(self.blocker(self.elsewhere).gate_problems))

    def test_recheck_not_accepted(self):
        self.world.row("tray.linux-x64")["status"] = "missing"
        self.assertIn("перепроверка tray.linux-x64 не принята", "; ".join(self.blocker(self.fix).gate_problems))

    def test_recheck_missing(self):
        self.assertIn("не указаны строки", "; ".join(self.blocker(self.fix, ()).gate_problems))


class Cli(unittest.TestCase):
    def run_main(self, *args):
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = R.main(list(args))
        return code, out.getvalue(), err.getvalue()

    def test_check_and_template(self):
        world = World("preview-first")
        self.addCleanup(world.close)
        candidate = world.root / "candidate.json"
        evidence = world.root / "evidence.json"
        candidate.write_text(json.dumps(world.candidate), encoding="utf-8")
        evidence.write_text(json.dumps(world.evidence), encoding="utf-8")
        code, out, _ = self.run_main("check", "--candidate", str(candidate), "--evidence", str(evidence),
                                     "--gate", "preview-first", "--evidence-root", str(world.root),
                                     "--now", "2027-01-05T00:00:00Z")
        self.assertEqual(code, R.AWAITING)
        self.assertIn("| Строка | ОС | Сборка | Вход | Ожидаемое | Фактическое | Доказательство |", out)
        code, _, _ = self.run_main("template", "--candidate", str(candidate), "--gate", "preview-first",
                                   "--out", str(world.root / "blank.json"))
        self.assertEqual(code, R.OK)
        code, _, err = self.run_main("template", "--candidate", str(candidate), "--gate", "preview-first",
                                     "--out", str(world.root / "blank.json"))
        self.assertEqual(code, R.USAGE)
        self.assertIn("уже существует", err)

    def test_duplicate_keys(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "e.json"
            path.write_text('{"format": 1, "format": 1}', encoding="utf-8")
            with self.assertRaisesRegex(R.FormatError, "повторяющиеся"):
                R.load_json(path)

    def test_rows(self):
        code, out, _ = self.run_main("rows", "--gate", "stable")
        self.assertEqual(code, R.OK)
        self.assertEqual(len(out.splitlines()), 2 + 93)


if __name__ == "__main__":
    unittest.main()
