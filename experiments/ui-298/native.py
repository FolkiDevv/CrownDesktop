"""Comparable on-screen window checks on disposable XFCE and macOS guests."""
import json
import os
from pathlib import Path
import pwd
import shutil
import signal
import statistics
import subprocess as sp
import sys
import time

MAC = sys.platform == "darwin"
ROOT = Path.cwd()
OUT = ROOT / "native"
QT = (ROOT.parent / "Crown.app/Contents/MacOS/Crown" if MAC else ROOT.parent / "Crown/Crown")
APPS = {"qt": QT, **{
    name: (ROOT / "target/release" if MAC else ROOT) / f"crown-{name}"
    for name in ("iced", "slint", "gpui")}}
# Both policies still allow the local IPC sockets between Qt and its child.
WRAPPER = (["/usr/bin/sandbox-exec", "-p",
            '(version 1)(allow default)(deny network-outbound (remote ip "*:*"))']
           if MAC else ["./offline"])


class Windows:
    def __init__(self):
        if MAC:
            self.pipe = sp.Popen(["./mac-window"], stdin=sp.PIPE, stdout=sp.PIPE, text=True)
        else:
            from Xlib import display
            self.display = display.Display()
            self.clients = self.display.intern_atom("_NET_CLIENT_LIST")
            self.pid = self.display.intern_atom("_NET_WM_PID")

    def visible(self, pid):
        if MAC:
            self.pipe.stdin.write(f"{pid}\n")
            self.pipe.stdin.flush()
            reply = self.pipe.stdout.readline().strip()
            if reply not in {"0", "1"}:
                raise RuntimeError("mac-window stopped")
            return reply == "1"
        from Xlib import X, error
        ids = self.display.screen().root.get_full_property(self.clients, X.AnyPropertyType)
        for wid in ids.value:
            try:
                w = self.display.create_resource_object("window", wid)
                owner = w.get_full_property(self.pid, X.AnyPropertyType)
                if owner is None or owner.value[0] != pid:
                    continue
                geo = w.get_geometry()
                if geo.width >= 300 and geo.height >= 200 and w.get_attributes().map_state == X.IsViewable:
                    return True
            except error.BadWindow:
                continue
        return False

    def close(self):
        if MAC:
            self.pipe.stdin.close()
            self.pipe.wait(5)
        else:
            self.display.close()


def start(name, tag, hidden=False):
    exe = APPS[name]
    args = [str(exe)]
    env = dict(os.environ)
    env.pop("CROWN_LAB_SCRIPT", None)
    if name == "qt":
        work = OUT / tag
        shutil.copytree(ROOT / "input/subscriptions", work)
        args.extend(["-appdata", str(work)])
        if hidden:
            args.append("-tray")
    else:
        env["CROWN_LAB_LOG"] = str(OUT / f"{tag}.trace")
        if hidden:
            args.append("--tray")
    with (OUT / f"{tag}.err").open("w") as err:
        before = time.monotonic()
        p = sp.Popen(WRAPPER + args, env=env, stdout=err, stderr=err, start_new_session=True)
    return p, before


def stop(p):
    # Only the process group created for this synthetic trial.
    try:
        os.killpg(p.pid, signal.SIGTERM)
        p.wait(timeout=4)
    except sp.TimeoutExpired:
        os.killpg(p.pid, signal.SIGKILL)
        p.wait(timeout=3)
    except ProcessLookupError:
        p.wait(timeout=3)


def cpu_time(value):
    seconds = 0.
    for field in value.split(":"):
        seconds = seconds * 60 + float(field)
    return seconds


def sample(pid):
    lines = sp.check_output(["ps", "-axo", "pid=,ppid=,rss=,time=,comm="], text=True)
    rows = {int(a): (int(b), int(c), cpu_time(d), e)
            for a, b, c, d, e in (line.split(None, 4) for line in lines.splitlines())}
    ids = {pid}
    while True:
        updated = ids | {i for i in rows if rows[i][0] in ids}
        if updated == ids:
            break
        ids = updated
    if MAC:
        elapsed = sum(rows[i][2] for i in ids)
    else:
        elapsed = 0.
        for i in ids:
            stat = Path(f"/proc/{i}/stat").read_text().rsplit(") ", 1)[1].split()
            elapsed += (int(stat[11]) + int(stat[12])) / os.sysconf("SC_CLK_TCK")
    return dict(pids=sorted(ids), rss=rows[pid][1],
                tree=sum(rows[i][1] for i in ids), cpu=round(elapsed, 3))


def bench(w, name):
    times, memory, tree = [], [], []
    for trial in range(10):
        p, before = start(name, f"{name}-{trial}")
        try:
            while not w.visible(p.pid):
                if p.poll() is not None or time.monotonic() - before > 25:
                    raise RuntimeError(f"No visible window for {name} #{trial}")
                time.sleep(.005)
            ms = round(1000 * (time.monotonic() - before), 1)
            time.sleep(.45)
            s = sample(p.pid)
            times.append(ms)
            memory.append(s["rss"])
            tree.append(s["tree"])
            print(name, trial, ms, json.dumps(s))
        finally:
            stop(p)
        time.sleep(.3)
    print("summary", name, json.dumps(dict(
        median=round(statistics.median(times), 2), worst=max(times),
        rss=statistics.median(memory), tree=statistics.median(tree), bytes=APPS[name].stat().st_size)))


def idle(w, names):
    children, initial = {}, {}
    try:
        for name in names:
            children[name] = start(name, f"{name}-tray", True)[0]
        time.sleep(6)
        for name, p in children.items():
            if p.poll() is not None or w.visible(p.pid):
                raise RuntimeError(f"{name} did not start hidden")
            if name != "qt" and "hidden=true" not in (OUT / f"{name}-tray.trace").read_text():
                raise RuntimeError(f"{name} missing tray acknowledgement")
            initial[name] = sample(p.pid)
            print("start", name, json.dumps(initial[name]))
        time.sleep(300)
        for name, p in children.items():
            end = sample(p.pid)
            if p.poll() is not None or w.visible(p.pid) or initial[name]["pids"] != end["pids"]:
                raise RuntimeError(f"{name} changed its process tree or showed its window")
            print("end", name, json.dumps(end), "delta", round(end["cpu"] - initial[name]["cpu"], 3))
    finally:
        for p in children.values():
            stop(p)


if __name__ == "__main__":
    if pwd.getpwuid(os.getuid()).pw_name != "farm" or sys.argv[1:] != ["--farm"]:
        sys.exit("Run only on a fresh desktop farm guest with --farm")
    OUT.mkdir()
    windows = Windows()
    try:
        for key in APPS:
            bench(windows, key)
        idle(windows, list(APPS))
    finally:
        windows.close()
