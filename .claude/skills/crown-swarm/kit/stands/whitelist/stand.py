"""Stand for live checks and measurements of «Авто» and whitelists (runs INSIDE the test VM).

    python stand.py [--host IP] [--iface NAME] [--ordinary N]

Writes next to itself:
- ordinary.json, wl.json: sing-box shadowsocks backends on 127.0.0.1 (one inbound per server);
- relay.json: the server table for relay.py, which listens on the public ports and can hang, stop or reset each
  server (see relay.py);
- links.txt: the subscription and its links.
Then serves the subscription: http://127.0.0.1:18090/sub, a base64 list of shadowsocks links on this VM's own IPv4
address (Crown hides loopback servers).

Servers: N ordinary (default 3, at most 99) on ports 18501.., two servers for whitelists (names carry БС / LTE) on
ports 18601-18602. Each server has its echo target: a connection through it to any address on port 7777 (TCP or UDP)
reaches the echo of that server, which answers with the server's code (S01.., W01..), so a client sees which server
carried it.
"""
import argparse, base64, json, os, secrets, socket, sys, urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

HERE = os.path.dirname(os.path.abspath(__file__))
METHOD = "aes-128-gcm"
PASSWORD = secrets.token_urlsafe(16)
ECHO_PORT = 7777
# The first three keep the names of the original stand: earlier reports refer to them.
COUNTRIES = [("🇸🇪", "Sweden"), ("🇩🇪", "Germany"), ("🇳🇱", "Amsterdam"), ("🇫🇷", "Paris"), ("🇬🇧", "London"),
             ("🇵🇱", "Warsaw"), ("🇨🇭", "Zurich"), ("🇦🇹", "Vienna"), ("🇨🇿", "Prague"), ("🇪🇸", "Madrid")]
WL = [("🇫🇮 Helsinki БС", 18601), ("🇷🇺 Москва LTE обход", 18602)]


def own_address():
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
        s.connect(("203.0.113.1", 9))
        return s.getsockname()[0]


def parse_args():
    p = argparse.ArgumentParser()
    p.add_argument("--host", default=None)
    p.add_argument("--iface", default="Ethernet")
    p.add_argument("--ordinary", type=int, default=3)
    # Old form: stand.py <host> <iface>
    p.add_argument("legacy", nargs="*")
    a = p.parse_args()
    if a.legacy:
        a.host = a.legacy[0]
        if len(a.legacy) > 1:
            a.iface = a.legacy[1]
    if not 1 <= a.ordinary <= 99:
        sys.exit("--ordinary must be 1..99")
    a.host = a.host or own_address()
    return a


def servers(ordinary):
    out = []
    for i in range(ordinary):
        flag, city = COUNTRIES[i % len(COUNTRIES)]
        out.append({"code": f"S{i + 1:02d}", "name": f"{flag} {city} {i // len(COUNTRIES) + 1}",
                    "group": "ordinary", "port": 18501 + i})
    for i, (name, port) in enumerate(WL):
        out.append({"code": f"W{i + 1:02d}", "name": name, "group": "wl", "port": port})
    for s in out:
        s["backend"] = s["port"] + 10000   # sing-box shadowsocks on 127.0.0.1
        s["echo"] = s["port"] + 1000       # echo on 127.0.0.1, served by relay.py
    return out


def backend_config(group, iface):
    # DoH bound to the adapter: under Crown's TUN, strict_route closes port 53 to every process but the core (#207 copy).
    return {"log": {"level": "info", "timestamp": True},
            "dns": {"servers": [{"type": "https", "tag": "phys", "server": "1.1.1.1", "bind_interface": iface}],
                    "final": "phys"},
            "inbounds": [{"type": "shadowsocks", "tag": f"ss-{s['code']}", "listen": "127.0.0.1",
                          "listen_port": s["backend"], "method": METHOD, "password": PASSWORD} for s in group],
            "outbounds": [{"type": "direct", "tag": "direct", "bind_interface": iface},
                          {"type": "direct", "tag": "echo"}],
            "route": {"rules": [{"inbound": [f"ss-{s['code']}"], "port": [ECHO_PORT], "action": "route",
                                 "outbound": "echo", "override_address": "127.0.0.1", "override_port": s["echo"]}
                                for s in group],
                      "final": "direct", "default_domain_resolver": "phys"}}


def main():
    a = parse_args()
    table = servers(a.ordinary)
    for name, group in (("ordinary.json", "ordinary"), ("wl.json", "wl")):
        with open(os.path.join(HERE, name), "w", encoding="utf-8") as f:
            json.dump(backend_config([s for s in table if s["group"] == group], a.iface), f, indent=2)
    with open(os.path.join(HERE, "relay.json"), "w", encoding="utf-8") as f:
        json.dump({"host": a.host, "echo_port": ECHO_PORT, "servers": table}, f, indent=2)

    user = base64.urlsafe_b64encode(f"{METHOD}:{PASSWORD}".encode()).decode().rstrip("=")
    links = "\n".join(f"ss://{user}@{a.host}:{s['port']}#{urllib.parse.quote(s['name'])}" for s in table)

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            if self.path.split("?")[0] != "/sub":
                self.send_error(404)
                return
            data = base64.b64encode(links.encode())
            self.send_response(200)
            self.send_header("Content-Type", "text/plain; charset=utf-8")
            self.send_header("Profile-Title", "base64:" + base64.b64encode("Crown WL test".encode()).decode())
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def log_message(self, *args):
            pass

    url = "http://127.0.0.1:18090/sub"
    with open(os.path.join(HERE, "links.txt"), "w", encoding="utf-8") as f:
        f.write(f"host {a.host}\nordinary {a.ordinary}\nsubscription {url}\nadd to Crown: throne://addsub/"
                + base64.b64encode(f"{url}#Crown WL test".encode()).decode() + "\n" + links + "\n")
    print("stand ready: see links.txt", flush=True)
    ThreadingHTTPServer(("127.0.0.1", 18090), Handler).serve_forever()


if __name__ == "__main__":
    main()
