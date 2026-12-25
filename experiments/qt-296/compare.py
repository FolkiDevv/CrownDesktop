"""Verify one Qt dump against the Windows baseline, or compare two dump trees."""

import argparse
import hashlib
import json
from pathlib import Path
import re

from fixtures import CASES

EXPECTED = Path(__file__).with_name("expected-windows.json")
REVISION = "4cf0cbad4202be3a491c29c073de6ea133803b11"


def canonical(obj):
    return json.dumps(obj, sort_keys=True, separators=(",", ":"), allow_nan=False).encode()


def unique(pairs):
    obj = dict(pairs)
    if len(obj) != len(pairs):
        raise ValueError("duplicate key")
    return obj


def snapshot(root):
    if {p.name for p in root.iterdir()} != set(CASES):
        raise ValueError(f"{root}: expected exactly {CASES}")
    result = {}
    for case in CASES:
        folder = root / case
        files = {path.name: json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=unique)
                 for path in folder.glob("*.json")}
        if "manifest.json" not in files:
            raise ValueError(f"{case}/manifest.json: missing file")
        manifest = files["manifest.json"]
        if manifest["format"] != 1:
            raise ValueError("unknown dump format")
        entries = [p[k] for p in manifest["profiles"] for k in ("config", "tun", "test")]
        entries.extend(r for r in manifest["routes"] if "file" in r or "error" not in r)
        expected = ["manifest.json"]
        for entry in entries:
            name = entry["file"]
            if name not in files:
                raise ValueError(f"{case}/{name}: missing file")
            if entry.get("error") != files[name].get("error"):
                raise ValueError(f"{case}/{name}: error differs from manifest")
            expected.append(name)
        if sorted(expected) != sorted(files):
            raise ValueError(f"{case}: duplicate, missing or unlisted file")
        result.update({case + "/" + name: canonical(obj) for name, obj in files.items()})
    return result


def compare(reference, candidate):
    different = sorted(k for k in reference.keys() | candidate.keys()
                       if reference.get(k) != candidate.get(k))
    if different:
        raise ValueError("different outputs: " + ", ".join(different))


def digest(snapshot):
    return hashlib.sha256(b"".join(k.encode() + b"\0" + snapshot[k] + b"\n"
                                   for k in sorted(snapshot))).hexdigest()


def metadata(outputs):
    """Keep only predictable paths and checksums, never dump contents."""
    for path in outputs:
        case, _, name = path.partition("/")
        if case not in CASES or not re.fullmatch(
                r"(manifest|route-\d+|profile-\d+(?:\.(?:tun|test))?)\.json", name):
            raise ValueError("unexpected dump file name")
    for case in CASES:
        if json.loads(outputs[f"{case}/manifest.json"])["platform"] != "windows":
            raise ValueError(f"{case}: expected a Windows dump")
    return {
        "revision": REVISION,
        "platform": "windows",
        "sha256": digest(outputs),
        "files": {name: hashlib.sha256(outputs[name]).hexdigest() for name in sorted(outputs)},
    }


def verify(outputs, expected_path=EXPECTED):
    expected = json.loads(expected_path.read_text(encoding="utf-8"), object_pairs_hook=unique)
    observed = metadata(outputs)
    compare(expected["files"], observed["files"])
    if expected != observed:
        raise ValueError(f"{expected_path}: unexpected revision, platform or tree digest")


def compare_start(reference, folder):
    """The probe exports the first RPC pair for the stand's manual server."""
    config = json.loads(reference["stand/profile-11.json"])["singbox"]
    expected = {
        "prepare": {"auto_learning": True, "server_tag": "proxy"},
        "start": {
            "core_config": config, "disable_stats": False,
            "need_extra_process": False, "extra_process_path": "", "extra_process_args": "",
            "extra_process_conf": "", "extra_no_out": False, "need_xray": False,
            "xray_config": "{}", "tun_ipv4_cidr": "", "xray_outbound_dns_strategy": "",
            "xray_lazy_start": False, "xray_idle_seconds": 0, "xray_full_idle_seconds": 0,
        },
    }
    for key, obj in expected.items():
        path = folder / (key + ".json")
        observed = json.loads(path.read_text(encoding="utf-8-sig"), object_pairs_hook=unique)
        if canonical(observed) != canonical(obj):
            raise ValueError(f"{path}: unexpected {key} RPC")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reference", type=Path, help="dump tree to verify or compare")
    parser.add_argument("candidate", type=Path, nargs="?", help="second tree for direct comparison")
    parser.add_argument("--sha256")
    parser.add_argument("--stand", type=Path, help="directory with prepared RPC evidence")
    parser.add_argument("--write-manifest", type=Path, help="new metadata file for two matching Windows runs")
    args = parser.parse_args(argv)
    if args.write_manifest and (not args.candidate or args.reference.resolve() == args.candidate.resolve()):
        parser.error("--write-manifest needs two independent dump trees")
    baseline = snapshot(args.reference)
    if args.candidate:
        compare(baseline, snapshot(args.candidate))
    else:
        verify(baseline)
    checksum = digest(baseline)
    if args.sha256 and args.sha256 != checksum:
        parser.error(f"unexpected SHA-256 {checksum}")
    if args.stand:
        compare_start(baseline, args.stand)
    if args.write_manifest:
        payload = metadata(baseline)
        with args.write_manifest.open("x", encoding="utf-8", newline="\n") as out:
            json.dump(payload, out, indent=2)
            out.write("\n")
    print(f"{len(baseline)} files match, SHA-256 {checksum}")


if __name__ == "__main__":
    try:
        main()
    except (OSError, KeyError, TypeError, ValueError) as error:
        raise SystemExit(f"verification failed: {error}") from None
