#!/usr/bin/env python3
"""Crown: the version file of a release, crown-update.json (docs/agents/release.md, FolkiDevv/CrownDesktop#110).

The updater (core/crown/update) reads it at the permanent links of the two channels instead of the GitHub API:
releases/latest/download/crown-update.json (the newest stable release) and releases/download/preview/crown-update.json
(the newest preview). It holds the version, its tag and channel, the release notes, and the SHA-256 and size of every
asset. A client checks all of it (core/crown/update ParseRelease) and downloads the asset from the release of the tag.

  release_version_file.py write <stable|preview> <tag> <dist dir> <notes file>
      writes <dist dir>/crown-update.json for the three assets in <dist dir> (.github/workflows/release.yml, Assemble)
  release_version_file.py check <stable|preview> <tag> <dist dir>
      checks <dist dir>/crown-update.json against the tag, the channel and the assets (script/release_publish.sh)

Fields may be added within a format; a change old clients would misread needs a new FORMAT, and old clients then
offer no update until they are updated by hand.
"""

import hashlib
import json
import os
import re
import sys

VERSION_FILE = "crown-update.json"
FORMAT = 1
# The asset names are a contract (docs/agents/release.md): the updater and the permanent links use them.
ASSETS = ("Crown-Setup-windows-x64.exe", "Crown-linux-x64.zip", "Crown-macos-arm64.zip")
# core/crown/update versionPattern, with the v of a tag.
TAG = re.compile(r"v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})(-pre\.[1-9][0-9]{0,8})?")
# core/crown/update MaxFileSize.
MAX_FILE_SIZE = 1 << 30
USAGE = (
    "usage: release_version_file.py write <stable|preview> <tag> <dist dir> <notes file>\n"
    "       release_version_file.py check <stable|preview> <tag> <dist dir>"
)


def fail(message):
    print(f"::error::{message}", file=sys.stderr)
    sys.exit(1)


def release_of(channel, tag):
    """The version, tag and channel of the version file; the channel must be the tag's."""
    match = TAG.fullmatch(tag)
    if not match:
        fail(f"{tag} is not a Crown release tag")
    want = "preview" if match.group(4) else "stable"
    if channel != want:
        fail(f"{tag} is a {want} release, not {channel}")
    return {"format": FORMAT, "version": tag[1:], "tag": tag, "channel": channel}


def files_of(dist):
    """The name, SHA-256 and size of every asset, in the order of ASSETS."""
    files = []
    for name in ASSETS:
        path = os.path.join(dist, name)
        if not os.path.isfile(path):
            fail(f"{path} is missing")
        digest = hashlib.sha256()
        size = 0
        with open(path, "rb") as f:
            for chunk in iter(lambda: f.read(1 << 20), b""):
                digest.update(chunk)
                size += len(chunk)
        if not 1 <= size <= MAX_FILE_SIZE:
            fail(f"{path} has {size} bytes: the updater takes 1 to {MAX_FILE_SIZE}")
        files.append({"name": name, "sha256": digest.hexdigest(), "size": size})
    return files


def write(channel, tag, dist, notes_path):
    version_file = release_of(channel, tag)
    with open(notes_path, encoding="utf-8") as f:
        version_file["notes"] = f.read()
    version_file["files"] = files_of(dist)
    with open(os.path.join(dist, VERSION_FILE), "w", encoding="utf-8", newline="\n") as f:
        json.dump(version_file, f, ensure_ascii=False, indent=2)
        f.write("\n")
    shown = {key: value for key, value in version_file.items() if key != "notes"}
    print(json.dumps(shown, ensure_ascii=False, indent=2))


def check(channel, tag, dist):
    path = os.path.join(dist, VERSION_FILE)
    try:
        with open(path, encoding="utf-8") as f:
            version_file = json.load(f)
    except (OSError, ValueError) as error:
        fail(f"{path}: {error}")
    if not isinstance(version_file, dict):
        fail(f"{path} is not a JSON object")
    want = release_of(channel, tag)
    want["files"] = files_of(dist)
    for key, value in want.items():
        if version_file.get(key) != value:
            fail(f"{path}: {key} is {version_file.get(key)!r}, the release has {value!r}")
    if not isinstance(version_file.get("notes"), str):
        fail(f"{path} has no notes")
    print(f"{path} agrees with {tag} ({channel}) and its assets")


def main(args):
    if len(args) == 5 and args[0] == "write":
        write(*args[1:])
    elif len(args) == 4 and args[0] == "check":
        check(*args[1:])
    else:
        print(USAGE, file=sys.stderr)
        sys.exit(2)


if __name__ == "__main__":
    main(sys.argv[1:])
