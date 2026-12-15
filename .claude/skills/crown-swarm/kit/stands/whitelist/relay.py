"""Network side of the stand (runs INSIDE the test VM, started by start-stand.ps1 after stand.py wrote relay.json).

    python relay.py

For every server of relay.json it listens on the public port (TCP and UDP, all addresses) and relays to the
server's shadowsocks backend on 127.0.0.1. Each server has a mode:

- ok:   relays;
- hang: accepts TCP and stays silent: reads and drops what comes, answers nothing, closes nothing; UDP is dropped.
        Connections already open go silent the same way (a server that hangs, as blocked by whitelists does);
- down: the port is closed (connection refused); open connections are reset (the server process died);
- refuse: the port is closed (connection refused); open connections go on (a short refusal of new connections);
- noudp: TCP relays as ok, UDP is dropped (a server whose UDP is blocked; #207);
- blip: the next n new TCP connections are reset after their first bytes, then the mode is ok again (a short
        refusal: one failed connection attempt).

Apart from the modes, the path to servers can stall for some seconds (#219): a stall of the whole path or of the check
host, which every server's traffic goes through. Nothing passes meanwhile: the data of the open TCP connections waits
and goes on when the stall ends (TCP resends it), UDP is dropped. A TCP connection that opens during the stall is lost
(new=lost: it never gets an answer, as a request whose packets are resent too late) or waits like the others
(new=late). With on=<code> the stall is armed and starts when that server accepts its next probe (Crown's check): a
stall during a check of the selected server. It starts anyway after wait seconds (default 30).

It also serves each server's echo on 127.0.0.1 (TCP and UDP): a TCP line "<id> ..." gets "<code> <id>"; a UDP
datagram "<id>" gets "<code> <id>". The stand's sing-box routes port 7777 of any address there, per server.

Control, on 127.0.0.1:18099 (plain HTTP GET, JSON answers):
  /mode?srv=<S01,W02|ordinary|wl|all>&m=<ok|hang|down|refuse|blip|noudp>[&n=1]   set a mode
  /stall?srv=<S01,W02|ordinary|wl|all>&s=<seconds>[&on=<code>][&wait=30][&new=lost|late]
                                                                   stall the path for s seconds (s=0 ends one)
  /state                                                           modes, counters, open connections
  /events?since=<unix time>                                        events after a time (accept, close, mode, udp,
                                                                   stall: phase armed, start, end)

Every event also goes to relay.log (one JSON object a line). An accepted connection is classified by the size of
its first bytes: "client" when it is at least CLIENT_FIRST bytes (the measurement client opens with a 1000-byte
line; shadowsocks adds its header), "probe" when smaller (Crown's URL tests), "none" when nothing came within 5 s.
"""
import asyncio, collections, itertools, json, os, socket, struct, sys, time, urllib.parse

HERE = os.path.dirname(os.path.abspath(__file__))
CONTROL_PORT = 18099
# Public ports listen on every address, so they survive the adapter going down and up (scenario 8).
LISTEN = os.environ.get("RELAY_LISTEN", "0.0.0.0")
CLIENT_FIRST = 900
FIRST_WAIT = 5.0

cfg = json.load(open(os.path.join(HERE, "relay.json"), encoding="utf-8"))
log_file = open(os.path.join(HERE, "relay.log"), "a", encoding="utf-8", buffering=1)
events = collections.deque(maxlen=200000)
ids = itertools.count(1)


def emit(**ev):
    ev["t"] = round(time.time(), 3)
    events.append(ev)
    log_file.write(json.dumps(ev, ensure_ascii=False) + "\n")


def rst(writer):
    try:
        sock = writer.get_extra_info("socket")
        if sock is not None:
            sock.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack("HH", 1, 0))
    except OSError:
        pass
    writer.transport.abort()


class Conn:
    def __init__(self, srv, writer):
        self.id = next(ids)
        self.srv = srv
        self.writer = writer
        self.backend = None
        self.frozen = srv.mode == "hang"
        self.kind = "none"
        self.first = 0
        self.up = 0
        self.down = 0
        self.t0 = time.time()
        self.closed = False

    def close(self, by):
        if self.closed:
            return
        self.closed = True
        self.srv.conns.discard(self)
        emit(ev="close", srv=self.srv.code, cid=self.id, kind=self.kind, by=by, frozen=self.frozen,
             up=self.up, down=self.down, dur=round(time.time() - self.t0, 3))
        for w in (self.writer, self.backend):
            if w is not None:
                try:
                    w.close()
                except Exception:
                    pass


class Udp(asyncio.DatagramProtocol):
    """Public UDP port of one server: one backend socket per client address."""

    def __init__(self, srv):
        self.srv = srv
        self.flows = {}

    def connection_made(self, transport):
        self.transport = transport

    def datagram_received(self, data, addr):
        srv = self.srv
        if srv.mode in ("hang", "down", "noudp") or srv.stalled:
            srv.udp_drop += 1
            return
        srv.udp_in += 1
        flow = self.flows.get(addr)
        if flow is None:
            flow = self.flows[addr] = {"queue": [data], "transport": None}
            emit(ev="udp-flow", srv=srv.code, peer=f"{addr[0]}:{addr[1]}")
            asyncio.get_running_loop().create_task(self.open_flow(addr, flow))
        elif flow["transport"] is None:
            flow["queue"].append(data)
        else:
            flow["transport"].sendto(data)

    async def open_flow(self, addr, flow):
        outer = self

        class Back(asyncio.DatagramProtocol):
            def datagram_received(self, data, _):
                if outer.srv.mode in ("hang", "down", "noudp") or outer.srv.stalled:
                    outer.srv.udp_drop += 1
                    return
                outer.srv.udp_out += 1
                outer.transport.sendto(data, addr)

        transport, _ = await asyncio.get_running_loop().create_datagram_endpoint(
            Back, remote_addr=("127.0.0.1", self.srv.backend))
        flow["transport"] = transport
        for d in flow["queue"]:
            transport.sendto(d)
        flow["queue"] = []


class Server:
    def __init__(self, s):
        self.code, self.name, self.group = s["code"], s["name"], s["group"]
        self.port, self.backend, self.echo = s["port"], s["backend"], s["echo"]
        self.mode = "ok"
        self.blip_left = 0
        # A stall of the path (STALL): resume is set when it ends; lost: connections opened in it never answer.
        self.stalled = False
        self.stall_lost = True
        self.resume = None
        self.listener = None
        self.udp = None
        self.conns = set()
        self.accepts = collections.Counter()
        self.udp_in = self.udp_out = self.udp_drop = 0

    async def listen(self):
        if self.listener is None:
            self.listener = await asyncio.start_server(self.handle, LISTEN, self.port)

    async def unlisten(self):
        if self.listener is not None:
            self.listener.close()
            self.listener = None

    async def set_mode(self, mode, n=1):
        old = self.mode
        if mode == "blip":
            self.blip_left = max(1, n)
        self.mode = mode
        if mode in ("down", "refuse"):
            await self.unlisten()
        if mode == "down":
            for c in list(self.conns):
                rst(c.writer)
                c.close("relay")
        if mode not in ("down", "refuse"):
            await self.listen()
        if mode == "hang":
            for c in self.conns:
                c.frozen = True
        emit(ev="mode", srv=self.code, old=old, mode=mode, n=n if mode == "blip" else None)

    async def classify(self, conn, reader):
        try:
            first = await asyncio.wait_for(reader.read(65536), FIRST_WAIT)
        except (asyncio.TimeoutError, ConnectionError, OSError):
            first = b""
        conn.first = len(first)
        conn.kind = "client" if len(first) >= CLIENT_FIRST else ("probe" if first else "none")
        return first

    async def handle(self, reader, writer):
        conn = Conn(self, writer)
        self.conns.add(conn)
        mode = self.mode
        if mode == "blip" and self.blip_left > 0:
            self.blip_left -= 1
            if self.blip_left == 0:
                self.mode = "ok"
            await self.classify(conn, reader)
            self.accepts[conn.kind] += 1
            emit(ev="accept", srv=self.code, cid=conn.id, mode="blip", kind=conn.kind, first=conn.first)
            rst(writer)
            conn.close("relay")
            return
        first = await self.classify(conn, reader)
        self.accepts[conn.kind] += 1
        if conn.kind == "probe" and STALL.get("on") == self.code:
            start_stall()  # armed: this check of the server is sent into the stall
        stalled = self.stalled
        emit(ev="accept", srv=self.code, cid=conn.id, mode=mode, kind=conn.kind, first=conn.first,
             frozen=conn.frozen, stalled=stalled or None)
        conn.up += len(first)
        if conn.closed:  # reset by "down" while its first bytes were awaited
            return
        if stalled and self.stall_lost:
            conn.frozen = True  # its packets are resent too late: it never gets an answer
        elif stalled:
            await self.resume.wait()
        if conn.frozen or self.mode in ("hang", "down"):
            conn.frozen = True
            await self.drain(conn, reader)
            return
        try:
            breader, bwriter = await asyncio.open_connection("127.0.0.1", self.backend)
        except OSError:
            rst(writer)
            conn.close("relay")
            return
        conn.backend = bwriter
        if first:
            bwriter.write(first)
        await asyncio.gather(self.pipe(conn, reader, bwriter, True), self.pipe(conn, breader, writer, False))

    async def drain(self, conn, reader):
        try:
            while True:
                data = await reader.read(65536)
                if not data:
                    break
                conn.up += len(data)
        except (ConnectionError, OSError):
            pass
        conn.close("client")

    async def pipe(self, conn, reader, writer, upstream):
        by = "client" if upstream else "backend"
        try:
            while True:
                data = await reader.read(65536)
                if not data:
                    break
                if conn.frozen:
                    continue
                if conn.srv.stalled:
                    await conn.srv.resume.wait()  # the path stalls: the data goes on when it ends
                    if conn.frozen or conn.closed:
                        continue
                if upstream:
                    conn.up += len(data)
                else:
                    conn.down += len(data)
                writer.write(data)
                await writer.drain()
        except (ConnectionError, OSError, asyncio.CancelledError):
            pass
        if not upstream and conn.frozen and not conn.closed:
            # A hung server closes nothing towards Crown: drop only the backend, the client side keeps draining.
            writer_backend = conn.backend
            conn.backend = None
            if writer_backend is not None:
                writer_backend.close()
            return
        if not conn.closed and conn.srv.mode == "down":
            by = "relay"
        conn.close(by)

    def state(self):
        return {"name": self.name, "group": self.group, "mode": self.mode, "open": len(self.conns),
                "accepts": dict(self.accepts), "udp_in": self.udp_in, "udp_out": self.udp_out,
                "udp_drop": self.udp_drop, "stalled": self.stalled}


SERVERS = {s["code"]: Server(s) for s in cfg["servers"]}

# The stall armed or in force: its servers, seconds, new=lost, the server whose probe starts it (on), and the timers.
STALL = {}


def stall(chosen, secs, on=None, wait=30.0, lost=True):
    """Arms a stall of chosen for secs (on: at the next probe of that server, wait at most) or starts it now."""
    end_stall("replaced")
    if secs <= 0:
        return
    STALL.update(servers=chosen, secs=secs, lost=lost, on=on)
    if on:
        STALL["timer"] = asyncio.get_running_loop().call_later(wait, start_stall, "wait")
        emit(ev="stall", phase="armed", srv=",".join(s.code for s in chosen), s=secs, on=on, new="lost" if lost else "late")
    else:
        start_stall("now")


def start_stall(by="probe"):
    if not STALL or STALL.get("started"):
        return
    if STALL.get("timer"):
        STALL["timer"].cancel()
    STALL.update(started=True, on=None)
    for s in STALL["servers"]:
        s.stalled, s.stall_lost, s.resume = True, STALL["lost"], asyncio.Event()
    STALL["timer"] = asyncio.get_running_loop().call_later(STALL["secs"], end_stall, "time")
    emit(ev="stall", phase="start", srv=",".join(s.code for s in STALL["servers"]), s=STALL["secs"], by=by,
         new="lost" if STALL["lost"] else "late")


def end_stall(by):
    if not STALL:
        return
    if STALL.get("timer"):
        STALL["timer"].cancel()
    started, servers = STALL.get("started"), STALL["servers"]
    STALL.clear()
    for s in servers:
        if s.stalled:
            s.stalled = False
            s.resume.set()
    emit(ev="stall", phase="end" if started else "disarmed", srv=",".join(s.code for s in servers), by=by)


def pick(who):
    if who == "all":
        return list(SERVERS.values())
    if who in ("ordinary", "wl"):
        return [s for s in SERVERS.values() if s.group == who]
    return [SERVERS[c] for c in who.split(",") if c in SERVERS]


async def echo_tcp(code, reader, writer):
    try:
        while True:
            line = await reader.readline()
            if not line:
                break
            token = line.split(b" ", 1)[0].strip()
            writer.write(code.encode() + b" " + token + b"\n")
            await writer.drain()
    except (ConnectionError, OSError):
        pass
    writer.close()


class EchoUdp(asyncio.DatagramProtocol):
    def __init__(self, code):
        self.code = code.encode()

    def connection_made(self, transport):
        self.transport = transport

    def datagram_received(self, data, addr):
        self.transport.sendto(self.code + b" " + data[:64], addr)


async def control(reader, writer):
    try:
        head = await reader.readuntil(b"\r\n\r\n")
        target = head.split(b" ")[1].decode()
        url = urllib.parse.urlsplit(target)
        q = dict(urllib.parse.parse_qsl(url.query))
        if url.path == "/mode":
            chosen = pick(q.get("srv", ""))
            mode = q.get("m", "")
            if not chosen or mode not in ("ok", "hang", "down", "refuse", "blip", "noudp"):
                body, status = {"error": "srv or m"}, 400
            else:
                for s in chosen:
                    await s.set_mode(mode, int(q.get("n", "1")))
                body, status = {"ok": [s.code for s in chosen], "mode": mode}, 200
        elif url.path == "/stall":
            chosen = pick(q.get("srv", "all"))
            on = q.get("on") or None
            new = q.get("new", "lost")
            try:
                secs, wait = float(q.get("s", "")), float(q.get("wait", "30"))
            except ValueError:
                secs = wait = -1
            if not chosen or not (0 <= secs < 3600) or not (0 <= wait < 3600) or new not in ("lost", "late") \
                    or (on and on not in SERVERS):
                body, status = {"error": "srv, s, wait, new or on"}, 400
            else:
                stall(chosen, secs, on, wait, new == "lost")
                body, status = {"ok": [s.code for s in chosen], "s": secs, "on": on, "new": new}, 200
        elif url.path == "/state":
            body, status = {"t": time.time(), "servers": {c: s.state() for c, s in SERVERS.items()}}, 200
        elif url.path == "/events":
            since = float(q.get("since", "0"))
            body, status = [e for e in list(events) if e["t"] > since], 200
        else:
            body, status = {"error": "unknown path"}, 404
        data = json.dumps(body, ensure_ascii=False).encode()
        writer.write(b"HTTP/1.1 %d X\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close"
                     b"\r\n\r\n" % (status, len(data)) + data)
        await writer.drain()
    except Exception as e:  # a bad request must not stop the stand
        print("control:", e, file=sys.stderr)
    writer.close()


async def main():
    loop = asyncio.get_running_loop()
    for s in SERVERS.values():
        await s.listen()
        await loop.create_datagram_endpoint(lambda s=s: Udp(s), local_addr=(LISTEN, s.port))
        await asyncio.start_server(lambda r, w, c=s.code: echo_tcp(c, r, w), "127.0.0.1", s.echo)
        await loop.create_datagram_endpoint(lambda c=s.code: EchoUdp(c), local_addr=("127.0.0.1", s.echo))
    await asyncio.start_server(control, "127.0.0.1", CONTROL_PORT)
    emit(ev="start", servers=len(SERVERS))
    print(f"relay ready: {len(SERVERS)} servers, control 127.0.0.1:{CONTROL_PORT}", flush=True)
    await asyncio.Event().wait()


if __name__ == "__main__":
    asyncio.run(main())
