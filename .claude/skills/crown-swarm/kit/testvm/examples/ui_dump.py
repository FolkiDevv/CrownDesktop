"""Печатает дерево UIA видимых окон процесса и сохраняет скриншот экрана в C:\\testvm\\ui\\out\\dump.png.
    vm-ui examples/ui_dump.py [имя_exe=Crown.exe] [глубина=6]
"""
import sys
from pywinauto import Application, Desktop
from PIL import ImageGrab

exe = sys.argv[1] if len(sys.argv) > 1 else "Crown.exe"
depth = int(sys.argv[2]) if len(sys.argv) > 2 else 6


def dump(el, level):
    info = el.element_info
    print(f"{'  ' * level}{info.control_type} name={info.name!r} auto_id={info.automation_id!r} "
          f"class={info.class_name!r} rect={info.rectangle}")
    if level >= depth:
        return
    for child in el.children():
        dump(child, level + 1)


app = Application(backend="uia").connect(path=exe, timeout=20)
for w in Desktop(backend="uia").windows(process=app.process):
    print("=" * 80)
    if w.is_visible():
        dump(w, 0)
    else:
        print(f"(hidden) {w.window_text()!r}")
ImageGrab.grab().save(r"C:\testvm\ui\out\dump.png")
print("screenshot: C:\\testvm\\ui\\out\\dump.png")
