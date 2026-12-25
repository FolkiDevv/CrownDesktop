"""Exercise disappearing and missing tray hosts on a disposable Linux desktop."""
import os
from pathlib import Path
import pwd
import subprocess as sp
import sys
import time

OUT = Path("tray-test")
WATCHER = "org.kde.StatusNotifierWatcher"


def owner():
    get = sp.run([
        "gdbus", "call", "--session", "--timeout", "1",
        "--dest", "org.freedesktop.DBus", "--object-path", "/org/freedesktop/DBus",
        "--method", "org.freedesktop.DBus.GetNameOwner", WATCHER,
    ], capture_output=True, text=True)
    return get.stdout.strip() if get.returncode == 0 else ""


def wait(check, reason, timeout=5):
    end = time.monotonic() + timeout
    while not check():
        if time.monotonic() >= end:
            raise RuntimeError(reason)
        time.sleep(.05)


def trial(name, wayland, missing):
    key = "-".join((name, "wayland" if wayland else "x11", "absent" if missing else "restart"))
    print("START", key, flush=True)
    log = OUT / (key + ".log")
    err = OUT / (key + ".err")
    cmd = ["./crown-" + name, "--tray", "--en"]
    env = dict(os.environ, CROWN_LAB_LOG=str(log.absolute()),
               CROWN_LAB_SCRIPT="350:toggle,5000:hide,7000:quit")
    if wayland:
        env.pop("DISPLAY", None)
        env.update(WAYLAND_DISPLAY="wayland-lab", WAYLAND_DEBUG="client")
    else:
        env.pop("WAYLAND_DISPLAY", None)
    if missing:
        cmd = ["dbus-run-session", "--", *cmd]
    wait(owner, "No XFCE host before trial")
    before = owner()

    def logged(marker):
        return log.exists() and marker in log.read_text()

    def visible():
        if not logged("window-open"):
            return False
        if wayland:
            wire = err.read_text(errors="replace")
            return ("xdg_toplevel" in wire and "set_title(" in wire and "Crown" in wire
                    and ".attach(wl_buffer" in wire and ".commit()" in wire)
        return sp.run(["xdotool", "search", "--onlyvisible", "--name", "Crown"],
                      stdout=sp.DEVNULL, stderr=sp.DEVNULL).returncode == 0

    with err.open("w") as stderr:
        started = time.monotonic()
        p = sp.Popen(cmd, env=env, stdout=stderr, stderr=stderr, start_new_session=True)
    try:
        initial = "false" if missing else "true"
        wait(lambda: logged("Init Home Off hidden=" + initial), "Incorrect initial state")
        wait(lambda: logged("Connected(1) Home Online hidden=" + initial), "No simulated reply")
        if not missing:
            if logged("window-open"):
                raise RuntimeError("Unexpected visible start")
            sp.run(["xfce4-panel", "--restart"], check=True, timeout=4)
            wait(lambda: logged("TrayLost Home Online hidden=false"), "Did not recover from panel loss")

        wait(visible, "No visible X11 window or committed Wayland frame")
        time.sleep(.6)  # let the compositor apply the requested size before capturing it
        if not visible():
            raise RuntimeError("Window disappeared before capture")
        sp.run(["scrot", "-o", str(OUT / (key + ".png"))], check=True)
        if not wayland:
            windows = sp.check_output([
                "xdotool", "search", "--onlyvisible", "--name", "Crown"
            ]).splitlines()
            if len(windows) != 1:
                raise RuntimeError("Expected one visible Crown window")
            size = sp.check_output(["xdotool", "getwindowgeometry", "--shell", windows[0]], text=True)
            geometry = dict(line.split("=", 1) for line in size.splitlines())
            print("SIZE", key, geometry["WIDTH"], geometry["HEIGHT"])
            if int(geometry["WIDTH"]) < 630:
                raise RuntimeError("Recovered window is narrower than the small layout")
            sp.run(["xdotool", "windowactivate", "--sync", windows[0], "key", "alt+F4"],
                   check=True, timeout=2)
        # On Wayland the scheduled close action fires at 5350 ms. The emergency Quit
        # at 12350 ms must never be responsible for a passing test.
        if p.wait(timeout=6 if wayland else 2) != 0 or time.monotonic() - started > 10:
            raise RuntimeError("Window close failed")
    finally:
        if p.poll() is None:
            os.killpg(p.pid, 9)
            p.wait()
    if not missing:
        # Some XFCE sessions leave the panel stopped after repeated restarts.
        # Only restore it after the window check and exit, never as a recovery action for the UI.
        time.sleep(1)
        if not owner() and sp.run(["pgrep", "-x", "xfce4-panel"], stdout=sp.DEVNULL).returncode == 1:
            print("Restarting stopped panel", flush=True)
            sp.Popen(["xfce4-panel"], stdout=sp.DEVNULL, stderr=sp.DEVNULL,
                     stdin=sp.DEVNULL, start_new_session=True)
        wait(lambda: owner() not in ("", before), "Watcher did not change owner")
    print("PASS", key, flush=True)


if __name__ == "__main__":
    if (sys.argv[1:] != ["--farm"] or pwd.getpwuid(os.getuid()).pw_name != "farm"
            or os.environ.get("DISPLAY") != ":0" or sys.platform != "linux"):
        sys.exit("Run only on a fresh XFCE farm guest with --farm")
    OUT.mkdir()
    with (OUT / "weston.log").open("w") as output:
        compositor = sp.Popen(["weston", "--backend=x11", "--renderer=pixman",
                               "--socket=wayland-lab", "--width=1140", "--height=800"],
                              stdout=output, stderr=output)
    try:
        wait(lambda: (Path(os.environ["XDG_RUNTIME_DIR"]) / "wayland-lab").exists(),
             "Nested compositor failed")
        for wayland in (False, True):
            for missing in (True, False):
                for name in ("iced", "slint", "gpui"):
                    trial(name, wayland, missing)
    finally:
        compositor.terminate()
        compositor.wait(timeout=4)
