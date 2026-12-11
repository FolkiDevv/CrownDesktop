#!/usr/bin/env python3
"""A local subscription for live tests of «Серверы» (#40) and the subscriptions (#43, #44). Standard library only.

    python test-subscription.py [--port 18080] [--ss-base 18400] [--singbox server.json] [--bind-interface Ethernet]
                                [--variant 1] [--server-host 192.168.1.5]

Serves http://127.0.0.1:<port>/sub: a base64 list of shadowsocks links (aes-128-gcm, a password new on each run) whose names
carry what Crown reads: flags, English and Russian country names, ISO codes, whitelist keywords, names of no country.
The working servers are <server-host>:<ss-base>+i; --singbox writes a sing-box config with an inbound for each, so their
pings succeed (`sing-box run -c server.json`; write it anew on each run: the password changes). The server host is
this machine's own IPv4 address, not 127.0.0.1: Crown hides loopback servers as a provider's placeholders (#44). The
dead ones point at TEST-NET-3 (203.0.113.0/24): no answer.

GET /variant/<n> switches the list (2: one server gone, one added, one renamed) to test a refresh; GET / prints the
links. Prints the link to add the subscription to Crown (throne://addsub/...) and one more link for «Мои серверы».

For the subscription card (#43) /sub sends what providers send: Subscription-Userinfo (34 of 120 GiB used, ending in
--expire-days days), Profile-Title, Profile-Web-Page-Url and Support-Url (pages of this server, /cabinet and /support),
Announce and profile-update-interval (--interval hours). Each request to /sub prints its User-Agent and HWID headers.

The subscription messages (#44): /sub/<mode> (or /sub with --mode) answers as a panel in that state, so each mode can be
added as a subscription of its own:
  normal        as above;
  expired       the end was two days ago;
  soon          the end is in two days;
  lowtraffic    115 of 120 GiB used;
  devicelimit   the servers and x-hwid-max-devices-reached: true (the old servers stay: amber);
  devicelimit-empty  no server, only x-hwid-limit: true (red);
  placeholders  only placeholders: 0.0.0.0:1 and 127.0.0.1:1 named «⛔ Подписка истекла», «Продлите в боте»;
  announce      the servers and a long announcement with links (http(s), t.me/, www., tg://);
  refused       no server, only an announcement.
Only normal, announce and refused (its own text) send an announcement. GET /announce/<n> switches its text (1 or 2) to test that ✕ lasts only
until the text changes.
"""

import argparse
import base64
import json
import secrets
import socket
import sys
import time
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

METHOD = "aes-128-gcm"
# New on each run: the servers listen on the network address, so no one else on the network knows it.
PASSWORD = secrets.token_urlsafe(16)
DEAD_HOST = "203.0.113.{}"

# (name, working). Working servers get consecutive ports from --ss-base, the dead ones TEST-NET addresses.
VARIANTS = {
    1: [
        ("🇩🇪 Germany 1", True),
        ("🇩🇪 Германия 2", True),
        ("DE-3 Frankfurt", True),
        ("🇳🇱 Amsterdam 1", True),
        ("Нидерланды 2", True),
        ("🇳🇱 Amsterdam 3", False),
        ("🇫🇮 Helsinki", True),
        ("🇺🇸 США New York", True),
        ("Japan Tokyo", False),
        ("RU LTE обход БС", True),
        ("🇷🇺 Москва Белые списки", True),
        ("Node A", True),
        ("Node B", False),
    ],
    2: [
        ("🇩🇪 Germany 1", True),
        ("DE-3 Frankfurt", True),
        ("🇳🇱 Amsterdam 1", True),
        ("Нидерланды 2", True),
        ("🇳🇱 Amsterdam 3", False),
        ("🇫🇮 Helsinki 2", True),
        ("🇺🇸 США New York", True),
        ("🇸🇪 Sweden Stockholm", True),
        ("Japan Tokyo", False),
        ("RU LTE обход БС", True),
        ("🇷🇺 Москва Белые списки", True),
        ("Node A", True),
        ("Node B", False),
    ],
}
OWN_SERVER = "My home server"
ANNOUNCES = {
    1: "Плановые работы 14 декабря с 02:00 до 04:00 по Москве. Возможны короткие перерывы.\n"
    "Статус серверов: https://status.example.com/crown (обновляется каждые 5 минут).\n"
    "Вопросы — в боте t.me/crown_test_bot или на сайте www.example.com.\n"
    "Telegram-канал: tg://resolve?domain=crown_test_news\n"
    "Приглашение: t.me/+AbCdEfGhIjKlMnOpQrStUvWxYz0123456789AbCdEfGh\n"
    "Спасибо, что вы с нами!",
    2: "Новые серверы в Швеции и Финляндии. Подробности: https://example.com/news",
}
MODES = ("normal", "expired", "soon", "lowtraffic", "devicelimit", "devicelimit-empty", "placeholders", "announce", "refused")
# What a panel sends instead of servers: addresses that go nowhere (Crown hides them and shows their names).
PLACEHOLDERS = [("0.0.0.0", 1, "⛔ Подписка истекла"), ("127.0.0.1", 1, "Продлите в боте @crown_test_bot")]
GIB = 1024 ** 3
# The request headers a subscription request is checked for.
IDENTITY_HEADERS = ("User-Agent", "x-hwid", "x-device-os", "x-ver-os", "x-device-model")


def b64_header(text):
    return "base64:" + base64.b64encode(text.encode()).decode()


def ss_link(host, port, name):
    user = base64.urlsafe_b64encode(f"{METHOD}:{PASSWORD}".encode()).decode().rstrip("=")
    return f"ss://{user}@{host}:{port}#{urllib.parse.quote(name)}"


# Every working server of any variant, in a fixed order: its port is ss_base + its place here, in every variant.
WORKING = list(dict.fromkeys(name for v in sorted(VARIANTS) for name, ok in VARIANTS[v] if ok))


def own_address():
    """This machine's IPv4 address on its default route; nothing is sent."""
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as probe:
        try:
            probe.connect(("203.0.113.1", 9))
            return probe.getsockname()[0]
        except OSError:
            sys.exit("no network address: pass --server-host")


def endpoints(variant, ss_base, host):
    """[(name, host, port)] of a variant."""
    out = []
    dead = 0
    for name, working in VARIANTS[variant]:
        if working:
            out.append((name, host, ss_base + WORKING.index(name)))
        else:
            dead += 1
            out.append((name, DEAD_HOST.format(dead), 8388))
    return out


def singbox_config(ss_base, count, host, bind_interface=None):
    direct = {"type": "direct", "tag": "direct"}
    if bind_interface:
        # Past a TUN of Crown on the same machine: otherwise its traffic would go back into the tunnel.
        direct["bind_interface"] = bind_interface
    return {
        "log": {"level": "warn"},
        "inbounds": [
            {
                "type": "shadowsocks",
                "tag": f"ss-{i}",
                "listen": host,
                "listen_port": ss_base + i,
                "method": METHOD,
                "password": PASSWORD,
            }
            for i in range(count)
        ],
        "outbounds": [direct],
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--port", type=int, default=18080)
    parser.add_argument("--ss-base", type=int, default=18400)
    parser.add_argument("--singbox", help="write a sing-box server config for the working servers here")
    parser.add_argument("--variant", type=int, default=1, choices=sorted(VARIANTS))
    parser.add_argument("--bind-interface", help="the network adapter the sing-box server goes out through (for TUN tests)")
    parser.add_argument("--interval", type=int, default=12, help="profile-update-interval in hours (0: none)")
    parser.add_argument("--expire-days", type=int, default=34, help="days until the subscription ends")
    parser.add_argument("--mode", default="normal", choices=MODES, help="what /sub answers (/sub/<mode> picks one per URL)")
    parser.add_argument("--server-host", help="the address of the working servers (default: this machine's IPv4 address)")
    args = parser.parse_args()
    server_host = args.server_host or own_address()

    state = {"variant": args.variant, "announce": 1}
    # The own server takes the port after the subscription's.
    own_port = args.ss_base + len(WORKING)
    if args.singbox:
        with open(args.singbox, "w", encoding="utf-8") as f:
            json.dump(singbox_config(args.ss_base, len(WORKING) + 1, server_host, args.bind_interface), f, indent=2)
        print(f"sing-box config: {args.singbox} (ports {args.ss_base}-{own_port})")

    def body(mode="normal"):
        if mode in ("devicelimit-empty", "refused"):
            return ""
        if mode == "placeholders":
            return "\n".join(ss_link(host, port, name) for host, port, name in PLACEHOLDERS)
        links = [ss_link(host, port, name) for name, host, port in endpoints(state["variant"], args.ss_base, server_host)]
        return "\n".join(links)

    base = f"http://127.0.0.1:{args.port}"

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            path = self.path.split("?")[0]
            if path == "/sub" or path.startswith("/sub/"):
                mode = path[len("/sub/"):] if path.startswith("/sub/") else args.mode
                if mode not in MODES:
                    self.send_error(404)
                    return
                identity = "; ".join(f"{name}: {self.headers.get(name, '-')}" for name in IDENTITY_HEADERS)
                print(f"[request] {mode}: {identity}")
                sys.stdout.flush()
                text = body(mode)
                data = base64.b64encode(text.encode()).decode().encode() if text else b""
                now = int(time.time())
                expire = now + args.expire_days * 86400
                if mode == "expired":
                    expire = now - 2 * 86400
                elif mode == "soon":
                    # Two calendar days ahead, whatever the hour.
                    expire = now + 2 * 86400 - 60
                used = 115 * GIB if mode == "lowtraffic" else 34 * GIB
                self.send_response(200)
                self.send_header("Content-Type", "text/plain; charset=utf-8")
                self.send_header("Subscription-Userinfo", f"upload={2 * GIB}; download={used - 2 * GIB}; total={120 * GIB}; expire={expire}")
                self.send_header("Profile-Title", b64_header("Crown " + mode))
                self.send_header("Profile-Web-Page-Url", f"{base}/cabinet")
                self.send_header("Support-Url", f"{base}/support")
                if mode in ("normal", "announce", "refused"):
                    self.send_header("Announce", b64_header(ANNOUNCES[state["announce"]] if mode != "refused" else
                                                            "Оплатите подписку в личном кабинете: https://example.com/pay"))
                if mode == "devicelimit":
                    self.send_header("x-hwid-max-devices-reached", "true")
                elif mode == "devicelimit-empty":
                    self.send_header("x-hwid-limit", "true")
                if args.interval > 0:
                    self.send_header("profile-update-interval", str(args.interval))
            elif path.startswith("/announce/"):
                try:
                    number = int(path.rsplit("/", 1)[1])
                    if number not in ANNOUNCES:
                        raise ValueError
                except ValueError:
                    self.send_error(404)
                    return
                state["announce"] = number
                data = f"announce {number}\n".encode()
                self.send_response(200)
            elif path in ("/cabinet", "/support"):
                print(f"[page] {path}")
                sys.stdout.flush()
                data = f"<!doctype html><meta charset=utf-8><title>{path[1:]}</title><h1>Crown test {path[1:]}</h1>".encode()
                self.send_response(200)
                self.send_header("Content-Type", "text/html; charset=utf-8")
            elif path.startswith("/variant/"):
                try:
                    variant = int(path.rsplit("/", 1)[1])
                    if variant not in VARIANTS:
                        raise ValueError
                except ValueError:
                    self.send_error(404)
                    return
                state["variant"] = variant
                data = f"variant {variant}\n".encode()
                self.send_response(200)
            elif path == "/":
                data = (body() + "\n").encode()
                self.send_response(200)
                self.send_header("Content-Type", "text/plain; charset=utf-8")
            else:
                self.send_error(404)
                return
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def log_message(self, fmt, *a):
            sys.stderr.write("%s %s\n" % (self.address_string(), fmt % a))

    url = f"http://127.0.0.1:{args.port}/sub"
    addsub = "throne://addsub/" + base64.b64encode(f"{url}#Crown test".encode()).decode()
    print(f"subscription: {url} (variant {state['variant']})")
    print(f"add to Crown: {addsub}")
    print(f"own server:   {ss_link(server_host, own_port, OWN_SERVER)}")
    for mode in MODES:
        mode_url = f"{url}/{mode}"
        print(f"  {mode + ':':19}{mode_url}  throne://addsub/" + base64.b64encode(f"{mode_url}#Crown {mode}".encode()).decode())
    sys.stdout.flush()
    ThreadingHTTPServer(("127.0.0.1", args.port), Handler).serve_forever()


if __name__ == "__main__":
    main()
