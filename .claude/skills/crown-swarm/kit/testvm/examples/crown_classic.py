"""Действия в классическом интерфейсе Crown через UIA (pywinauto). Запуск в VM: vm-ui crown_classic.py <действие> [...]
    open                      — из простого окна: Settings › Advanced mode › Classic interface › Open anyway
    import <ссылка>           — положить ссылку в буфер и вставить в список профилей (Ctrl+V)
    start                     — выбрать первый профиль и запустить (Enter)
    proxy on|off, tun on|off  — чекбоксы System proxy / Tun mode
    state                     — напечатать состояние чекбоксов, строку статуса и список профилей
После каждого действия — скриншот C:\\testvm\\ui\\out\\<действие>.png."""
import sys
import time

from PIL import ImageGrab
from pywinauto import Application, Desktop
from pywinauto.keyboard import send_keys
import win32clipboard

app = Application(backend="uia").connect(path="Crown.exe", timeout=120)


def top(auto_id, timeout=60):
    deadline = time.time() + timeout
    while time.time() < deadline:
        for w in Desktop(backend="uia").windows(process=app.process):
            if w.element_info.automation_id == auto_id and w.is_visible():
                return w
        time.sleep(0.5)
    raise SystemExit(f"window {auto_id} not visible")


def classic():
    return top("QApplication.MainWindow")


def checkbox(name):
    return classic().descendants(title=name, control_type="CheckBox")[0]


def toggled(cb):
    return cb.get_toggle_state() == 1


def set_checkbox(name, on, wait=60):
    cb = checkbox(name)
    if toggled(cb) != on:
        cb.click_input()
    deadline = time.time() + wait
    while time.time() < deadline:
        # модальные окна Crown (ошибки, подтверждения) — печатаем, чтобы было видно в выводе
        for w in Desktop(backend="uia").windows(process=app.process):
            if w.is_visible() and w.element_info.automation_id not in ("QApplication.MainWindow", "QApplication.CrownSimpleWindow"):
                print("DIALOG:", w.window_text(), "|", " / ".join(t.window_text() for t in w.descendants(control_type="Text")))
        if toggled(checkbox(name)) == on:
            return True
        time.sleep(1)
    return False


def state():
    w = classic()
    for name in ("Tun mode", "System proxy"):
        print(f"{name}: {'on' if toggled(checkbox(name)) else 'off'}")
    texts = [t.window_text() for t in w.descendants(control_type="Text")]
    print("status:", " | ".join(t for t in texts if t)[:600])
    for item in w.descendants(control_type="DataItem")[:12]:
        print("row:", item.window_text())


def shot(name):
    ImageGrab.grab().save(rf"C:\testvm\ui\out\{name}.png")


action = sys.argv[1]
if action == "open":
    top("QApplication.CrownSimpleWindow")
    s = app.window(auto_id="QApplication.CrownSimpleWindow")
    s.set_focus()
    s.child_window(title="Settings", class_name="Crown::Ui::Pressable").click_input()
    time.sleep(1)
    sw = s.child_window(title="Advanced mode", class_name="Crown::Ui::Switch")
    row = s.child_window(title="Classic interface", class_name="Crown::Ui::SettingsRow")
    if not (row.exists(timeout=1) and row.is_visible()):
        sw.click_input()
        row.wait("visible", timeout=10)
    s.child_window(title="Classic interface", class_name="Crown::Ui::SettingsRow").click_input()
    s.child_window(title="Open anyway", class_name="Crown::Ui::TextButton").click_input()
    classic()
elif action == "import":
    win32clipboard.OpenClipboard()
    win32clipboard.EmptyClipboard()
    win32clipboard.SetClipboardText(sys.argv[2], win32clipboard.CF_UNICODETEXT)
    win32clipboard.CloseClipboard()
    w = classic()
    w.set_focus()
    table = w.descendants(control_type="Table")[0]
    table.click_input(coords=(table.rectangle().width() // 2, table.rectangle().height() - 20))
    send_keys("^v")
    time.sleep(3)
elif action == "start":
    w = classic()
    w.set_focus()
    rows = w.descendants(control_type="DataItem")
    if not rows:
        raise SystemExit("no profiles")
    rows[0].click_input()
    send_keys("{ENTER}")
    time.sleep(5)
elif action in ("proxy", "tun"):
    name = "System proxy" if action == "proxy" else "Tun mode"
    ok = set_checkbox(name, sys.argv[2] == "on")
    print(f"{name} -> {sys.argv[2]}: {'ok' if ok else 'NOT CHANGED'}")
    time.sleep(3)
    if not ok:
        state()
        shot(f"{action}-{sys.argv[2]}-failed")
        raise SystemExit(1)
elif action != "state":
    raise SystemExit(f"unknown action {action}")
state()
shot("-".join(sys.argv[1:3]) if action in ("proxy", "tun") else action)
