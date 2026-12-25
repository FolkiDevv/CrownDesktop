from contextlib import closing
from copy import deepcopy
import json
from pathlib import Path
import sqlite3
import struct
import tempfile
import unittest

import compare
import fixtures


def read_archive(path):
    with path.open("rb") as stream:
        def read(n):
            data = stream.read(n)
            if len(data) != n:
                raise ValueError("truncated")
            return data

        def uint():
            return struct.unpack("<I", read(4))[0]

        def text():
            return read(uint()).decode("utf-16-le")

        if read(4) != b"THRN":
            raise ValueError("bad magic")
        version = uint()
        meta = json.loads(text())
        files = {text(): read(uint()) for _ in range(uint())}
        if stream.read():
            raise ValueError("trailing bytes")
        return version, meta, files


class Inputs(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        temp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(temp.cleanup)
        cls.root = Path(temp.name) / "input"
        fixtures.generate(cls.root)

    def test_device_settings_not_in_v2(self):
        for v in (1, 2):
            version, meta, files = read_archive(self.root / f"v{v}.thrn")
            self.assertEqual(version, v)
            self.assertEqual("parts" in meta, v == 2)
            if v == 2:
                self.assertNotIn("connection_method", json.loads(files["crown.json"]))
                self.assertTrue(meta["parts"]["profiles"])
            with closing(sqlite3.connect(":memory:")) as db:
                db.deserialize(files["database"])
                self.assertEqual(db.execute("PRAGMA quick_check").fetchone(), ("ok",))
                settings = dict(db.execute("SELECT key,value FROM settings"))
                for key in fixtures.DEVICE:
                    self.assertEqual(key in settings, v == 1)
                self.assertEqual(settings["future_setting"], "keep me")
                self.assertEqual(list(db.execute("SELECT id, route_id FROM groups ORDER BY id")),
                                 [(1, 6), (2, -1)])

    def test_truncated_backup(self):
        with self.assertRaisesRegex(ValueError, "truncated"):
            read_archive(self.root / "broken.thrn")

    def test_never_overwrite(self):
        with self.assertRaises(FileExistsError):
            fixtures.generate(self.root)

    def test_linked_and_missing_hops(self):
        with closing(sqlite3.connect(self.root / "dependencies/config/crown.db")) as db:
            profiles = {key: json.loads(data) for key, data in
                        db.execute("SELECT id, outbound_json FROM profiles")}
            self.assertEqual(profiles[13]["list"], [11, 12])
            self.assertEqual(profiles[14]["list"], [11, 99])
            self.assertNotIn(99, profiles)
            self.assertEqual(profiles[11]["future"], {"enabled": True})


class Comparison(unittest.TestCase):
    def setUp(self):
        self.obj = {
            "route": {"rules": [{"outbound": "direct"}, {"outbound": "proxy"}]},
            "dns": {"servers": ["192.0.2.53"]},
            "inbounds": [{"listen_port": 12080, "strict_route": True}],
        }
        self.expected = {"route-5.json": compare.canonical(self.obj)}

    def test_reject_semantic_changes(self):
        for change in (
                lambda o: o["route"]["rules"].reverse(),
                lambda o: o["dns"]["servers"].append("192.0.2.54"),
                lambda o: o["route"]["rules"].pop(),
                lambda o: o["inbounds"][0].update(listen_port=12081),
                lambda o: o["inbounds"][0].update(strict_route=False)):
            obj = deepcopy(self.obj)
            change(obj)
            with self.assertRaisesRegex(ValueError, "route-5.json"):
                compare.compare(self.expected, {"route-5.json": compare.canonical(obj)})
        with self.assertRaisesRegex(ValueError, "route-5.json"):
            compare.compare(self.expected, {})

    def test_object_order_is_not_significant(self):
        obj = dict(reversed(self.obj.items()))
        compare.compare(self.expected, {"route-5.json": compare.canonical(obj)})

    def test_prepare_is_checked_separately_from_dump(self):
        baseline = {"stand/profile-11.json": compare.canonical({"singbox": self.obj})}
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            (root / "prepare.json").write_text(
                json.dumps({"server_tag": "direct", "auto_learning": True}), encoding="utf-8")
            with self.assertRaisesRegex(ValueError, "unexpected prepare"):
                compare.compare_start(baseline, root)

    def test_corrupt_manifest(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            for case in fixtures.CASES:
                (root / case).mkdir()
                (root / case / "manifest.json").write_text(
                    json.dumps({"format": 1, "profiles": [], "routes": []}), encoding="utf-8")
            self.assertEqual(len(compare.snapshot(root)), len(fixtures.CASES))
            (root / "clean/route-5.json").write_text("{}", encoding="utf-8")
            with self.assertRaisesRegex(ValueError, "unlisted"):
                compare.snapshot(root)


class StoredBaseline(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.path = Path(temp.name) / "expected.json"
        manifest = {"format": 1, "platform": "windows", "profiles": [], "routes": []}
        self.outputs = {f"{case}/manifest.json": compare.canonical(manifest) for case in fixtures.CASES}
        self.outputs["stand/route-5.json"] = compare.canonical({"dns": "192.0.2.53"})
        self.path.write_text(json.dumps(compare.metadata(self.outputs)), encoding="utf-8")

    def test_committed_paths(self):
        meta = json.loads(compare.EXPECTED.read_text(encoding="utf-8"), object_pairs_hook=compare.unique)
        self.assertEqual(meta["revision"], compare.REVISION)
        self.assertEqual(meta["platform"], "windows")
        self.assertEqual(len(meta["files"]), 39)
        for case in fixtures.CASES:
            self.assertIn(f"{case}/manifest.json", meta["files"])
        for checksum in [meta["sha256"], *meta["files"].values()]:
            self.assertRegex(checksum, r"^[0-9a-f]{64}$")

    def test_metadata_only(self):
        compare.verify(self.outputs, self.path)
        self.assertNotIn("192.0.2.53", self.path.read_text(encoding="utf-8"))
        with self.assertRaisesRegex(ValueError, "file name"):
            compare.metadata({**self.outputs, "stand/device-name.json": b"{}"})

    def test_missing_extra_or_changed_output(self):
        for change in ("missing", "extra", "changed"):
            with self.subTest(change=change):
                candidate = self.outputs.copy()
                if change == "missing":
                    del candidate["stand/route-5.json"]
                elif change == "extra":
                    candidate["stand/route-6.json"] = b"{}"
                else:
                    candidate["stand/route-5.json"] = compare.canonical({"dns": "192.0.2.54"})
                with self.assertRaisesRegex(ValueError, "stand/route-"):
                    compare.verify(candidate, self.path)

    def test_wrong_platform_or_digest(self):
        candidate = {**self.outputs, "stand/manifest.json": b'{"platform":"linux"}'}
        with self.assertRaisesRegex(ValueError, "Windows"):
            compare.verify(candidate, self.path)
        meta = compare.metadata(self.outputs)
        meta["sha256"] = "0" * 64
        self.path.write_text(json.dumps(meta), encoding="utf-8")
        with self.assertRaisesRegex(ValueError, "tree digest"):
            compare.verify(self.outputs, self.path)


if __name__ == "__main__":
    unittest.main()
