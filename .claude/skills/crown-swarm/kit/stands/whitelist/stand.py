"""Stand for the «Авто» whitelist live check (runs INSIDE the test VM).

    python stand.py            # writes ordinary.json and wl.json next to itself, serves the subscription

Subscription: http://127.0.0.1:18090/sub - base64 list of shadowsocks links on this VM's own IPv4 address
(Crown hides loopback servers). Ordinary servers: ports 18501-18503 (ordinary.json), servers for whitelists
(names carry БС / LTE): ports 18511-18512 (wl.json). Prints the throne://addsub link.
"""
import base64, json, os, secrets, socket, sys, urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

HERE = os.path.dirname(os.path.abspath(__file__))
METHOD = "aes-128-gcm"
PASSWORD = secrets.token_urlsafe(16)
ORDINARY = [("🇸🇪 Sweden 1", 18501), ("🇩🇪 Germany 1", 18502), ("🇳🇱 Amsterdam 1", 18503)]
WL = [("🇫🇮 Helsinki БС", 18511), ("🇷🇺 Москва LTE обход", 18512)]

def own_address():
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
        s.connect(("203.0.113.1", 9))
        return s.getsockname()[0]

HOST = sys.argv[1] if len(sys.argv) > 1 else own_address()
IFACE = sys.argv[2] if len(sys.argv) > 2 else "Ethernet"

def config(servers):
    return {"log": {"level": "info", "timestamp": True},
            "inbounds": [{"type": "shadowsocks", "tag": f"ss-{port}", "listen": HOST, "listen_port": port,
                          "method": METHOD, "password": PASSWORD} for _, port in servers],
            "outbounds": [{"type": "direct", "tag": "direct", "bind_interface": IFACE}]}

for name, servers in (("ordinary.json", ORDINARY), ("wl.json", WL)):
    with open(os.path.join(HERE, name), "w", encoding="utf-8") as f:
        json.dump(config(servers), f, indent=2)

user = base64.urlsafe_b64encode(f"{METHOD}:{PASSWORD}".encode()).decode().rstrip("=")
LINKS = "\n".join(f"ss://{user}@{HOST}:{port}#{urllib.parse.quote(name)}" for name, port in ORDINARY + WL)

class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path.split("?")[0] != "/sub":
            self.send_error(404); return
        data = base64.b64encode(LINKS.encode())
        self.send_response(200)
        self.send_header("Content-Type", "text/plain; charset=utf-8")
        self.send_header("Profile-Title", "base64:" + base64.b64encode("Crown WL test".encode()).decode())
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

url = "http://127.0.0.1:18090/sub"
with open(os.path.join(HERE, "links.txt"), "w", encoding="utf-8") as f:
    f.write(f"host {HOST}\nsubscription {url}\nadd to Crown: throne://addsub/"
            + base64.b64encode(f"{url}#Crown WL test".encode()).decode() + "\n" + LINKS + "\n")
print("stand ready: see links.txt", flush=True)
ThreadingHTTPServer(("127.0.0.1", 18090), Handler).serve_forever()
