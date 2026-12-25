"""Generate only synthetic Qt inputs. This module never executes Crown."""

import argparse
from contextlib import closing
import json
from pathlib import Path
import sqlite3
import struct

SCHEMA = Path(__file__).with_name("schema.sql").read_text(encoding="utf-8")
CASES = ("clean", "upgrade", "subscriptions", "dependencies", "repair", "stand")
DEVICE = {"inbound_socks_port": "12080", "remember_enable": "false"}
UI = {
    "connection_method": "proxy_only", "traffic_mode": "custom",
    "update_check_auto": False, "onboarding_method_done": True,
    "onboarding_routing_done": True, "tray_hint_shown": True,
    "future_ui": {"version": 42},
}


def populate(db, case):
    db.executescript(SCHEMA)
    if case != "upgrade":
        db.execute("ALTER TABLE profiles ADD COLUMN latency_at INTEGER NOT NULL DEFAULT 0")
    settings = {
        **DEVICE, "remember_id": "11", "current_group": "1", "current_route_id": "5",
        "direct_dns": "192.0.2.53", "remote_dns": "198.51.100.53",
        "sub_auto_update": "0", "vpn_mtu": "1280", "vpn_strict_route": "true",
        "future_setting": "keep me",
    }
    if case == "upgrade":
        settings.update(direct_dns_strategy="ipv4_only", ntp_interval="5 мин.")
    if case == "stand":
        settings.update(remember_enable="true", direct_dns="localhost")
    db.executemany("INSERT INTO settings VALUES (?,?)", settings.items())

    ss = dict(type="shadowsocks", tag="North", server="127.0.0.1", server_port=18388,
              method="aes-128-gcm", password="crown-test", future={"enabled": True})
    profiles = {11: (1, ss)}
    multi = case == "subscriptions"
    if multi or case == "dependencies":
        profiles[12] = (2 if multi else 1, dict(type="socks", tag="East",
                                                server="203.0.113.12", server_port=1081))
    if case == "dependencies":
        profiles[13] = (1, dict(type="chain", name="Both", list=[11, 12]))
        profiles[14] = (1, dict(type="chain", name="Missing", list=[11, 99]))

    for gid in ([1, 2] if multi else [1]):
        ids = [pid for pid, (group, _) in profiles.items() if group == gid]
        url = f"https://example.invalid/sub/{gid}" if multi else ""
        db.execute("""INSERT INTO groups
                      (id,name,url,skip_auto_update,profiles_json,route_id,created_at,updated_at)
                      VALUES (?,?,?,1,?,?,1,1)""",
                   (gid, f"Group {gid}", url, json.dumps(ids), 6 if multi and gid == 1 else -1))
        db.execute("INSERT INTO groups_order VALUES (?,?)", (gid, 2 - gid))
    for pid, (gid, outbound) in profiles.items():
        db.execute("""INSERT INTO profiles
                      (id,type,name,gid,outbound_json,created_at,updated_at)
                      VALUES (?,?,?,?,?,1,1)""",
                   (pid, outbound["type"], outbound.get("tag", outbound.get("name")), gid,
                    json.dumps(outbound)))

    db.execute("""INSERT INTO route_profiles (id,name,created_at,updated_at)
                  VALUES (5,'Global',1,1)""")
    # Ordered: the narrow block must win over the wider proxy rule.
    for order, (network, outbound) in enumerate([
            ("192.0.2.11/32", -3), ("192.0.2.0/24", -1), ("127.0.0.1/32", -2)]):
        db.execute("""INSERT INTO route_rules
                      (route_profile_id,rule_order,ip_cidr_json,outbound_id) VALUES (5,?,?,?)""",
                   (order, json.dumps([network]), outbound))
    if multi:
        db.execute("""INSERT INTO route_profiles
                      (id,name,default_outbound_id,created_at,updated_at)
                      VALUES (6,'Group override',-2,1,1)""")
    db.execute("""INSERT INTO entity_ids
                  (profile_last_id,group_last_id,route_profile_last_id) VALUES (?,?,?)""",
               (max(profiles), 2 if multi else 1, 6 if multi else 5))


def archive(version, database):
    # BackupArchive.cpp uses little-endian Qt_6_0 QDataStream: QString lengths
    # count bytes, and QMap<QString, QByteArray> is a count and key/value pairs.
    def uint(n):
        return struct.pack("<I", n)

    def blob(data):
        return uint(len(data)) + data

    def string(text):
        return blob(text.encode("utf-16-le"))

    meta = {"backup_version": version}
    files = {"database": database}
    if version == 2:
        meta["parts"] = dict(profiles=True, routes=True, settings=True,
                             otp=False, ipLists=False, icons=False)
        files["crown.json"] = json.dumps({
            k: v for k, v in UI.items() if k != "connection_method"
        }).encode()
    return (b"THRN" + uint(version) + string(json.dumps(meta)) + uint(len(files))
            + b"".join(string(k) + blob(v) for k, v in sorted(files.items())))


def generate(root):
    root.mkdir(parents=True, exist_ok=False)
    for case in CASES:
        config = root / case / "config"
        config.mkdir(parents=True)
        path = config / "crown.db"
        if case == "clean":
            # -dump-configs requires the file to exist even on first open.
            path.touch()
            continue
        with closing(sqlite3.connect(path)) as db, db:
            populate(db, case)
        (config / "crown.json").write_text(json.dumps(UI), encoding="utf-8")
        if case == "repair":
            change = dict(id="fixture", step="sites_vpn", kind="mtu_lowered", keep_if="",
                          setting="vpn_mtu", before="1500", after="1280", at_ms=1000)
            (config / "repair-journal.json").write_text(
                json.dumps(dict(version=1, changes=[change])), encoding="utf-8")
    database = root / "subscriptions/config/crown.db"
    (root / "v1.thrn").write_bytes(archive(1, database.read_bytes()))
    with closing(sqlite3.connect(":memory:")) as db:
        populate(db, "subscriptions")
        db.executemany("DELETE FROM settings WHERE key=?", [(key,) for key in DEVICE])
        db.commit()
        db.execute("VACUUM")
        v2 = archive(2, db.serialize())
    (root / "v2.thrn").write_bytes(v2)
    (root / "broken.thrn").write_bytes(v2[:-17])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("new_directory", type=Path)
    generate(parser.parse_args().new_directory)
