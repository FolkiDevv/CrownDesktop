#!/usr/bin/env bash
# X11, Orca and ibus-daemon --xim running. Only simulated text in this session.
set -eu
export LC_ALL=C.UTF-8 XMODIFIERS=@im=ibus GTK_IM_MODULE=ibus
mkdir -p access
if [ "$#" -eq 0 ]; then set -- iced slint gpui; fi
for t in "$@"; do
    case "$t" in iced|slint|gpui) ;; *) exit 2 ;; esac
    ibus engine libpinyin || ibus engine | grep -q libpinyin
    export CROWN_LAB_LOG="$PWD/access/$t.log"
    : > "$CROWN_LAB_LOG"
    CROWN_LAB_SCRIPT=14000:quit "./crown-$t" --en --no-tray > "access/$t.err" 2>&1 &
    pid=$!
    sleep 1.5
    wid=$(xdotool search --onlyvisible --name 'Crown' | tail -1)
    click() { xdotool mousemove --window "$wid" "$1" "$2" sleep .14 click 1; sleep .4; }
    xdotool windowactivate --sync "$wid"
    xdotool key --delay 300 Tab Tab Tab Escape
    click 875 46
    sleep 1.2
    click 875 46
    click 80 182
    click 372 122
    ibus engine libpinyin || ibus engine | grep -q libpinyin
    sleep .25
    ibus engine
    xdotool key --delay "${KEY_DELAY_MS:-160}" n i h a o space
    sleep .4
    scrot -u -o "access/$t.png"
    xdotool key Return
    sleep .5
    xdotool key Escape alt+F4
    wait "$pid" || echo "exit $?"
    cat "$CROWN_LAB_LOG"
done
