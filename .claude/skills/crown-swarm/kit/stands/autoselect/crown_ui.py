"""Crown's simple window through UIA, for the stand (runs INSIDE the test VM, in the user's session: vm-ui, or
measure.py itself). English UI (the VM's culture).

    python crown_ui.py setup        # a fresh Crown: add the stand's subscription, System proxy, Connect
    python crown_ui.py reconnect    # Disconnect, Connect
    python crown_ui.py connect | disconnect | dump

Crown must be running (C:\\crown\\Crown.exe). The subscription link is read from C:\\testvm\\stand\\links.txt.
"""
import re, sys, time

from pywinauto import Application, Desktop
from pywinauto.keyboard import send_keys

app = Application(backend="uia").connect(path="Crown.exe", timeout=60)


def window():
    deadline = time.time() + 30
    while time.time() < deadline:
        for w in Desktop(backend="uia").windows(process=app.process):
            if w.is_visible() and w.element_info.automation_id == "QApplication.CrownSimpleWindow":
                return w
        time.sleep(0.5)
    raise SystemExit("the simple window is not visible")


def find(name, cls=None, timeout=15):
    deadline = time.time() + timeout
    while time.time() < deadline:
        for w in Desktop(backend="uia").windows(process=app.process):
            if not w.is_visible():
                continue
            for e in w.descendants():
                i = e.element_info
                if i.name == name and (cls is None or i.class_name == cls) and e.is_visible():
                    return e
        time.sleep(0.5)
    return None


def click(name, cls=None, timeout=15, pause=1.5):
    e = find(name, cls, timeout)
    if e is None:
        raise SystemExit(f"not found: {name} {cls or ''}")
    e.click_input()
    time.sleep(pause)


def connected():
    return find("Disconnect", "Crown::Ui::ConnectButton", timeout=1) is not None


def connect():
    click("Home", "Crown::Ui::Pressable")
    if not connected():
        click("Connect", "Crown::Ui::ConnectButton")
    deadline = time.time() + 60
    while time.time() < deadline and not connected():
        time.sleep(1)
    if not connected():
        raise SystemExit("not connected after 60 s")
    time.sleep(10)


def disconnect():
    click("Home", "Crown::Ui::Pressable")
    if connected():
        click("Disconnect", "Crown::Ui::ConnectButton")
        time.sleep(4)


def setup():
    link = re.search(r"throne://addsub/\S+", open(r"C:\testvm\stand\links.txt", encoding="utf-8").read()).group(0)
    window().set_focus()
    click("Enter a link", "Crown::Ui::Card")
    edit = find("Link", timeout=15)
    edit.click_input()
    send_keys(link, with_spaces=True)
    time.sleep(1)
    click("Add", "Crown::Ui::TextButton", pause=8)
    click("Next", "Crown::Ui::TextButton")
    click("System proxy", "Crown::Ui::Pressable")
    click("Next", "Crown::Ui::TextButton")
    click("Done", "Crown::Ui::TextButton")
    connect()


def dump():
    for w in Desktop(backend="uia").windows(process=app.process):
        if w.is_visible():
            for e in w.descendants():
                i = e.element_info
                if i.name and e.is_visible():
                    print(i.control_type, repr(i.name), i.class_name)


action = sys.argv[1] if len(sys.argv) > 1 else "dump"
{"setup": setup, "connect": connect, "disconnect": disconnect, "dump": dump,
 "reconnect": lambda: (disconnect(), connect())}[action]()
print(action, "ok")
