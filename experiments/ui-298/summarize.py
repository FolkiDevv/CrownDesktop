"""Read one visible-window benchmark log without starting any application."""
import json
import math
from pathlib import Path
from statistics import median
import sys

NAMES = {"iced": "Iced", "slint": "Slint", "gpui": "GPUI", "qt": "Crown Qt"}


def summarize(lines):
    win = any(line.startswith("OPEN ") for line in lines)
    trials = {name: [] for name in NAMES}
    endpoints = {}
    for line in lines:
        if line.startswith(("FAIL ", "EXIT ", "Traceback ")):
            raise ValueError("benchmark reported a failure")
        if win and line.startswith("OPEN "):
            _, name, index, ms, memory = line.split()
            trials[name].append((int(index), float(ms.replace(",", ".")), int(memory) / 1024))
        elif not win and line.partition(" ")[0] in NAMES:
            name, index, ms, record = line.split(" ", 3)
            trials[name].append((int(index), float(ms), json.loads(record)["rss"]))
        elif line.startswith(("START ", "END ") if win else ("start ", "end ")):
            phase, name, record = line.split(" ", 2)
            tag = (name, phase.lower())
            if tag in endpoints:
                raise ValueError("duplicate tray sample")
            endpoints[tag] = json.loads(record.partition(" delta ")[0])

    result = {}
    for name, entries in trials.items():
        first = 1 if win else 0
        if [i for i, _, _ in entries] != list(range(first, first + 10)):
            raise ValueError(f"{name} needs exactly ten ordered launches")
        times = [ms for _, ms, _ in entries]
        memory = [rss for _, _, rss in entries]
        before = endpoints.get((name, "start"))
        after = endpoints.get((name, "end"))
        if not before or not after:
            raise ValueError(f"missing tray sample for {name}")
        ids = "ids" if win else "pids"
        if not before[ids] or before[ids] != after[ids]:
            raise ValueError(f"{name} changed its process tree")
        if win and not (before["hidden"] and after["hidden"]):
            raise ValueError(f"{name} had a visible window during sampling")
        # native.py checks visibility before writing each sample. Its RSS is in KiB.
        hidden = [p["bytes"] / 1024 if win else p["tree"] for p in (before, after)]
        delta = after["cpu"] - before["cpu"]
        if not all(math.isfinite(x) and x > 0 for x in times + memory + hidden):
            raise ValueError(f"{name} has invalid time or memory readings")
        if not math.isfinite(delta) or delta < 0:
            raise ValueError(f"{name} has invalid CPU readings")
        result[name] = (median(times), max(times), median(memory) / 1024,
                        hidden[0] / 1024, hidden[1] / 1024, delta)
    return result


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit("summarize.py series.txt|comparison.txt")
    values = summarize(Path(sys.argv[1]).read_text(encoding="utf-8-sig").splitlines())
    print("| UI | median ms | max ms | window MiB | tray start MiB | tray end MiB | CPU s |")
    print("|---|---:|---:|---:|---:|---:|---:|")
    for key, (ms, worst, rss, start, end, cpu) in values.items():
        print(f"| {NAMES[key]} | {ms:.2f} | {worst:.1f} | {rss:.1f} | {start:.1f} | {end:.1f} | {cpu:.3f} |")
