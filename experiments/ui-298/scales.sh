#!/usr/bin/env bash
# Disposable desktop, X11. For Wayland run under nested Weston.
set -eu
mkdir -p scales
for scale in 1 1.5 2; do
    for name in iced slint gpui; do
        export WINIT_X11_SCALE_FACTOR=$scale GPUI_X11_SCALE_FACTOR=$scale SLINT_SCALE_FACTOR=$scale
        tag="scales/$name-$scale"
        export CROWN_LAB_LOG="$PWD/$tag.log"
        : > "$CROWN_LAB_LOG"
        CROWN_LAB_SCRIPT=400:error,2400:quit "./crown-$name" --narrow --dark --tray --no-tray >"$tag.err" 2>&1 &
        pid=$!
        sleep 1.6
        if kill -0 "$pid" 2>/dev/null; then
            xdotool getactivewindow getwindowname getwindowgeometry > "$tag.size" || true
            scrot -u -o "$tag.png" || true
            xdotool key alt+F4
        fi
        wait "$pid" || echo "$name at $scale failed"
    done
done
