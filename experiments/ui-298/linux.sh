#!/usr/bin/env bash
# Run only on the disposable XFCE desktop, with the panel's session bus.
set -eu
export LC_ALL=C.UTF-8
gdbus call --session --dest org.a11y.Bus --object-path /org/a11y/bus --method org.freedesktop.DBus.Properties.Set org.a11y.Status IsEnabled '<true>'
gdbus call --session --dest org.a11y.Bus --object-path /org/a11y/bus --method org.freedesktop.DBus.Properties.Set org.a11y.Status ScreenReaderEnabled '<true>'
mkdir -p shots
for t in iced slint gpui; do
    export CROWN_LAB_LOG="$PWD/shots/$t.log"
    : > "$CROWN_LAB_LOG"
    CROWN_LAB_SCRIPT=25000:quit "./crown-$t" >"shots/$t.err" 2>&1 &
    pid=$!
    sleep 1.4
    wid=$(xdotool search --onlyvisible --name 'Crown' | tail -1)
    if [ -z "$wid" ]; then echo "no window $t"; continue; fi
    xdotool windowactivate --sync "$wid"
    click() { xdotool mousemove --window "$wid" "$1" "$2" sleep .14 click 1; sleep 0.3; }
    shot() { scrot -u -o "shots/$t-$1.png"; }
    shot home
    python3 -c 'import pyatspi as at
def visit(node, depth):
    if depth < 8:
        print("  "*depth, node.getRoleName(), node.name)
        for child in list(node)[:40]: visit(child, depth+1)
for app in at.Registry.getDesktop(0):
    if "crown" in app.name.lower(): visit(app,0)
' > "shots/$t.atspi" || true
    click 88 122
    xdotool mousemove --window "$wid" 500 315 click --repeat 6 5
    sleep .35
    shot list
    click 80 182
    xdotool type --delay 35 discard
    xdotool key Escape
    sleep .25
    shot cancelled
    xdotool key Escape
    sleep .2
    click 80 182
    shot add
    click 380 120
    xdotool type --delay 45 Helsinki
    xdotool key Return
    sleep .3
    shot saved
    xdotool key Escape Tab Return
    sleep .3
    shot tab
    xdotool key Escape alt+F4
    sleep .5
    service=org.kde.StatusNotifierItem-$pid-1
    menu() { gdbus call --session --dest "$service" --object-path /MenuBar --method com.canonical.dbusmenu."$@"; }
    if menu GetLayout -- 0 -1 "[]" >"shots/$t.menu"; then
        for id in 4 5 1; do
            menu Event "$id" clicked "<0>" 0 || true
            sleep .4
        done
        menu GetLayout -- 0 -1 "[]" > "shots/$t.changed" || true
        shot restored
        menu Event 6 clicked "<0>" 0 || true
    fi
    wait "$pid" || echo "exit $?"
    cat "$CROWN_LAB_LOG"
    grep -q "Home Servers .*chars=0" "$CROWN_LAB_LOG"
    grep -q "Confirm Home .*chars=8" "$CROWN_LAB_LOG"
done
