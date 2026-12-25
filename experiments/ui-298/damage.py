"""Count XDamage notifications on the test window. No capture of the underlying pixels."""
import os
import pwd
import sys
import subprocess as sp
import time
from pathlib import Path
from Xlib import display
from Xlib.ext import damage


def observe(d, seconds):
    end = time.monotonic() + seconds
    changes = 0
    while time.monotonic() < end:
        while d.pending_events():
            if d.next_event().type == d.extension_event.DamageNotify:
                changes += 1
        time.sleep(.005)
    return changes


def qt_idle():
    # Keep Qt in the disconnected state. Only the Rust probes have a simulated connection.
    import native
    native.OUT.mkdir(exist_ok=True)
    p, _ = native.start("qt", "qt-damage")
    d = display.Display()
    try:
        d.damage_query_version()
        time.sleep(1.3)
        titles = sp.check_output([
            "xdotool", "search", "--onlyvisible", "--pid", str(p.pid)
        ]).splitlines()
        windows = [d.create_resource_object("window", int(w)) for w in titles]
        candidates = [w for w in windows if w.get_geometry().width >= 300
                      and w.get_geometry().height >= 200]
        if len(candidates) != 1:
            raise RuntimeError("Expected one main window for the test PID")
        token = candidates[0].damage_create(damage.DamageReportRawRectangles)
        d.sync()
        observe(d, .3)
        print("qt idle", observe(d, 2))
        d.damage_destroy(token)
        d.sync()
    finally:
        native.stop(p)
        d.close()


if sys.argv[1:] == ["--farm"] and pwd.getpwuid(os.getuid()).pw_name == "farm":
    qt_idle()
elif sys.argv[1:]:
    sys.exit("Use --farm on a clean farm guest with the Qt control")


for name in ["iced", "slint", "gpui"]:
    d = display.Display()
    d.damage_query_version()
    log = Path(name + "-damage.log")
    log.write_text("")
    p = sp.Popen([f"./crown-{name}", "--no-tray", "--en"], env=dict(
        os.environ, CROWN_LAB_LOG=str(log.absolute()),
        CROWN_LAB_SCRIPT="4500:toggle,2000:quit"))
    try:
        time.sleep(1.3)
        titles = sp.check_output(["xdotool", "search", "--onlyvisible", "--name", "Crown"])
        if len(titles.splitlines()) != 1:
            raise RuntimeError("Run with a single Crown window")
        window = d.create_resource_object("window", int(titles.strip()))
        token = window.damage_create(damage.DamageReportRawRectangles)
        d.sync()
        observe(d, .3)
        idle = observe(d, 2)
        transition = observe(d, 2.5)
        d.damage_destroy(token)
        d.sync()
        print(name, "idle", idle, "transition", transition)
    finally:
        d.close()
        p.wait(timeout=10)
    if "Connected(1) Home Online" not in log.read_text():
        raise RuntimeError("Missing connection confirmation")
