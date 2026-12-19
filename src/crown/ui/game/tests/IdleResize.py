r"""Run with vm-ui after copying crown_runner_demo.exe to C:\testvm\demo."""

import subprocess
import time
from pathlib import Path

import win32api
import win32gui
from PIL import ImageChops, ImageGrab


def snapshot(window, width):
    win32gui.MoveWindow(window, 20, 20, width, 610, True)
    time.sleep(0.5)
    _, _, right, bottom = win32gui.GetClientRect(window)
    x, y = win32gui.ClientToScreen(window, (right // 2, bottom - 63))
    return ImageGrab.grab((x - 48, y - 22, x + 48, y + 22))


root = Path(r"C:\testvm\demo")
win32api.SetCursorPos((10, 10))
demo = subprocess.Popen([root / "crown_runner_demo.exe", "2026-07-12", "--reduced"], cwd=root)
try:
    time.sleep(2)
    handle = win32gui.FindWindow(None, "Crown Runner VM")
    assert handle and win32gui.GetForegroundWindow() == handle
    before = snapshot(handle, 420)
    snapshot(handle, 1180)
    after = snapshot(handle, 420)
    before.save("out/narrow.png")
    after.save("out/restored.png")
    assert not ImageChops.difference(before, after).getbbox(), "Play changed after restoring the narrow window"
finally:
    demo.terminate()
    demo.wait()
