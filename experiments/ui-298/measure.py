"""Run beside the three binaries on a disposable Linux or macOS desktop."""
import os
import statistics
import subprocess as sp
import sys
import time
from pathlib import Path

FLOW = ("800:toggle,120:toggle,1000:toggle,1100:toggle,300:list,500:home,"
        "250:add,400:home,300:error,600:lost,500:restore,250:lang,250:theme,"
        "300:hide,400:server,200:mode,300:show,800:quit")
NAMES = sys.argv[2:] or ["iced", "slint", "gpui"]
OUT = Path("results")


def launch(name, tag, script, *args):
    log = OUT / f"{name}-{tag}.log"
    log.write_text("")
    with log.with_suffix(".err").open("w") as err:
        proc = sp.Popen([f"./crown-{name}", *args], env=dict(
            os.environ, CROWN_LAB_LOG=str(log.absolute()), CROWN_LAB_SCRIPT=script),
            stdout=err, stderr=err)
    return proc, log


def finish(proc, timeout=5):
    try:
        return proc.wait(timeout)
    except sp.TimeoutExpired:
        proc.kill()
        proc.wait()
        return "timeout"


def usage(p):
    # ps on macOS reports hundredths of a second. Use /proc ticks on Linux.
    if sys.platform == "darwin":
        data = sp.check_output(["ps", "-o", "rss=,time=", "-p", str(p.pid)], text=True)
        rss, cpu = data.split()
        minutes, seconds = cpu.split(":")
        return int(rss), 60 * int(minutes) + float(seconds)
    stat = Path(f"/proc/{p.pid}/stat").read_text().split(") ")[1].split()
    return (int(stat[21]) * os.sysconf("SC_PAGE_SIZE") // 1024,
            (int(stat[11]) + int(stat[12])) / os.sysconf("SC_CLK_TCK"))


def bench(name):
    ms, memory = [], []
    for trial in range(10):
        start = time.monotonic()
        p, log = launch(name, trial, "1000:quit")
        while "window-open" not in log.read_text():
            if p.poll() is not None or time.monotonic() - start > 8:
                raise RuntimeError(f"{name} trial {trial} open failed, exit {finish(p)}")
            time.sleep(.002)
        ms.append(round(1000 * (time.monotonic() - start), 1))
        time.sleep(.45)
        if p.poll() is not None:
            raise RuntimeError(f"{name} trial {trial} closed before memory sample")
        memory.append(usage(p)[0])
        if finish(p):
            raise RuntimeError(f"{name} trial {trial} exit failed")
    print(name, "ms", ms, "median", statistics.median(ms), "worst", max(ms),
          "RSS KiB", statistics.median(memory), "bytes", Path("crown-" + name).stat().st_size)


def idle():
    children = {name: launch(name, "idle", "313000:quit", "--tray") for name in NAMES}
    time.sleep(4)
    baseline = {}
    for name, (p, log) in children.items():
        if p.poll() is None and "hidden=true" in log.read_text() and "window-open" not in log.read_text():
            baseline[name] = usage(p)
        else:
            print(name, "not hidden", p.poll(), log.read_text())
            if p.poll() is None:
                p.terminate()
    if baseline:
        print("started", baseline)
        time.sleep(300)
    finished = set()
    for name, (rss, cpu) in baseline.items():
        p, _ = children[name]
        if p.poll() is None:
            end_rss, end_cpu = usage(p)
            finished.add(name)
            print(name, "RSS KiB", rss, end_rss, "CPU seconds", round(end_cpu - cpu, 3))
        else:
            print(name, "unexpected exit", p.returncode)
    exits = {name: finish(p, 14) for name, (p, _) in children.items()}
    print("exits", exits)
    if finished != set(children) or any(exits.values()):
        raise RuntimeError("One or more tray processes failed")


def check_flow(lines):
    expected = [
        "Init Home Off hidden=false", "window-open", "Toggle Home Pending",
        "Toggle Home Off", "Connected(1) Home Off", "Toggle Home Pending",
        "Connected(2) Home Online", "Toggle Home Off", "List Servers", "Home Home",
        "Add Add", "Home Home", "Error Home Error", "Lost Home Lost",
        "Restore Home Off", "Language Home Off", "Theme Home Off",
        "Hide Home Off hidden=true", "Next Home Off hidden=true server=1 mode=0",
        "Mode Home Off hidden=true server=1 mode=1",
        "Show Home Off hidden=false server=1 mode=1 en=true dark=true", "window-open",
    ]
    events = [line.partition(" ")[2] for line in lines.splitlines()]
    if len(events) != len(expected):
        return f"expected {len(expected)} events, saw {len(events)}"
    for event, start in zip(events, expected):
        if not event.startswith(start):
            return f"expected {start}, saw {event}"
    return None


def flow():
    failures = []
    children = {name: launch(name, "flow", FLOW, "--narrow") for name in NAMES}
    for name, (p, log) in children.items():
        result = finish(p, 16)
        reason = check_flow(log.read_text())
        print(name, result, reason or "all events matched")
        if result or reason:
            failures.append(name)
    if failures:
        raise RuntimeError(f"Failed flow checks for {failures}")


if __name__ == "__main__":
    if len(sys.argv) < 2 or not set(NAMES) <= {'iced', 'slint', 'gpui'} or len(NAMES) != len(set(NAMES)):
        sys.exit('measure.py bench|idle|flow [iced slint gpui]')
    OUT.mkdir(exist_ok=True)
    if sys.argv[1] == "bench":
        for candidate in NAMES:
            bench(candidate)
    elif sys.argv[1] == "idle":
        idle()
    elif sys.argv[1] == "flow":
        flow()
    else:
        sys.exit("measure.py bench|idle|flow [iced slint gpui]")
