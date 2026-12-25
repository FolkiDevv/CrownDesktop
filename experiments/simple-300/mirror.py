"""Make one disposable Qt stand read the very same SS server as Simple.

Run from the root of the Windows farm trial only, with the original subscription
server still alive. Do not copy the resulting directory out of the VM.
"""

import base64
from contextlib import closing
from http.client import HTTPConnection
from ipaddress import IPv4Address
import json
import os
from pathlib import Path
import shutil
import sqlite3
from urllib.parse import unquote, urlsplit


def selected(body, inbound):
    line = base64.b64decode(body, validate=True).decode().splitlines()[0]
    link = urlsplit(line)
    if link.scheme != "ss" or link.query or link.password or link.path:
        raise ValueError("unexpected test link")
    method, password = base64.urlsafe_b64decode(link.username + "==").decode().split(":", 1)
    if not (method == inbound["method"] == "aes-128-gcm" and password == inbound["password"]
            and link.port == inbound["listen_port"] == 18400
            and str(IPv4Address(link.hostname)) == inbound["listen"] and inbound["tag"] == "ss-0"):
        raise ValueError("different stand")
    return dict(type="shadowsocks", tag=unquote(link.fragment), server=link.hostname,
                server_port=link.port, method=method, password=password)


def mirror(source, destination, profile):
    # Both the database and settings come only from the qt-296 stand fixture.
    shutil.copytree(source, destination)
    with closing(sqlite3.connect(destination / "config" / "crown.db")) as db, db:
        cursor = db.execute(
            "UPDATE profiles SET name=?, outbound_json=? WHERE id=11 AND type='shadowsocks' AND name='North'",
            (profile["tag"], json.dumps(profile)))
        if cursor.rowcount != 1:
            raise ValueError("unexpected fixture")
        # In #296 this specific destination was intentionally sent direct.
        # For this test both clients have to reach it through the server.
        cursor = db.execute("UPDATE route_rules SET outbound_id=-1 WHERE route_profile_id=5 AND rule_order=2 "
                            "AND ip_cidr_json=? AND outbound_id=-2", (json.dumps(["127.0.0.1/32"]),))
        if cursor.rowcount != 1:
            raise ValueError("unexpected routing fixture")


def main():
    if os.name != "nt" or os.environ.get("USERNAME") != "farm":
        raise SystemExit("use the Windows farm VM")
    inbound = json.loads(Path("stand/server.json").read_text(encoding="utf-8-sig"))["inbounds"][0]
    with closing(HTTPConnection("127.0.0.1", 18080, timeout=5)) as client:
        client.request("GET", "/sub")
        response = client.getresponse()
        if response.status != 200:
            raise SystemExit("stand unavailable")
        profile = selected(response.read(65536), inbound)
    mirror(Path("lab/input/stand"), Path("mirror-qt"), profile)
    print("Qt profile 11 uses the first server from /sub, verified against ss-0")


if __name__ == "__main__":
    main()
