"""Live playback on the Auto stand. Run with vm-ui in a clean English Crown VM.

Copy stands/autoselect to C:\\testvm\\measure, set up Crown with crown_ui.py, then
run vm-ui youtube.py steady, hang or pause. Steady watches for six minutes,
the two recovery checks for two minutes each.
The browser under test must be a regular Edge session. Read the visible player's
seek slider through Windows accessibility. A fresh remote-debugging session can
produce a YouTube player error even with Crown disconnected.
"""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time

from pywinauto import Desktop, mouse

if not Path(r"C:\testvm\stand\relay.json").is_file() or not Path(r"C:\crown\Crown.exe").is_file():
    raise SystemExit("Run in the Crown test VM with the whitelist stand")
if len(sys.argv) != 2 or sys.argv[1] not in ("steady", "hang", "pause"):
    raise SystemExit("Expected steady, hang or pause")
mode = sys.argv[1]
sys.path.insert(0, r"C:\testvm\measure")
sys.argv = ["measure.py", "youtube", "--out", r"C:\testvm\ui\out"]
import measure as stand

VIDEO = "https://www.youtube.com/watch?v=aqz-KE-bpKQ"
VIDEO_LENGTH = 634
SEEK_AT = 85
SEEK_TO = 270
EDGE = Path(os.environ["ProgramFiles(x86)"]) / "Microsoft/Edge/Application/msedge.exe"


def player(window):
    """Wait for this video and start it once, using the player's own controls."""
    desktop = Desktop(backend="uia")
    # The clean VM uses 1280x800. Edge exposes the slider after starting playback.
    time.sleep(7)
    window.set_focus()
    mouse.click(coords=(451, 393))
    deadline = time.monotonic() + 25
    while time.monotonic() < deadline:
        mouse.move(coords=(330 + 120 * (int(time.monotonic()) % 2), 350))
        desktop.from_point(53, 607)  # activate the accessibility tree
        time.sleep(1)
        control = desktop.from_point(52, 606)
        for _ in range(5):
            if control is None:
                break
            if control.window_text() == "YouTube Video Player":
                for bar in control.descendants(control_type="Slider"):
                    if bar.window_text() == "Seek slider" and bar.iface_range_value.CurrentMaximum == VIDEO_LENGTH:
                        if bar.iface_range_value.CurrentValue >= 3:
                            return bar
                break
            control = control.parent()
    raise RuntimeError("The test video did not start")


def sample(bar, step):
    rect = bar.rectangle()
    mouse.move(coords=(rect.left + 100 + 120 * (step % 2), rect.top - 65))
    return int(bar.iface_range_value.CurrentValue)


def run(window):
    trace = stand.CrownLog()
    bar = player(window)
    initial = sample(bar, 0)
    start = time.monotonic()
    samples = []
    duration = 360 if mode == "steady" else 120
    for step in range(duration + 1):
        time.sleep(max(0, start + step - time.monotonic()))
        pos = sample(bar, step)
        samples.append(pos)
        if step == 10:
            if pos - initial < 8:
                raise RuntimeError("Playback stalled before the test")
            before = stand.attempt()
            if not before["ok"]:
                raise RuntimeError("Cannot identify the selected server")
            fault = time.time()
            if mode == "hang":
                stand.mode(before["code"], "hang")
            elif mode == "pause":
                stand.relay("/stall?srv=all&s=5&new=late")
        if step % 10 == 0:
            print("elapsed", step, "playhead", pos, flush=True)
        if step == SEEK_AT:
            rect = bar.rectangle()
            # Seek outside the initial buffer while the failed server is still silent.
            mouse.move(coords=(rect.left + 100, rect.top - 65))
            time.sleep(0.3)
            mouse.click(coords=(rect.left + round(rect.width() * SEEK_TO / VIDEO_LENGTH), rect.mid_point().y))

    end = time.time()
    after = stand.attempt(3)
    switches = trace.tcp_switches(fault, end)
    summary = dict(mode=mode, start=before["code"], finish=after.get("code"),
                   switches=[round(s["t"] - fault, 3) for s in switches],
                   closed=trace.closed_on(fault, end), netdown=trace.netdowns(fault, end),
                   playhead=samples)
    print("summary", json.dumps(summary), flush=True)
    name = "youtube-{}-{}.json".format(mode, int(fault))
    (Path(stand.A.out) / name).write_text(json.dumps(summary, indent=2), encoding="utf-8")
    # Allow for rounding in the slider and a short delay while the new segment loads.
    resumed = SEEK_AT + 10
    if samples[SEEK_AT] - initial < SEEK_AT - 4:
        raise RuntimeError("Playback stalled before seeking")
    if abs(samples[resumed] - (SEEK_TO + 10)) > 6:
        raise RuntimeError("Playback did not resume at the requested position")
    if samples[-1] - samples[resumed] < duration - resumed - 3:
        raise RuntimeError("Playback stalled after seeking")
    if not after["ok"] or summary["netdown"]:
        raise RuntimeError("Lost connection")
    if mode == "hang":
        if before["code"] == after["code"] or len(switches) != 1:
            raise RuntimeError("Expected one failover")
    elif before["code"] != after["code"] or switches or summary["closed"]:
        raise RuntimeError("Unexpected switch or connection closure")


if __name__ == "__main__":
    stand.mode("all", "ok")
    profile = tempfile.mkdtemp(prefix="video-", dir=r"C:\testvm\ui")
    proc = subprocess.Popen([str(EDGE), "--no-first-run", "--no-default-browser-check",
                             "--start-maximized", "--user-data-dir=" + profile,
                             "--proxy-server=http://127.0.0.1:2080", VIDEO],
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    window = Desktop(backend="win32").window(process=proc.pid, class_name="Chrome_WidgetWin_1",
                                             title_re=".*Big Buck Bunny.*")
    try:
        window.wait("visible", timeout=30)
        run(window)
    finally:
        try:
            stand.mode("all", "ok")
        finally:
            if window.exists():
                window.close()
            elif proc.poll() is None:
                # A consent page or load error never gets the expected video title.
                proc.terminate()
                proc.wait(timeout=10)
