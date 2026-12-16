"""Measurements of «Авто» on the whitelist stand (runs INSIDE the test VM, in the user's session).

    python measure.py <s1..s8|all> [--runs 10] [--variant traffic|idle|both] [--label TEXT] [--out DIR]

Needs: the stand up (kit/stands/whitelist: start-stand.ps1, relay.py), Crown connected through «Авто» with the
stand's subscription, its proxy on --proxy (127.0.0.1:2080). The client goes through Crown's SOCKS5 port to
--target (port 7777 of any address): the stand's sing-box sends it to the echo of the server that carried it, so
every connection reports its server (S01.. ordinary, W01.. for whitelists). Faults are set through the relay's
control port; probes are counted from the relay's accepts; selection changes come from Crown's log (--switch-re).

Scenarios (issue #203):
  s1  the selected server hangs, a neighbour of the same tier works
  s2  all ordinary servers hang, the whitelist servers work (start the stand with -Ordinary 3 or 30)
  s3  nobody answers for --duration (600 s)
  s4  a long UDP stream (echo, 20 packets/s), its server dies
  s5  long TCP and UDP through a healthy server A; the selection moves to B; then B dies
  s6  one failed connection attempt to the selected server
  s7  idle for --duration (600 s)
  s8  the VM's network adapter goes down for 5 s and comes back
  s9  the server of a long UDP stream drops UDP (relay mode noudp), its TCP works (#207)
  s10 Connect on a network that already blocks the ordinary servers (#208; not in `all`): after a fresh start of
      Crown or a reconnect within one run (--s10 parts); warm or cold by the core's autotune line
  s11 the path to every server stalls for 5, 9 and 15 s (--stalls), starting with a check of the selected server;
      long TCP connections and a new one every 2 s on the selection (#219)
s1-s3 and s7 run with traffic and without (--variant). Results: <out>/<scenario>-<variant>.json after every run,
<out>/summary.md at the end of each scenario.
"""
import argparse, concurrent.futures, datetime, json, os, re, socket, statistics, struct, subprocess, sys, threading
import time, urllib.request

ap = argparse.ArgumentParser()
ap.add_argument("scenario")
ap.add_argument("--runs", type=int, default=10)
ap.add_argument("--variant", default="both", choices=["traffic", "idle", "both"])
ap.add_argument("--duration", type=int, default=600, help="s3 and s7, seconds")
ap.add_argument("--label", default="", help="build label: version, commit, auto-select type")
ap.add_argument("--out", default=r"C:\testvm\measure\out")
ap.add_argument("--proxy", default="127.0.0.1:2080")
ap.add_argument("--target", default="1.1.1.1:7777")
ap.add_argument("--relay", default="http://127.0.0.1:18099")
ap.add_argument("--crown-log", default=r"C:\crown\config\logs\throne.log")
ap.add_argument("--crown-exe", default=r"C:\crown\Crown.exe")
ap.add_argument("--stand", default=r"C:\testvm\stand", help="the stand folder (relay.json)")
ap.add_argument("--switch-re", default=r"auto-selector\[(?P<group>[^\]]+)\]: auto-selector: (?P<net>tcp|udp) "
                                       r"(?P<src>\S+) -> (?P<dst>\S+) \((?P<why>[^)]*)\)")
ap.add_argument("--group", default="proxy", help="tag of the measured auto-select group in the log")
ap.add_argument("--netdown-re", default=r"local network is down")
ap.add_argument("--close-re", default=r"auto-selector\[(?P<group>[^\]]+)\]: auto-selector: "
                                      r"closing the connections of (?P<srv>\S+)",
                help="Crown's log line of connections it closes on a server (crown-auto-selector)")
ap.add_argument("--stalls", default="5,9,15", help="s11: stall lengths in seconds, comma separated")
ap.add_argument("--stall-new", default="lost", choices=["lost", "late"],
                help="s11: what opens during the stall never answers (lost) or answers when it ends (late)")
ap.add_argument("--after", type=int, default=60, help="s11: seconds watched after the stall ends")
ap.add_argument("--settle", type=int, default=300, help="max seconds to get back onto an ordinary server")
ap.add_argument("--reconnect", default="stuck", choices=["stuck", "each", "never"],
                help="Disconnect/Connect Crown through crown_ui.py: when it stays off the ordinary servers for "
                     "--stuck-after s (counted per run), before every run, or never")
ap.add_argument("--stuck-after", type=int, default=120)
ap.add_argument("--s10", default="b-start,b-reconnect,a-start,a-reconnect",
                help="s10 parts: a = the ordinary servers hang, the network check sees an ordinary network; b = a whitelist "
                     "network (wl.ps1 on, the ordinary servers hang); start = Crown stopped after Disconnect and started "
                     "anew (as after a reboot), reconnect = Disconnect and Connect within one run")
ap.add_argument("--attempt-timeout", type=float, default=10.0, help="the client's wait for one new connection")
A = ap.parse_args()
# The VM console is not UTF-8: a «» in a line must not stop a run.
sys.stdout.reconfigure(encoding="utf-8", errors="replace")

PROXY = (A.proxy.split(":")[0], int(A.proxy.split(":")[1]))
TARGET = (A.target.split(":")[0], int(A.target.split(":")[1]))
SWITCH = re.compile(A.switch_re)
NETDOWN = re.compile(A.netdown_re)
CLOSE = re.compile(A.close_re)
os.makedirs(A.out, exist_ok=True)
PROGRESS = open(os.path.join(A.out, "progress.log"), "a", encoding="utf-8", buffering=1)


def say(*parts):
    line = f"{datetime.datetime.now():%H:%M:%S} " + " ".join(str(p) for p in parts)
    print(line, flush=True)
    PROGRESS.write(line + "\n")


# ---------------------------------------------------------------- stand control

# The stand is local: never through a system proxy (s10 restarts Crown, which may leave one set without its bypass).
DIRECT = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def relay(path):
    with DIRECT.open(A.relay + path, timeout=10) as r:
        return json.loads(r.read())


def mode(who, m, n=1):
    relay(f"/mode?srv={who}&m={m}&n={n}")


def accepts(t0, t1, kind=None, servers=None):
    out = 0
    for e in relay(f"/events?since={t0}"):
        if e["ev"] == "accept" and e["t"] <= t1 and (kind is None or e["kind"] == kind) \
                and (servers is None or e["srv"] in servers):
            out += 1
    return out


def codes(group):
    return [c for c, s in relay("/state")["servers"].items() if s["group"] == group]


# ---------------------------------------------------------------- Crown's log

LOG_TS = re.compile(r"^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d)\.(\d{3})")


class CrownLog:
    """Follows throne.log from now on; keeps selection changes and «network is down» lines."""

    def __init__(self):
        self.path = A.crown_log
        self.pos = os.path.getsize(self.path) if os.path.exists(self.path) else 0
        self.switches, self.netdown, self.closes, self.lines = [], [], [], []
        self.lock = threading.Lock()
        self.rest = b""
        threading.Thread(target=self.loop, daemon=True).start()

    def loop(self):
        while True:
            try:
                self.read()
            except OSError:
                pass
            time.sleep(0.2)

    def read(self):
        size = os.path.getsize(self.path)
        if size < self.pos:  # rotated or truncated by a restart
            self.pos, self.rest = 0, b""
        if size == self.pos:
            return
        with open(self.path, "rb") as f:
            f.seek(self.pos)
            data = f.read(size - self.pos)
        self.pos = size
        data = self.rest + data
        lines = data.split(b"\n")
        self.rest = lines.pop()
        for raw in lines:
            line = raw.decode("utf-8", "replace")
            m = LOG_TS.match(line)
            t = time.mktime(time.strptime(m.group(1), "%Y-%m-%d %H:%M:%S")) + int(m.group(2)) / 1000 if m else time.time()
            s = SWITCH.search(line)
            with self.lock:
                if s:
                    self.switches.append(dict(t=t, **s.groupdict()))
                if NETDOWN.search(line):
                    self.netdown.append(t)
                c = CLOSE.search(line)
                if c:
                    self.closes.append(dict(t=t, **c.groupdict()))
                if S10_LINE.search(line):
                    self.lines.append((t, line))

    def tcp_switches(self, t0, t1, group=A.group):
        with self.lock:
            return [s for s in self.switches if t0 <= s["t"] <= t1 and s.get("net", "tcp") == "tcp"
                    and (group is None or s.get("group", group) == group)]

    def netdowns(self, t0, t1):
        with self.lock:
            return len([t for t in self.netdown if t0 <= t <= t1])

    def closed_on(self, t0, t1, group=A.group):
        """The servers whose connections the group closed between t0 and t1, in order (a pool may be in both groups)."""
        with self.lock:
            return [c.get("srv", "?") for c in self.closes
                    if t0 <= c["t"] <= t1 and (group is None or c.get("group", group) == group)]


def autotune_lines():
    try:
        with open(A.crown_log, "rb") as f:
            text = f.read().decode("utf-8", "replace")
    except OSError:
        return []
    return [l.split("crown autotune:", 1)[1].strip() for l in text.splitlines() if "crown autotune:" in l][-4:]


# ---------------------------------------------------------------- client through Crown

def socks(timeout):
    s = socket.create_connection(PROXY, timeout=timeout)
    s.settimeout(timeout)
    s.sendall(b"\x05\x01\x00")
    if recvn(s, 2) != b"\x05\x00":
        raise OSError("socks auth")
    return s


def recvn(s, n):
    buf = b""
    while len(buf) < n:
        d = s.recv(n - len(buf))
        if not d:
            raise OSError("closed")
        buf += d
    return buf


def socks_reply(s):
    head = recvn(s, 4)
    if head[1] != 0:
        raise OSError(f"socks reply {head[1]}")
    alen = {1: 4, 4: 16}.get(head[3])
    addr = recvn(s, alen) if alen else recvn(s, recvn(s, 1)[0])
    port = struct.unpack(">H", recvn(s, 2))[0]
    return addr, port


def tcp_open(timeout):
    s = socks(timeout)
    s.sendall(b"\x05\x01\x00\x01" + socket.inet_aton(TARGET[0]) + struct.pack(">H", TARGET[1]))
    socks_reply(s)
    return s


def readline(s, deadline):
    buf = b""
    while not buf.endswith(b"\n"):
        left = deadline - time.time()
        if left <= 0:
            raise TimeoutError("no answer")
        s.settimeout(left)
        d = s.recv(256)
        if not d:
            raise OSError("closed")
        buf += d
    return buf.decode().strip()


SEQ = iter(range(1, 10 ** 9))


def hello(s, deadline):
    """The first line of a client connection: 1000 bytes, so the relay counts it as the client's, not a probe."""
    seq = next(SEQ)
    head = f"{seq} "
    s.sendall((head + "x" * (999 - len(head)) + "\n").encode())
    answer = readline(s, deadline)
    code, got = answer.split(" ", 1)
    if got != str(seq):
        raise OSError(f"echo mismatch {answer}")
    return code


def attempt(timeout=None):
    """One new TCP connection: (ok, server code, start, end, error)."""
    timeout = timeout or A.attempt_timeout
    t0 = time.time()
    try:
        s = tcp_open(timeout)
        try:
            code = hello(s, t0 + timeout)
        finally:
            s.close()
        return dict(ok=True, code=code, t0=t0, t1=time.time())
    except Exception as e:
        return dict(ok=False, code=None, t0=t0, t1=time.time(), err=type(e).__name__ + ": " + str(e)[:80])


def landing(tries=30, wait=2.0):
    for _ in range(tries):
        r = attempt(8)
        if r["ok"]:
            return r["code"]
        time.sleep(wait)
    return None


# What a run opened (connections, streams, load): closed after every run, also when the run fails.
OPEN = []


def close_all():
    while OPEN:
        try:
            OPEN.pop().close()
        except Exception:
            pass


def guarded(k, body):
    """One run: its result, or its error; everything it opened is closed and the stand is back to ok."""
    try:
        return body()
    except Exception as e:
        say("run", k + 1, "failed:", repr(e))
        return dict(run=k + 1, error=repr(e))
    finally:
        close_all()
        try:
            mode("all", "ok")
        except Exception:
            pass


class LongTcp(threading.Thread):
    """A long TCP connection with a line every 100 ms. Dropped = closed or reset by Crown.
    With answer=False it does not wait for the echo (a connection opened while nobody answers)."""

    def __init__(self, answer=True):
        super().__init__(daemon=True)
        self.code, self.dropped, self.why, self.last = None, None, None, None
        self.stop_flag = threading.Event()
        t0 = time.time()
        self.opened = t0
        self.s = tcp_open(10)
        OPEN.append(self)
        if answer:
            self.code = hello(self.s, t0 + 10)
        else:
            self.s.sendall(("0 " + "x" * 997 + "\n").encode())
        self.last = time.time()
        self.start()

    def run(self):
        n = 0
        self.s.settimeout(0.1)
        buf = b""
        while not self.stop_flag.is_set():
            n += 1
            try:
                self.s.sendall(f"{n}\n".encode())
            except OSError as e:
                self.dropped, self.why = time.time(), f"send: {e}"
                return
            try:
                d = self.s.recv(4096)
                if not d:
                    self.dropped, self.why = time.time(), "closed"
                    return
                buf += d
                if b"\n" in buf:
                    self.last = time.time()
                    buf = buf.rsplit(b"\n", 1)[1]
            except socket.timeout:
                pass
            except OSError as e:
                self.dropped, self.why = time.time(), f"recv: {e}"
                return
            time.sleep(0.1)

    def close(self):
        self.stop_flag.set()
        try:
            self.s.close()
        except OSError:
            pass


class UdpStream(threading.Thread):
    """SOCKS5 UDP to the echo, 20 packets a second; keeps (time, server code) of every answer."""

    def __init__(self, pps=20):
        super().__init__(daemon=True)
        self.ctl = socks(10)
        OPEN.append(self)
        self.ctl.sendall(b"\x05\x03\x00\x01\x00\x00\x00\x00\x00\x00")
        addr, port = socks_reply(self.ctl)
        host = socket.inet_ntoa(addr) if len(addr) == 4 else PROXY[0]
        if host == "0.0.0.0":
            host = PROXY[0]
        self.relay_addr = (host, port)
        self.u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        self.u.settimeout(0.05)
        self.pps = pps
        self.replies = []
        self.stop_flag = threading.Event()
        self.head = b"\x00\x00\x00\x01" + socket.inet_aton(TARGET[0]) + struct.pack(">H", TARGET[1])
        self.start()

    def run(self):
        n = 0
        nxt = time.time()
        while not self.stop_flag.is_set():
            now = time.time()
            if now >= nxt:
                n += 1
                try:
                    self.u.sendto(self.head + str(n).encode(), self.relay_addr)
                except OSError:
                    pass
                nxt += 1 / self.pps
            try:
                d, _ = self.u.recvfrom(2048)
                if len(d) > 10:
                    body = d[10:].decode("utf-8", "replace").split(" ")
                    self.replies.append((time.time(), body[0]))
            except (socket.timeout, OSError):
                pass

    def code_at(self, t):
        got = [c for (tt, c) in self.replies if tt <= t]
        return got[-1] if got else None

    def first_after(self, t, exclude=None):
        for tt, c in list(self.replies):
            if tt > t and c != exclude:
                return tt, c
        return None, None

    def close(self):
        self.stop_flag.set()
        for s in (self.u, self.ctl):
            try:
                s.close()
            except OSError:
                pass


class Traffic:
    """Background load: long TCP connections and a new connection every `every` seconds."""

    def __init__(self, longs=1, every=0.25):
        self.longs = [LongTcp() for _ in range(longs)]
        self.every = every
        self.results = []
        self.lock = threading.Lock()
        self.pool = concurrent.futures.ThreadPoolExecutor(64)
        self.stop_flag = threading.Event()
        OPEN.append(self)
        threading.Thread(target=self.loop, daemon=True).start()

    def loop(self):
        while not self.stop_flag.is_set():
            try:
                self.pool.submit(self.one)
            except RuntimeError:  # the pool was shut down by stop()
                return
            time.sleep(self.every)

    def one(self):
        r = attempt()
        with self.lock:
            self.results.append(r)

    def first_ok_after(self, t, good=lambda code: True):
        with self.lock:
            ok = [r for r in self.results if r["ok"] and r["t0"] >= t and good(r["code"])]
        return min(ok, key=lambda r: r["t1"]) if ok else None

    def stop(self):
        self.stop_flag.set()
        for l in self.longs:
            l.close()
        self.pool.shutdown(wait=False, cancel_futures=True)

    close = stop


# ---------------------------------------------------------------- helpers

LOG = None


RECONNECTED = []


def reconnect():
    try:
        r = subprocess.run([sys.executable, os.path.join(os.path.dirname(os.path.abspath(__file__)), "crown_ui.py"),
                            "reconnect"], capture_output=True, text=True, timeout=300)
        say("reconnect:", (r.stdout + r.stderr).strip()[-200:])
    except subprocess.TimeoutExpired:
        say("reconnect: crown_ui.py did not finish in 300 s")


def settle(prefix="S"):
    """All servers ok, then wait until a new connection lands on a server whose code starts with prefix.
    RECONNECTED[-1] tells whether Crown had to be reconnected for that (it stayed elsewhere: stuck)."""
    mode("all", "ok")
    stuck = False
    if A.reconnect == "each":
        reconnect()
    start = time.time()
    while time.time() < start + A.settle:
        r = attempt(8)
        if r["ok"] and r["code"].startswith(prefix):
            time.sleep(3)
            RECONNECTED.append(stuck)
            return r["code"]
        if A.reconnect == "stuck" and not stuck and time.time() > start + A.stuck_after:
            say("stuck: no ordinary server for", A.stuck_after, "s, last", r.get("code") or r.get("err"))
            stuck = True
            reconnect()
        time.sleep(3)
    raise RuntimeError(f"no ordinary server selected within {A.settle} s")


def wait_ok(good, t0, limit, every=0.25):
    """Idle variant helper: once the log shows a change, check with single connections."""
    deadline = t0 + limit
    while time.time() < deadline:
        r = attempt(min(10, max(1, deadline - time.time())))
        if r["ok"] and good(r["code"]):
            return r
        time.sleep(every)
    return None


def wait_switch(t0, limit):
    deadline = t0 + limit
    while time.time() < deadline:
        sw = LOG.tcp_switches(t0, time.time())
        if sw:
            return sw[0]
        time.sleep(0.2)
    return None


def stats(values):
    v = [x for x in values if x is not None]
    if not v:
        return "—"
    f = lambda x: f"{x:.2f}".rstrip("0").rstrip(".") if isinstance(x, float) else str(x)
    return f"{f(min(v))} / {f(statistics.median(v))} / {f(max(v))} (n={len(v)})"


META = {}


def meta():
    if META:
        return META
    ver = ""
    try:
        ver = subprocess.run(["powershell", "-NoProfile", "-Command",
                              f"(Get-Item '{A.crown_exe}').VersionInfo.ProductVersion"],
                             capture_output=True, text=True, timeout=30).stdout.strip()
    except Exception:
        pass
    conn = []
    try:
        import winreg
        k = winreg.OpenKey(winreg.HKEY_CURRENT_USER, r"Software\Microsoft\Windows\CurrentVersion\Internet Settings")
        if winreg.QueryValueEx(k, "ProxyEnable")[0] == 1:
            conn.append("system proxy " + str(winreg.QueryValueEx(k, "ProxyServer")[0]))
    except OSError:
        pass
    try:
        tun = subprocess.run(["powershell", "-NoProfile", "-Command",
                              "(Get-NetAdapter | ? { $_.InterfaceDescription -match 'wintun|sing-tun' -and "
                              "$_.Status -eq 'Up' }).Name"], capture_output=True, text=True, timeout=30).stdout.strip()
        if tun:
            conn.append("TUN " + tun)
    except Exception:
        pass
    st = relay("/state")["servers"]
    META.update(label=A.label, crown_version=ver, connection=", ".join(conn) or "none (SOCKS client only)",
                ordinary=len([s for s in st.values() if s["group"] == "ordinary"]),
                wl=len([s for s in st.values() if s["group"] == "wl"]), autotune=autotune_lines(),
                started=datetime.datetime.now().isoformat(timespec="seconds"))
    return META


def save(name, runs, summary):
    with open(os.path.join(A.out, f"{name}.json"), "w", encoding="utf-8") as f:
        json.dump({"meta": meta(), "runs": runs, "summary": summary}, f, ensure_ascii=False, indent=1)


def summarize(name, title, rows):
    m = meta()
    with open(os.path.join(A.out, "summary.md"), "a", encoding="utf-8") as f:
        f.write(f"\n### {name}: {title}\n\nbuild: {m['label']} ({m['crown_version']}); connection: {m['connection']};"
                f" ordinary servers: {m['ordinary']}, whitelist servers: {m['wl']}\n\n| metric | min / median / max |\n"
                f"|---|---|\n")
        for k, v in rows.items():
            f.write(f"| {k} | {v} |\n")
    say(name, "summary:", json.dumps(rows, ensure_ascii=False))
    return rows


def variants():
    return ["traffic", "idle"] if A.variant == "both" else [A.variant]


# ---------------------------------------------------------------- scenarios

def fault_runs(name, title, fault, good, window=60):
    """s1/s2: fault at t0; time to the first new TCP connection that works on a good server."""
    for var in variants():
        runs = []
        for k in range(A.runs):
            def body():
                sel = settle()
                who = fault(sel)
                tr = Traffic(longs=1, every=0.25) if var == "traffic" else None
                time.sleep(5)
                mode(who, "hang")
                t0 = time.time()  # the fault is in force from here: earlier attempts do not count
                bad = set(fault_codes(who))
                good_now = lambda c: good(c) and c not in bad
                ok = None
                if tr:
                    deadline = t0 + 120
                    while time.time() < deadline and not ok:
                        ok = tr.first_ok_after(t0, good_now)
                        time.sleep(0.2)
                else:
                    wait_switch(t0, 120)
                    time.sleep(1)
                    ok = wait_ok(good_now, t0, 180, every=1.0)
                ttfc = round(ok["t1"] - t0, 3) if ok else None
                t_ok = ok["t1"] if ok else time.time()
                # The window covers the way to a working server, however long, and some time after it.
                end = max(t0 + window, t_ok + 10)
                while time.time() < end:
                    time.sleep(0.5)
                sw = LOG.tcp_switches(t0, end)
                run = dict(run=k + 1, variant=var, selected=sel, fault=who, time_to_new_tcp_s=ttfc,
                           landed=ok["code"] if ok else None, window_s=round(end - t0, 1),
                           first_switch_s=round(sw[0]["t"] - t0, 3) if sw else None,
                           switches=len(sw), extra_switches=max(0, len(sw) - 1),
                           switch_path=[f"{s['src']}->{s['dst']} ({s['why']})" for s in sw],
                           other_group_switches=len(LOG.tcp_switches(t0, end, None)) - len(sw),
                           probes_until_ok=accepts(t0, t_ok, "probe"),
                           probes_to_faulty_until_ok=accepts(t0, t_ok, "probe", fault_codes(who)),
                           client_conns_to_faulty=accepts(t0, t_ok, "client", fault_codes(who)),
                           long_dropped=sum(1 for l in tr.longs if l.dropped) if tr else None,
                           netdown_lines=LOG.netdowns(t0, end),
                           reconnected_before=RECONNECTED[-1] if RECONNECTED else False)
                if tr:
                    with tr.lock:
                        after = [r for r in tr.results if t0 <= r["t0"] <= t_ok]
                        seen = [r["code"] for r in sorted(tr.results, key=lambda r: r["t0"])
                                if r["ok"] and t0 - 5 <= r["t0"] <= end]
                    run["failed_attempts_until_ok"] = len([r for r in after if not r["ok"]])
                    # What the connections saw, whatever the log says: server changes among working connections.
                    run["conn_server_changes"] = sum(1 for x, y in zip(seen, seen[1:]) if x != y)
                    run["conn_servers"] = sorted(set(seen))
                return run
            runs.append(guarded(k, body))
            say(name, var, json.dumps(runs[-1], ensure_ascii=False))
            save(f"{name}-{var}", runs, {})
        done = [r for r in runs if "error" not in r]
        rows = {"runs done": f"{len(done)} of {len(runs)}",
                "time to the first working new TCP connection, s": stats([r["time_to_new_tcp_s"] for r in done]),
                "first selection change after the fault, s": stats([r["first_switch_s"] for r in done]),
                "selection changes in the window": stats([r["switches"] for r in done]),
                "extra selection changes": stats([r["extra_switches"] for r in done]),
                "probes until a working connection (all servers)": stats([r["probes_until_ok"] for r in done]),
                "probes to the faulty servers until then": stats([r["probes_to_faulty_until_ok"] for r in done]),
                "client connections sent to the faulty servers": stats([r["client_conns_to_faulty"] for r in done]),
                "runs without a working connection in 120-180 s": str(sum(1 for r in done if r["time_to_new_tcp_s"] is None)),
                "runs that began after a reconnect (Crown stuck off the ordinary servers)":
                    str(sum(1 for r in done if r["reconnected_before"]))}
        if var == "traffic":
            rows["failed attempts until then (every 0.25 s)"] = stats([r.get("failed_attempts_until_ok") for r in done])
            rows["long TCP connection dropped (runs)"] = str(sum(1 for r in done if r["long_dropped"]))
            rows["server changes seen by the connections in the window"] = stats([r.get("conn_server_changes") for r in done])
        save(f"{name}-{var}", runs, summarize(f"{name}-{var}", title, rows))


def fault_codes(who):
    if who in ("ordinary", "wl"):
        return codes(who)
    if who == "all":
        return codes("ordinary") + codes("wl")
    return who.split(",")


def s1():
    fault_runs("s1", "the selected server hangs, a neighbour of the same tier works",
               fault=lambda sel: sel, good=lambda c: c.startswith("S"))


def s2():
    fault_runs("s2", f"all ordinary servers hang ({len(codes('ordinary'))}), whitelist servers work",
               fault=lambda sel: "ordinary", good=lambda c: c.startswith("W"))


def per_minute(name, title, fault):
    """s3/s7: one long run, metrics per minute."""
    for var in variants():
        stop = threading.Event()
        try:
            per_minute_variant(name, title, fault, var, stop)
        except Exception as e:
            say(name, var, "failed:", repr(e))
        finally:
            stop.set()
            close_all()
            try:
                mode("all", "ok")
            except Exception:
                pass


def per_minute_variant(name, title, fault, var, stop):
    settle()
    tr = Traffic(longs=2, every=2.0 if fault else 5.0) if var == "traffic" else None
    time.sleep(5)
    t0 = time.time()
    if fault:
        mode("all", "hang")
    holders, th = [], None
    if tr and fault:
        # Every 10 s one more connection that stays open: does Crown close them while nobody answers?
        def hold():
            while not stop.wait(10):
                try:
                    holders.append(LongTcp(answer=False))
                except Exception:
                    pass
        th = threading.Thread(target=hold, daemon=True)
        th.start()
    minutes = []
    try:
        for m in range(A.duration // 60):
            a, b = t0 + 60 * m, t0 + 60 * (m + 1)
            while time.time() < b:
                time.sleep(1)
            conns = (tr.longs if tr else []) + holders
            minutes.append(dict(minute=m + 1, probes=accepts(a, b, "probe"), client_conns=accepts(a, b, "client"),
                                switches=len(LOG.tcp_switches(a, b)), netdown_lines=LOG.netdowns(a, b),
                                open_conns=len([c for c in conns if c.opened < b]),
                                dropped=len([c for c in conns if c.dropped and a <= c.dropped < b])))
            say(name, var, json.dumps(minutes[-1]))
            save(f"{name}-{var}", minutes, {})
    finally:
        stop.set()
        if th:
            th.join(15)  # a holder still being opened lands in OPEN before close_all()
    dropped = [l for l in tr.longs if l.dropped] if tr else []
    rows = {"probes per minute": stats([m["probes"] for m in minutes]),
            "selection changes per minute": stats([m["switches"] for m in minutes]),
            "selection changes in total": str(sum(m["switches"] for m in minutes)),
            "«local network is down» lines in total": str(sum(m["netdown_lines"] for m in minutes))}
    if tr:
        rows["client connections per minute"] = stats([m["client_conns"] for m in minutes])
        rows["long TCP connections dropped by Crown"] = f"{len(dropped)} of {len(tr.longs)}"
        rows["connections closed by Crown per minute"] = stats([m["dropped"] for m in minutes])
        if fault:
            rows["connections closed by Crown in total / opened"] = (
                f"{sum(m['dropped'] for m in minutes)} / {len(holders) + len(tr.longs)}")
    save(f"{name}-{var}", minutes, summarize(f"{name}-{var}", title, rows))


def s3():
    per_minute("s3", f"nobody answers, {A.duration // 60} min", fault=True)


def s7():
    per_minute("s7", f"idle, {A.duration // 60} min", fault=False)


def s4():
    runs = []
    for k in range(A.runs):
        def body():
            settle()
            u = UdpStream()
            time.sleep(3)
            srv = u.code_at(time.time())
            if not srv:
                raise RuntimeError("no UDP answers before the fault")
            mode(srv, "hang")
            t0 = time.time()
            while time.time() < t0 + 90 and u.first_after(t0, srv)[0] is None:
                time.sleep(0.2)
            t1, code = u.first_after(t0, srv)
            last_before = max((tt for tt, _ in u.replies if tt <= t0), default=None)
            sw = LOG.tcp_switches(t0, time.time())
            return dict(run=k + 1, server=srv, gap_s=round(t1 - (last_before or t0), 3) if t1 else None,
                        recovered=t1 is not None, new_server=code, tcp_switches=len(sw),
                        reconnected_before=RECONNECTED[-1])
        runs.append(guarded(k, body))
        say("s4", json.dumps(runs[-1]))
        save("s4", runs, {})
    done = [r for r in runs if "error" not in r]
    rows = {"runs done": f"{len(done)} of {len(runs)}",
            "UDP gap, s (from the last answer before the fault)": stats([r["gap_s"] for r in done]),
            "runs without recovery in 90 s": str(sum(1 for r in done if not r["recovered"]))}
    save("s4", runs, summarize("s4", "a long UDP stream (20 packets/s), its server dies", rows))


def s5():
    runs = []
    for k in range(A.runs):
        run = dict(run=k + 1)

        def body():
            settle()
            mode("ordinary", "hang")
            ok = wait_ok(lambda c: c.startswith("W"), time.time(), 180, every=0.5)
            if not ok:
                raise RuntimeError("no whitelist server took the selection")
            a = ok["code"]
            longs = [LongTcp() for _ in range(2)]
            u = UdpStream()
            time.sleep(3)
            run.update(a=a, tcp_on_a=[l.code for l in longs], udp_on_a=u.code_at(time.time()))
            t_back = time.time()
            mode("ordinary", "ok")
            back = wait_ok(lambda c: c.startswith("S"), t_back, A.settle, every=1.0)
            if not back:
                raise RuntimeError("the selection did not come back to an ordinary server")
            b = back["code"]
            time.sleep(3)
            run.update(b=b, back_after_s=round(back["t1"] - t_back, 3),
                       tcp_dropped_on_move=sum(1 for l in longs if l.dropped),
                       udp_alive_after_move=u.first_after(back["t1"] + 1)[0] is not None)
            t_die = time.time()
            mode(b, "hang")
            time.sleep(60)
            last = max((tt for tt, _ in u.replies), default=0)
            run.update(tcp_dropped_after_b_died=sum(1 for l in longs if l.dropped and l.dropped >= t_die),
                       tcp_alive_at_end=sum(1 for l in longs if not l.dropped and time.time() - l.last < 3),
                       udp_alive_at_end=time.time() - last < 3,
                       switches_after_b_died=len(LOG.tcp_switches(t_die, time.time())))
            return run
        r = guarded(k, body)
        runs.append({**run, **r})  # a failed run keeps what it measured before the error
        say("s5", json.dumps(runs[-1], ensure_ascii=False))
        save("s5", runs, {})
    good = [r for r in runs if "error" not in r]
    rows = {"runs done": f"{len(good)} of {len(runs)}",
            "return to an ordinary server B, s": stats([r["back_after_s"] for r in good]),
            "TCP on A dropped when the selection moved to B (runs)": str(sum(1 for r in good if r["tcp_dropped_on_move"])),
            "TCP on A dropped after B died (runs)": str(sum(1 for r in good if r["tcp_dropped_after_b_died"])),
            "UDP on A alive at the end (runs)": str(sum(1 for r in good if r["udp_alive_at_end"])),
            "TCP on A alive at the end (connections)": stats([r["tcp_alive_at_end"] for r in good])}
    save("s5", runs, summarize("s5", "long TCP and UDP through a healthy A; selection moves to B; B dies", rows))


def s6():
    runs = []
    for k in range(A.runs):
        def body():
            sel = settle()
            longs = [LongTcp() for _ in range(3)]
            time.sleep(3)
            t0 = time.time()
            mode(sel, "refuse")
            # The port stays closed for this one attempt, at most 5 s: Windows retries a refused connect for about
            # 2 s, a shorter refusal is not seen at all.
            got = []
            th = threading.Thread(target=lambda: got.append(attempt(10)))
            th.start()
            th.join(5)
            mode(sel, "ok")
            th.join()
            r = got[0]
            time.sleep(15)
            sw = LOG.tcp_switches(t0, time.time())
            after = attempt(8)
            return dict(run=k + 1, selected=sel, longs_on=[l.code for l in longs], attempt_ok=r["ok"],
                        attempt_server=r["code"], attempt_s=round(r["t1"] - r["t0"], 3), switches=len(sw),
                        switch_path=[f"{s['src']}->{s['dst']} ({s['why']})" for s in sw],
                        next_conn_server=after["code"], longs_dropped=sum(1 for l in longs if l.dropped),
                        reconnected_before=RECONNECTED[-1])
        runs.append(guarded(k, body))
        say("s6", json.dumps(runs[-1], ensure_ascii=False))
        save("s6", runs, {})
    runs_all, runs = runs, [r for r in runs if "error" not in r]
    rows = {"runs done": f"{len(runs)} of {len(runs_all)}","selection changed (runs)": str(sum(1 for r in runs if r["switches"])),
            "selection changes": stats([r["switches"] for r in runs]),
            "long connections dropped of 3": stats([r["longs_dropped"] for r in runs]),
            "the refused attempt still worked (runs, through a retry)": str(sum(1 for r in runs if r["attempt_ok"])),
            "the refused attempt took, s": stats([r["attempt_s"] for r in runs]),
            "the next connection went to another server (runs)":
                str(sum(1 for r in runs if r["next_conn_server"] and r["next_conn_server"] != r["selected"])),
            "the next connection failed (runs)": str(sum(1 for r in runs if not r["next_conn_server"])),
            "runs that began after a reconnect": str(sum(1 for r in runs if r["reconnected_before"]))}
    save("s6", runs_all, summarize("s6", "one failed connection attempt to the selected server", rows))


def adapter(action):
    cmd = (f"$a = Get-NetAdapter -Physical | ? Name -eq '{ADAPTER}'; {action}-NetAdapter -Name $a.Name -Confirm:$false")
    subprocess.run(["powershell", "-NoProfile", "-Command", cmd], capture_output=True, text=True, timeout=60)


def ipv4():
    return subprocess.run(["powershell", "-NoProfile", "-Command",
                           f"(Get-NetIPAddress -InterfaceAlias '{ADAPTER}' -AddressFamily IPv4 "
                           "-ErrorAction SilentlyContinue | ? AddressState -eq 'Preferred').IPAddress"],
                          capture_output=True, text=True, timeout=30).stdout.strip()


ADAPTER = None


def s8():
    global ADAPTER
    ADAPTER = subprocess.run(["powershell", "-NoProfile", "-Command",
                              "(Get-NetAdapter -Physical | ? Status -eq 'Up' | Select -First 1).Name"],
                             capture_output=True, text=True, timeout=30).stdout.strip()
    host = json.load(open(os.path.join(A.stand, "relay.json"), encoding="utf-8"))["host"]
    runs = []
    for k in range(A.runs):
        def body():
            settle()
            t_down = time.time()
            adapter("Disable")
            try:
                time.sleep(5)
            finally:
                adapter("Enable")
            while time.time() < t_down + 120 and ipv4() != host:
                time.sleep(0.25)
            t_up = time.time()
            if ipv4() != host:
                raise RuntimeError(f"the adapter came back without {host}")
            ok = wait_ok(lambda c: True, t_up, 120, every=0.25)
            return dict(run=k + 1, reconnected_before=RECONNECTED[-1], ip_back_after_s=round(t_up - t_down, 3),
                        time_to_new_tcp_s=round(ok["t1"] - t_up, 3) if ok else None,
                        server=ok["code"] if ok else None, switches=len(LOG.tcp_switches(t_down, time.time())),
                        netdown_lines=LOG.netdowns(t_down, time.time()))
        runs.append(guarded(k, body))
        say("s8", json.dumps(runs[-1]))
        save("s8", runs, {})
        if "error" in runs[-1]:
            break
        time.sleep(20)
    rows = {"time from the address back to the first working new TCP connection, s":
                stats([r.get("time_to_new_tcp_s") for r in runs]),
            "adapter down 5 s, address back after, s": stats([r.get("ip_back_after_s") for r in runs]),
            "selection changes": stats([r.get("switches") for r in runs]),
            "«local network is down» lines": stats([r.get("netdown_lines") for r in runs])}
    save("s8", runs, summarize("s8", "the VM's network adapter down for 5 s and back", rows))


def s9():
    runs = []
    for k in range(A.runs):
        def body():
            settle()
            longs = [LongTcp() for _ in range(2)]
            u = UdpStream()
            time.sleep(3)
            srv = u.code_at(time.time())
            if not srv:
                raise RuntimeError("no UDP answers before the fault")
            mode(srv, "noudp")
            t0 = time.time()
            while time.time() < t0 + 60 and u.first_after(t0, srv)[0] is None:
                time.sleep(0.2)
            t1, code = u.first_after(t0, srv)
            last_before = max((tt for tt, _ in u.replies if tt <= t0), default=None)
            time.sleep(2)
            # New UDP flows after the move: none may go to the server without UDP.
            fresh = []
            for _ in range(3):
                v = UdpStream()
                time.sleep(2)
                fresh.append(v.code_at(time.time()))
                v.close()
            # New TCP connections still go through the selection.
            tcp_new = attempt(10)
            return dict(run=k + 1, server=srv, tcp_on=[l.code for l in longs],
                        gap_s=round(t1 - (last_before or t0), 3) if t1 else None, recovered=t1 is not None,
                        new_server=code, fresh_udp=fresh, fresh_on_broken=sum(1 for c in fresh if c in (srv, None)),
                        tcp_dropped=sum(1 for l in longs if l.dropped), tcp_new=tcp_new.get("code"),
                        tcp_switches=len(LOG.tcp_switches(t0, time.time())), reconnected_before=RECONNECTED[-1])
        runs.append(guarded(k, body))
        say("s9", json.dumps(runs[-1]))
        save("s9", runs, {})
    done = [r for r in runs if "error" not in r]
    rows = {"runs done": f"{len(done)} of {len(runs)}",
            "UDP gap, s (from the last answer before the fault)": stats([r["gap_s"] for r in done]),
            "runs without recovery in 60 s": str(sum(1 for r in done if not r["recovered"])),
            "new UDP flows on the server without UDP (or unanswered), of 3 per run": stats([r["fresh_on_broken"] for r in done]),
            "long TCP connections dropped (runs)": str(sum(1 for r in done if r["tcp_dropped"])),
            "TCP selection changes": stats([r["tcp_switches"] for r in done])}
    save("s9", runs, summarize("s9", "the server of a long UDP stream drops UDP, its TCP works", rows))


# ---------------------------------------------------------------- s10: Connect on a network that already blocks

S10_LINE = re.compile(r"crown auto: (core started|check #\d+|rules of|hint )|crown autotune: |tier \d+ goes first")
S10_CHECK = re.compile(r"crown auto: check #\d+ .*-> (normal|whitelist)\s*$")
S10_RULES = re.compile(r"crown auto: rules of \S+ (\S+) -> (\S+) ")
S10_TIER = re.compile(r"tier (\d+) goes first")
S10_WARM = re.compile(r'crown autotune: "' + re.escape(A.group) + r'".*?warm (\d+)')


def s10_lines(t0, t1=None):
    with LOG.lock:
        return [(t, l) for t, l in LOG.lines if t >= t0 and (t1 is None or t <= t1)]


def s10_first(t0, pattern, test=lambda m: True, t1=None):
    for t, l in s10_lines(t0, t1):
        m = pattern.search(l)
        if m and test(m):
            return t, m
    return None, None


def s10_wait(t0, pattern, limit, test=lambda m: True):
    while time.time() < t0 + limit:
        t, m = s10_first(t0, pattern, test)
        if t:
            return t, m
        time.sleep(0.5)
    return None, None


def s10_ps(command, timeout=60):
    # No pipes: wl.ps1 on starts block-loop.ps1, which would hold an inherited pipe open forever.
    subprocess.run(["powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", command],
                   stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=timeout)


def s10_wl(what):
    s10_ps(f"& '{os.path.join(A.stand, 'wl.ps1')}' {what}")


def s10_ui(action, wait=True):
    cmd = [sys.executable, os.path.join(os.path.dirname(os.path.abspath(__file__)), "crown_ui.py"), action]
    if not wait:
        return subprocess.Popen(cmd, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    r = subprocess.run(cmd, capture_output=True, text=True, timeout=300)
    return (r.stdout + r.stderr).strip()[-200:]


def s10_crown_pids():
    exes = [A.crown_exe, os.path.join(os.path.dirname(A.crown_exe), "ThroneCore.exe")]
    out = subprocess.run(["powershell", "-NoProfile", "-Command",
                          "Get-Process | ? { $_.Path -in @(" + ",".join(f"'{e}'" for e in exes) + ") } | % { $_.Id }"],
                         capture_output=True, text=True, timeout=60).stdout
    return [int(x) for x in out.split() if x.strip().isdigit()]


def s10_restart_crown():
    """Crown stopped (by the PIDs of its two exes, after Disconnect: as a reboot would) and started again."""
    pids = s10_crown_pids()
    if pids:
        s10_ps("Stop-Process -Force -Id " + ",".join(map(str, pids)))
    deadline = time.time() + 30
    while s10_crown_pids() and time.time() < deadline:
        time.sleep(1)
    if s10_crown_pids():
        raise RuntimeError("Crown did not stop")
    subprocess.Popen([A.crown_exe], cwd=os.path.dirname(A.crown_exe), stdin=subprocess.DEVNULL,
                     stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, creationflags=0x00000008 | 0x00000200)
    time.sleep(8)


def s10_prepare():
    """An ordinary network: rules back to normal, the selection on an ordinary server, 30 s of checks there."""
    s10_wl("off")
    mode("all", "ok")
    t = time.time()
    say("s10 prepare:", s10_ui("reconnect"))
    normal, _ = s10_wait(t, S10_CHECK, 120, lambda m: m.group(1) == "normal")
    sel = settle()
    time.sleep(30)  # the selector checks the servers of the ordinary network; the cache file keeps the selection
    return sel, normal is not None


def s10_fault(part):
    """The ordinary servers hang from the first second; b: the network check's blocked hosts are blocked too, with
    the addresses of block-loop.ps1's first DNS round in force (its second line in events.log), at most 20 s."""
    if part == "b":
        events = os.path.join(A.stand, "events.log")
        start = os.path.getsize(events)
        s10_wl("on")
        deadline = time.time() + 20
        while time.time() < deadline:
            with open(events, "rb") as f:
                f.seek(start)
                if f.read().count(b"addresses for") >= 2:
                    break
            time.sleep(0.5)
        time.sleep(1)
    mode("ordinary", "hang")


def s10_run(k, part, how):
    sel, normal = s10_prepare()
    # The network changes while Crown is disconnected: Connect comes on a network that already blocks.
    say("s10 disconnect:", s10_ui("disconnect"))
    if how == "start":
        s10_restart_crown()
    s10_fault(part)
    bad = set(codes("ordinary"))
    tr = Traffic(longs=0, every=0.25)
    t_click = time.time()
    ui = s10_ui("connect", wait=False)
    OPEN.append(type("P", (), {"close": lambda self: ui.poll() is None and ui.kill()})())
    try:
        t0, _ = s10_wait(t_click - 1, re.compile(r"crown auto: core started"), 90)
        core_after = round(t0 - t_click, 3) if t0 else None
        t0 = t0 or t_click
        ok = None
        while time.time() < t0 + 180 and not ok:
            ok = tr.first_ok_after(t0, lambda c: c not in bad)
            time.sleep(0.2)
        t_ok = ok["t1"] if ok else time.time()
        t_rules = None
        if part == "b":
            t_rules, _ = s10_wait(t0, S10_RULES, 300, lambda m: m.group(2) == "whitelist")
        end = min(t0 + 300, max(t0 + 60, t_ok + 10, (t_rules or 0) + 5))
        while time.time() < end:
            time.sleep(0.5)
        rel = lambda t: round(t - t0, 3) if t else None
        sw = LOG.tcp_switches(t0, end)
        check, cm = s10_first(t0, S10_CHECK, t1=end)
        check_wl, _ = s10_first(t0, S10_CHECK, lambda m: m.group(1) == "whitelist", end)
        rules_wl, _ = s10_first(t0, S10_RULES, lambda m: m.group(2) == "whitelist", end)
        tier_wl, _ = s10_first(t0, S10_TIER, lambda m: m.group(1) != "0", end)
        _, warm = s10_first(t_click - 1, S10_WARM, t1=end)
        with tr.lock:
            after = [r for r in tr.results if t0 <= r["t0"] <= t_ok]
        return dict(run=k + 1, part=part, how=how, selected_before=sel, normal_verdict_before=normal,
                    warm=int(warm.group(1)) if warm else None, core_started_after_click_s=core_after,
                    time_to_new_tcp_s=round(t_ok - t0, 3) if ok else None, landed=ok["code"] if ok else None,
                    first_switch_s=rel(sw[0]["t"]) if sw else None, switches=len(sw),
                    switch_path=[f"{s['src']}->{s['dst']} ({s['why']})" for s in sw],
                    other_group_switches=len(LOG.tcp_switches(t0, end, None)) - len(sw),
                    probes_until_ok=accepts(t0, t_ok, "probe"),
                    probes_to_ordinary_until_ok=accepts(t0, t_ok, "probe", bad),
                    client_conns_to_ordinary=accepts(t0, t_ok, "client", bad),
                    failed_attempts_until_ok=len([r for r in after if not r["ok"]]),
                    first_check_s=rel(check), first_check=cm.group(1) if cm else None,
                    check_whitelist_s=rel(check_wl), rules_whitelist_s=rel(rules_wl), tier_wl_first_s=rel(tier_wl),
                    netdown_lines=LOG.netdowns(t0, end), window_s=round(end - t0, 1))
    finally:
        tr.stop()
        if part == "b":
            s10_wl("off")
        mode("all", "ok")


def s10():
    parts = A.s10.split(",")
    runs = []
    for k in range(A.runs):
        for p in parts:  # interleaved: the parts share the same hour of the stand
            part, how = p.split("-")
            runs.append(guarded(k, lambda: s10_run(k, part, how)))
            runs[-1].setdefault("part", part)
            runs[-1].setdefault("how", how)
            say("s10", p, json.dumps(runs[-1], ensure_ascii=False))
            save("s10", runs, {})
    titles = {"a": "Connect while the ordinary servers already hang (the network check sees an ordinary network)",
              "b": "Connect on a whitelist network: the ordinary servers already hang, the check's blocked hosts too"}
    # A run counts as warm or cold by the results the core got at Start (`crown autotune: ... warm N`), not by how
    # it was started.
    for part in sorted({r["part"] for r in runs}):
        for kind in ("cold", "warm"):
            done = [r for r in runs if r["part"] == part and "error" not in r and ("warm" if r["warm"] else "cold") == kind]
            if not done:
                continue
            hows = {h: sum(1 for r in done if r["how"] == h) for h in ("start", "reconnect")}
            rows = {"runs": f"{len(done)} (start {hows['start']}, reconnect {hows['reconnect']}); failed runs of the "
                            f"part: {sum(1 for r in runs if r['part'] == part and 'error' in r)}",
                    "saved results at Start (crown autotune warm)": stats([r["warm"] for r in done]),
                    "time from the core start to the first working new TCP connection, s":
                        stats([r["time_to_new_tcp_s"] for r in done]),
                    "runs without a working connection in 180 s": str(sum(1 for r in done if r["time_to_new_tcp_s"] is None)),
                    "first selection change, s": stats([r["first_switch_s"] for r in done]),
                    "selection changes in the window": stats([r["switches"] for r in done]),
                    "selection changes of other groups (the whitelist copy)": stats([r["other_group_switches"] for r in done]),
                    "probes until a working connection (all servers)": stats([r["probes_until_ok"] for r in done]),
                    "probes to the ordinary servers until then": stats([r["probes_to_ordinary_until_ok"] for r in done]),
                    "client connections sent to the ordinary servers": stats([r["client_conns_to_ordinary"] for r in done]),
                    "failed attempts until then (every 0.25 s)": stats([r["failed_attempts_until_ok"] for r in done]),
                    "first network check, s": stats([r["first_check_s"] for r in done]),
                    "«local network is down» lines": stats([r["netdown_lines"] for r in done])}
            if part == "b":
                rows["check says whitelist, s"] = stats([r["check_whitelist_s"] for r in done])
                rows["rules of «Авто» -> whitelist (the client shows the whitelist regime), s"] = \
                    stats([r["rules_whitelist_s"] for r in done])
                rows["servers for whitelists go first (tier 1 goes first; the old type: the copy with the rules), s"] = \
                    stats([r["tier_wl_first_s"] if r["tier_wl_first_s"] is not None else r["rules_whitelist_s"]
                           for r in done])
                rows["runs without the whitelist rules in 300 s"] = str(sum(1 for r in done if r["rules_whitelist_s"] is None))
            summarize(f"s10-{part}-{kind}", f"{titles[part]}; {kind} start by the core's log", rows)


def stall_events(t0, phase):
    return [e for e in relay(f"/events?since={t0}") if e["ev"] == "stall" and e["phase"] == phase]


def s11():
    """The path to every server stalls for each of --stalls seconds, starting with a check of the selected server (#219):
    the relay holds what the open connections send, and what opens in the stall gets no answer (--stall-new)."""
    lengths = [float(x) for x in A.stalls.split(",") if x]
    runs = []
    for secs in lengths:
        for k in range(A.runs):
            run = dict(run=k + 1, stall_s=secs)

            def body():
                sel = settle()
                tr = Traffic(longs=2, every=2.0)  # two long connections on the selection, a new one every 2 s
                time.sleep(3)
                t_arm = time.time()
                relay(f"/stall?srv=all&s={secs:g}&on={sel}&wait=30&new={A.stall_new}")
                try:
                    started = []
                    while time.time() < t_arm + 40 and not started:
                        time.sleep(0.5)
                        started = stall_events(t_arm, "start")
                    if not started:
                        raise RuntimeError("the stall did not start")
                    t0 = started[0]["t"]
                    while time.time() < t0 + secs + A.after:
                        time.sleep(0.5)
                finally:
                    relay("/stall?srv=all&s=0")
                end = time.time()
                sw = LOG.tcp_switches(t0, end)
                closed = LOG.closed_on(t0, end)
                # the log names pools (pool-0-0), not stand codes (S01): the closes that matter are of the servers
                # the client group's TCP selection left
                left = {s["src"] for s in sw}
                run.update(selected=sel, longs_on=[l.code for l in tr.longs], started_by=started[0].get("by"),
                           long_dropped=sum(1 for l in tr.longs if l.dropped),
                           long_dropped_after_s=[round(l.dropped - t0, 1) for l in tr.longs if l.dropped],
                           long_alive_at_end=sum(1 for l in tr.longs if not l.dropped and end - l.last < 3),
                           closed_by_crown=closed, closed_left=[c for c in closed if c in left],
                           switches=len(sw), switch_path=[f"{s['src']}->{s['dst']} ({s['why']})" for s in sw],
                           first_switch_s=round(sw[0]["t"] - t0, 3) if sw else None,
                           probes_in_stall=accepts(t0, t0 + secs, "probe"),
                           new_conn_ok_after=bool(tr.first_ok_after(t0 + secs + 1)),
                           reconnected_before=RECONNECTED[-1] if RECONNECTED else False)
                return run
            r = guarded(k, body)
            runs.append({**run, **r})
            say("s11", json.dumps(runs[-1], ensure_ascii=False))
            save("s11", runs, {})
    rows = {}
    for secs in lengths:
        done = [r for r in runs if r["stall_s"] == secs and "error" not in r]
        p = f"stall {secs:g} s: "
        rows[p + "runs done (started by a probe of the selected server)"] = (
            f"{len(done)} of {len([r for r in runs if r['stall_s'] == secs])} "
            f"({sum(1 for r in done if r['started_by'] == 'probe')})")
        rows[p + "runs with a long TCP connection dropped by Crown"] = str(sum(1 for r in done if r["long_dropped"]))
        rows[p + "runs where Crown closed the connections of a server the selection left (log)"] = str(
            sum(1 for r in done if r["closed_left"]))
        rows[p + "long TCP connections alive at the end, of 2"] = stats([r["long_alive_at_end"] for r in done])
        rows[p + "selection changes"] = stats([r["switches"] for r in done])
        rows[p + "a new connection works after the stall (runs)"] = str(sum(1 for r in done if r["new_conn_ok_after"]))
    save("s11", runs, summarize("s11", f"the path to every server stalls ({A.stalls} s, new connections "
                                       f"{A.stall_new}) during a check of the selected server", rows))


SCENARIOS = {"s1": s1, "s2": s2, "s3": s3, "s4": s4, "s5": s5, "s6": s6, "s7": s7, "s8": s8, "s9": s9, "s10": s10,
             "s11": s11}


def main():
    global LOG
    LOG = CrownLog()
    names = [n for n in SCENARIOS if n != "s10"] if A.scenario == "all" else A.scenario.split(",")
    say("start", names, json.dumps(meta(), ensure_ascii=False))
    for n in names:
        try:
            SCENARIOS[n]()
        except Exception as e:
            say(n, "FAILED:", repr(e))
            try:
                mode("all", "ok")
            except Exception:
                pass
        open(os.path.join(A.out, f"done-{n}"), "w").close()
    open(os.path.join(A.out, "done"), "w").close()
    say("done")


if __name__ == "__main__":
    main()
