#!/usr/bin/env python3
"""A local subscription for live tests of «Серверы» (#40) and the subscriptions (#43, #44). Standard library only.

    python test-subscription.py [--port 18080] [--ss-base 18400] [--singbox server.json] [--bind-interface Ethernet]
                                [--variant 1]

Serves http://127.0.0.1:<port>/sub: a base64 list of shadowsocks links (aes-128-gcm, password crown-test) whose names
carry what Crown reads: flags, English and Russian country names, ISO codes, whitelist keywords, names of no country.
The working servers are 127.0.0.1:<ss-base>+i; --singbox writes a sing-box config with an inbound for each, so their
pings succeed (`sing-box run -c server.json`). The dead ones point at TEST-NET-3 (203.0.113.0/24): no answer.

GET /variant/<n> switches the list (2: one server gone, one added, one renamed) to test a refresh; GET / prints the
links. Prints the link to add the subscription to Crown (throne://addsub/...) and one more link for «Мои серверы».
"""

import argparse
import base64
import json
import sys
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

METHOD = "aes-128-gcm"
PASSWORD = "crown-test"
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


def ss_link(host, port, name):
    user = base64.urlsafe_b64encode(f"{METHOD}:{PASSWORD}".encode()).decode().rstrip("=")
    return f"ss://{user}@{host}:{port}#{urllib.parse.quote(name)}"


# Every working server of any variant, in a fixed order: its port is ss_base + its place here, in every variant.
WORKING = list(dict.fromkeys(name for v in sorted(VARIANTS) for name, ok in VARIANTS[v] if ok))


def endpoints(variant, ss_base):
    """[(name, host, port)] of a variant."""
    out = []
    dead = 0
    for name, working in VARIANTS[variant]:
        if working:
            out.append((name, "127.0.0.1", ss_base + WORKING.index(name)))
        else:
            dead += 1
            out.append((name, DEAD_HOST.format(dead), 8388))
    return out


def singbox_config(ss_base, count, bind_interface=None):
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
                "listen": "127.0.0.1",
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
    args = parser.parse_args()

    state = {"variant": args.variant}
    # The own server takes the port after the subscription's.
    own_port = args.ss_base + len(WORKING)
    if args.singbox:
        with open(args.singbox, "w", encoding="utf-8") as f:
            json.dump(singbox_config(args.ss_base, len(WORKING) + 1, args.bind_interface), f, indent=2)
        print(f"sing-box config: {args.singbox} (ports {args.ss_base}-{own_port})")

    def body():
        links = [ss_link(host, port, name) for name, host, port in endpoints(state["variant"], args.ss_base)]
        return "\n".join(links)

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            path = self.path.split("?")[0]
            if path == "/sub":
                data = base64.b64encode(body().encode()).decode().encode()
                self.send_response(200)
                self.send_header("Content-Type", "text/plain; charset=utf-8")
                self.send_header("Subscription-Userinfo", "upload=0; download=1073741824; total=10737418240; expire=0")
                self.send_header("Profile-Title", "base64:" + base64.b64encode("Crown test".encode()).decode())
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
    print(f"own server:   {ss_link('127.0.0.1', own_port, OWN_SERVER)}")
    sys.stdout.flush()
    ThreadingHTTPServer(("127.0.0.1", args.port), Handler).serve_forever()


if __name__ == "__main__":
    main()
