# /// script
# requires-python = ">=3.10"
# dependencies = ["pillow==13.0.0", "numpy==2.5.5"]
# ///
"""Generates Crown's desktop icons from the Android launcher icon of FolkiDevv/Crown.

    uv run script/crown/gen_icons.py

The geometry and colours are copied from app/src/oss/res/drawable/crown_launcher_{background,foreground}.xml in
FolkiDevv/Crown (108x108 adaptive icon viewport). Writes into res/crown/:

    Crown.svg, Crown.png (512), Crown.ico (16-256), Crown.icns (16-1024)   the application icon
    tray/{Off,Connecting,Running,Proxy,Tun}.png (512)                       the tray and taskbar states

The tray states keep Throne's colour code (off grey, connecting amber, running green, system proxy blue, Tun red),
with Crown's raspberry for Tun, so the default connected state looks like the application icon.
"""

import math
import re
import sys
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parents[2]
OUT = ROOT / "res" / "crown"

# crown_launcher_foreground.xml
SIDE_PEAKS = ("M36.5,68.2A2.2,2.2 0 0,1 34.35,66.46L30.35,47.96A2.2,2.2 0 0,1 33.81,45.73L51.31,58.63A2.2,2.2 0 0,1 "
              "52.2,60.4L52.2,66A2.2,2.2 0 0,1 50,68.2ZM73.65,66.46A2.2,2.2 0 0,1 71.5,68.2L58,68.2A2.2,2.2 0 0,1 "
              "55.8,66L55.8,60.4A2.2,2.2 0 0,1 56.69,58.63L74.19,45.73A2.2,2.2 0 0,1 77.65,47.96Z")
CENTRE_PEAK = "M52.02,41.53A2.2,2.2 0 0,1 55.98,41.53L67.48,65.03A2.2,2.2 0 0,1 65.5,68.2L42.5,68.2A2.2,2.2 0 0,1 40.52,65.03Z"
BASE = "M36.5,70.5h35a2.5,2.5 0 0,1 2.5,2.5v0a2.5,2.5 0 0,1 -2.5,2.5h-35a2.5,2.5 0 0,1 -2.5,-2.5v0a2.5,2.5 0 0,1 2.5,-2.5Z"
BALLS = ("M50.4,36a3.6,3.6 0 1,0 7.2,0a3.6,3.6 0 1,0 -7.2,0Z"
         "M26.6,42.2a3.1,3.1 0 1,0 6.2,0a3.1,3.1 0 1,0 -6.2,0Z"
         "M75.2,42.2a3.1,3.1 0 1,0 6.2,0a3.1,3.1 0 1,0 -6.2,0Z")

# Background gradients, top left to bottom right. Raspberry is crown_launcher_background.xml (SimpleTheme primary).
RASPBERRY = ("#C73A70", "#8E0D43")
STATES = {
    "Off": ("#A0A4A8", "#5F6368"),
    "Connecting": ("#F5B544", "#C47A00"),
    "Running": ("#5DBB63", "#1B7A2E"),
    "Proxy": ("#47A1EC", "#0B5CAD"),
    "Tun": RASPBERRY,
}

MASTER = 4096  # every output is downscaled from this, which antialiases the polygons


def hex_rgb(value):
    value = value.lstrip("#")
    return tuple(int(value[i:i + 2], 16) for i in (0, 2, 4))


def arc_points(x1, y1, rx, ry, phi, large, sweep, x2, y2, steps=24):
    """SVG elliptical arc, endpoint parameterisation (SVG 1.1 F.6.5), as points after (x1, y1)."""
    if rx == 0 or ry == 0:
        return [(x2, y2)]
    cos_p, sin_p = math.cos(math.radians(phi)), math.sin(math.radians(phi))
    dx, dy = (x1 - x2) / 2, (y1 - y2) / 2
    xp, yp = cos_p * dx + sin_p * dy, -sin_p * dx + cos_p * dy
    rx, ry = abs(rx), abs(ry)
    lam = xp * xp / (rx * rx) + yp * yp / (ry * ry)
    if lam > 1:
        rx, ry = rx * math.sqrt(lam), ry * math.sqrt(lam)
    num = rx * rx * ry * ry - rx * rx * yp * yp - ry * ry * xp * xp
    den = rx * rx * yp * yp + ry * ry * xp * xp
    coef = math.sqrt(max(0.0, num / den)) * (-1 if large == sweep else 1)
    cxp, cyp = coef * rx * yp / ry, -coef * ry * xp / rx
    cx = cos_p * cxp - sin_p * cyp + (x1 + x2) / 2
    cy = sin_p * cxp + cos_p * cyp + (y1 + y2) / 2

    def angle(ux, uy, vx, vy):
        a = math.atan2(ux * vy - uy * vx, ux * vx + uy * vy)
        return a

    t1 = angle(1, 0, (xp - cxp) / rx, (yp - cyp) / ry)
    dt = angle((xp - cxp) / rx, (yp - cyp) / ry, (-xp - cxp) / rx, (-yp - cyp) / ry)
    if not sweep and dt > 0:
        dt -= 2 * math.pi
    elif sweep and dt < 0:
        dt += 2 * math.pi
    points = []
    for i in range(1, steps + 1):
        t = t1 + dt * i / steps
        x, y = rx * math.cos(t), ry * math.sin(t)
        points.append((cos_p * x - sin_p * y + cx, sin_p * x + cos_p * y + cy))
    return points


def parse_path(d):
    """The subset of SVG path data the drawables use (M L H V A Z, absolute and relative) as closed polygons."""
    tokens = re.findall(r"[MmLlHhVvAaZz]|-?\d*\.?\d+(?:e-?\d+)?", d)
    polygons, current = [], []
    x = y = sx = sy = 0.0
    i, cmd = 0, None

    def num():
        nonlocal i
        i += 1
        return float(tokens[i - 1])

    while i < len(tokens):
        if tokens[i].isalpha():
            cmd = tokens[i]
            i += 1
        rel = cmd.islower()
        c = cmd.upper()
        if c == "Z":
            if current:
                polygons.append(current)
            current = []
            x, y = sx, sy
            cmd = None
            continue
        if c == "M":
            nx, ny = num(), num()
            x, y = (x + nx, y + ny) if rel else (nx, ny)
            sx, sy = x, y
            current = [(x, y)]
            cmd = "l" if rel else "L"
        elif c == "L":
            nx, ny = num(), num()
            x, y = (x + nx, y + ny) if rel else (nx, ny)
            current.append((x, y))
        elif c == "H":
            n = num()
            x = x + n if rel else n
            current.append((x, y))
        elif c == "V":
            n = num()
            y = y + n if rel else n
            current.append((x, y))
        elif c == "A":
            rx, ry, phi, large, sweep, nx, ny = (num() for _ in range(7))
            if rel:
                nx, ny = x + nx, y + ny
            current.extend(arc_points(x, y, rx, ry, phi, int(large), int(sweep), nx, ny))
            x, y = nx, ny
        else:
            sys.exit(f"unsupported path command {cmd}")
    if current:
        polygons.append(current)
    return polygons


def gradient(size, p0, p1, stops):
    """RGB linear gradient between canvas points p0 and p1; stops are (offset, '#rrggbb')."""
    ys, xs = np.mgrid[0:size, 0:size].astype(np.float32)
    vx, vy = p1[0] - p0[0], p1[1] - p0[1]
    t = np.clip(((xs - p0[0]) * vx + (ys - p0[1]) * vy) / (vx * vx + vy * vy), 0, 1)
    offsets = [s[0] for s in stops]
    rgb = np.stack([np.interp(t, offsets, [hex_rgb(s[1])[ch] for s in stops]) for ch in range(3)], axis=-1)
    return Image.fromarray(rgb.astype(np.uint8), "RGB")


def mask(size, polygons, transform):
    image = Image.new("L", (size, size), 0)
    draw = ImageDraw.Draw(image)
    for polygon in polygons:
        draw.polygon([transform(px, py) for px, py in polygon], fill=255)
    return image


def render(background, colour_foreground, inset, view):
    """One master image: a rounded square inset by `inset` (fraction of the canvas) showing viewport square `view`."""
    n = MASTER
    left, right = n * inset, n * (1 - inset)
    side = right - left
    vx0, vx1 = view
    scale = side / (vx1 - vx0)

    def tf(px, py):
        return (left + (px - vx0) * scale, left + (py - vx0) * scale)

    image = Image.new("RGBA", (n, n), (0, 0, 0, 0))
    square = Image.new("L", (n, n), 0)
    ImageDraw.Draw(square).rounded_rectangle([left, left, right, right], radius=side * 0.225, fill=255)
    image.paste(gradient(n, tf(18, 18), tf(90, 90), [(0, background[0]), (1, background[1])]), (0, 0), square)

    def fill(path, colour, alpha=255):
        layer = Image.new("RGBA", (n, n), colour + (alpha,))
        image.alpha_composite(Image.composite(layer, Image.new("RGBA", (n, n)), mask(n, parse_path(path), tf)))

    white = (255, 255, 255)
    if colour_foreground:
        side_mask = mask(n, parse_path(SIDE_PEAKS), tf)
        peaks = gradient(n, tf(31, 0), tf(77, 0), [(0, "#FFC2D3"), (0.3, "#F394B2"), (0.7, "#F394B2"), (1, "#FFC2D3")])
        image.alpha_composite(Image.composite(peaks.convert("RGBA"), Image.new("RGBA", (n, n)), side_mask))
        fill(CENTRE_PEAK, white)
        fill(BASE, white)
        fill(BALLS, hex_rgb("#FFDCC1"))
    else:
        # crown_launcher_monochrome.xml: the side peaks are told apart by opacity.
        fill(SIDE_PEAKS, white, 128)
        fill(CENTRE_PEAK, white)
        fill(BASE, white)
        fill(BALLS, white)
    return image


def svg(inset, view, size=512):
    left, side = size * inset, size * (1 - 2 * inset)
    scale = side / (view[1] - view[0])
    shift = left - view[0] * scale
    return f"""<svg xmlns="http://www.w3.org/2000/svg" width="{size}" height="{size}" viewBox="0 0 {size} {size}">
  <!-- Generated by script/crown/gen_icons.py from FolkiDevv/Crown crown_launcher_*.xml. -->
  <defs>
    <linearGradient id="bg" gradientUnits="userSpaceOnUse" x1="18" y1="18" x2="90" y2="90">
      <stop offset="0" stop-color="{RASPBERRY[0]}"/><stop offset="1" stop-color="{RASPBERRY[1]}"/>
    </linearGradient>
    <linearGradient id="peaks" gradientUnits="userSpaceOnUse" x1="31" y1="0" x2="77" y2="0">
      <stop offset="0" stop-color="#FFC2D3"/><stop offset="0.3" stop-color="#F394B2"/>
      <stop offset="0.7" stop-color="#F394B2"/><stop offset="1" stop-color="#FFC2D3"/>
    </linearGradient>
  </defs>
  <g transform="translate({shift:.4f} {shift:.4f}) scale({scale:.6f})">
    <rect x="{view[0]}" y="{view[0]}" width="{view[1] - view[0]}" height="{view[1] - view[0]}" rx="{(view[1] - view[0]) * 0.225:.3f}" fill="url(#bg)"/>
    <path fill="url(#peaks)" d="{SIDE_PEAKS}"/>
    <path fill="#FFFFFF" d="{CENTRE_PEAK}"/>
    <path fill="#FFFFFF" d="{BASE}"/>
    <path fill="#FFDCC1" d="{BALLS}"/>
  </g>
</svg>
"""


def main():
    (OUT / "tray").mkdir(parents=True, exist_ok=True)
    # Windows and Linux: a near full-bleed square, as the Android launcher shows it (the 72 dp the mask leaves).
    app_view, app_inset = (18, 90), 0.04
    app = render(RASPBERRY, True, app_inset, app_view)
    app.resize((512, 512), Image.LANCZOS).save(OUT / "Crown.png", optimize=True)
    ico_sizes = [16, 20, 24, 32, 40, 48, 64, 128, 256]
    app.resize((256, 256), Image.LANCZOS).save(OUT / "Crown.ico", sizes=[(s, s) for s in ico_sizes])
    (OUT / "Crown.svg").write_text(svg(app_inset, app_view), encoding="utf-8", newline="\n")

    # macOS: Apple's icon grid keeps the square at 824 of 1024.
    mac = render(RASPBERRY, True, 100 / 1024, app_view).resize((1024, 1024), Image.LANCZOS)
    mac.save(OUT / "Crown.icns", sizes=[(s, s) for s in (16, 32, 64, 128, 256, 512, 1024)])

    # Tray: as large as the slot allows, since it is drawn at 16-32 px.
    for name, colours in STATES.items():
        image = render(colours, colours == RASPBERRY, 0.0, (21, 87))
        image.resize((512, 512), Image.LANCZOS).save(OUT / "tray" / f"{name}.png", optimize=True)
    print(f"wrote {OUT}")


if __name__ == "__main__":
    main()
