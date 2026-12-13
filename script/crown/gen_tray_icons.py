# /// script
# requires-python = ">=3.10"
# dependencies = ["pillow==13.0.0", "numpy==2.5.5"]
# ///
"""Renders Crown's tray icons from the vector glyph res/crown/tray/Crown.svg.

    uv run script/crown/gen_tray_icons.py [--out DIR]

The glyph is the solid crown of Crown for Android's status bar icon. Every state is the bare crown in one colour, no
plate, in the pixel sizes the trays ask for, so no OS scales a 512 px picture down:

    Windows 16 20 24 32 40 48 (100-300 % DPI)   Linux (SNI) 22 24 32 48   macOS 18 pt status item: 18 36

Writes res/crown/tray/<Colour>-<size>.png, the same with an amber dot in the bottom right corner as
<Colour>Problem-<size>.png («Проблема»), and tray.qrc that lists them. The sizes and names are the ones
src/crown/ui/tray/TrayLook.cpp asks for; crown_tray_look_test checks that every picture it names is here.
"""

import argparse
import re
import sys
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw

sys.path.insert(0, str(Path(__file__).resolve().parent))
from gen_icons import parse_path  # noqa: E402  (the same SVG path subset as the application icon)

ROOT = Path(__file__).resolve().parents[2]
SOURCE = ROOT / "res" / "crown" / "tray" / "Crown.svg"

SIZES = (16, 18, 20, 22, 24, 32, 36, 40, 48)

# One tone per connection method that keeps 3:1 against both the dark (#202020) and the light (#F3F3F3) Windows taskbar,
# so only the «off» crown needs a variant per taskbar theme.
COLOURS = {
    "White": "#FFFFFF",  # off, dark taskbar
    "Dark": "#1C1C1C",  # off, light taskbar
    "Raspberry": "#E0336F",  # TUN
    "Blue": "#2B8BE8",  # system proxy
    "Green": "#27A048",  # «Только прокси»
}
PROBLEM = "#F0A010"  # the amber dot of «Проблема»
PROBLEM_COLOURS = ("Raspberry", "Blue", "Green")

SUPERSAMPLE = 16  # coverage antialiasing: drawn at size*16, averaged down


def hex_rgb(value):
    value = value.lstrip("#")
    return tuple(int(value[i:i + 2], 16) for i in (0, 2, 4))


def luminance(rgb):
    def channel(c):
        c /= 255
        return c / 12.92 if c <= 0.04045 else ((c + 0.055) / 1.055) ** 2.4

    r, g, b = (channel(c) for c in rgb)
    return 0.2126 * r + 0.7152 * g + 0.0722 * b


def contrast(a, b):
    la, lb = sorted((luminance(hex_rgb(a)), luminance(hex_rgb(b))), reverse=True)
    return (la + 0.05) / (lb + 0.05)


def load_glyph():
    text = SOURCE.read_text(encoding="utf-8")
    view = [float(v) for v in re.search(r'viewBox="([^"]+)"', text).group(1).split()]
    paths = re.findall(r'<path[^>]*\sd="([^"]+)"', text)
    if len(view) != 4 or view[2] != view[3] or not paths:
        sys.exit(f"{SOURCE}: expected a square viewBox and paths")
    return view, [polygon for d in paths for polygon in parse_path(d)]


def coverage(size, view, polygons, dx=0.0, dy=0.0):
    """The glyph's alpha at `size` px, moved by (dx, dy) px: filled at SUPERSAMPLE times the size, averaged per pixel."""
    n = size * SUPERSAMPLE
    x0, y0, side = view[0], view[1], view[2]
    scale = n / side
    ox, oy = dx * SUPERSAMPLE, dy * SUPERSAMPLE
    image = Image.new("L", (n, n), 0)
    draw = ImageDraw.Draw(image)
    for polygon in polygons:
        draw.polygon([((px - x0) * scale + ox, (py - y0) * scale + oy) for px, py in polygon], fill=255)
    return np.asarray(image, dtype=np.float32).reshape(size, SUPERSAMPLE, size, SUPERSAMPLE).mean(axis=(1, 3)) / 255


def hinted(size, view, polygons):
    """The sharpest placement within half a pixel: the fewest half covered pixels, so the base bar and the peaks' bottom
    edge fall on pixel rows instead of blurring over two."""
    steps = [i / 8 - 0.5 for i in range(8)]
    whole = coverage(size, view, polygons).sum()
    best = None
    for dy in steps:
        for dx in steps:
            alpha = coverage(size, view, polygons, dx, dy)
            # The glyph fills the width: a move that pushes more than a sliver of the side balls off the canvas is out.
            if alpha.sum() < whole * 0.995:
                continue
            blur = float((alpha * (1 - alpha)).sum())
            if best is None or blur < best[0] - 1e-6 or (abs(blur - best[0]) <= 1e-6 and abs(dx) + abs(dy) < best[2]):
                best = (blur, alpha, abs(dx) + abs(dy))
    return best[1]


def disc(size, cx, cy, r):
    """Coverage of a disc, in pixels of a `size` canvas."""
    n = size * SUPERSAMPLE
    image = Image.new("L", (n, n), 0)
    s = SUPERSAMPLE
    ImageDraw.Draw(image).ellipse([(cx - r) * s, (cy - r) * s, (cx + r) * s, (cy + r) * s], fill=255)
    return np.asarray(image, dtype=np.float32).reshape(size, s, size, s).mean(axis=(1, 3)) / 255


def badge(size):
    """The problem dot in the bottom right corner and the gap cut around it, as (dot, gap) coverages."""
    r = max(2.6, size * 0.2)
    ring = max(1.0, size * 0.07)
    cx = cy = size - r
    return disc(size, cx, cy, r), disc(size, cx, cy, r + ring)


def image(alpha, colour, dot=None):
    rgb = np.empty(alpha.shape + (3,), dtype=np.float32)
    rgb[...] = hex_rgb(colour)
    if dot is not None:
        # The gap keeps the crown and the dot apart, so the two add up: premultiplied, then divided back.
        dot_alpha, gap = dot
        crown = alpha * (1 - gap)
        alpha = np.clip(crown + dot_alpha, 0, 1)
        premultiplied = rgb * crown[..., None] + np.array(hex_rgb(PROBLEM), dtype=np.float32) * dot_alpha[..., None]
        rgb = np.divide(premultiplied, alpha[..., None], out=np.zeros_like(premultiplied), where=alpha[..., None] > 0)
    rgba = np.dstack([rgb, alpha * 255]).round().clip(0, 255).astype(np.uint8)
    return Image.fromarray(rgba, "RGBA")


def write_qrc(out, files):
    """tray.qrc beside the pictures: the build takes the set the script wrote, under :/crown/tray/."""
    lines = ["<!-- Generated by script/crown/gen_tray_icons.py. -->", "<RCC>", '    <qresource prefix="/crown/tray">']
    lines += [f"        <file>{name}</file>" for name in files]
    lines += ["    </qresource>", "</RCC>", ""]
    (out / "tray.qrc").write_text("\n".join(lines), encoding="utf-8", newline="\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--out", type=Path, default=SOURCE.parent)
    args = parser.parse_args()
    args.out.mkdir(parents=True, exist_ok=True)

    for name, colour in COLOURS.items():
        if name not in ("White", "Dark"):
            print(f"{name} {colour}: {contrast(colour, '#202020'):.2f}:1 on dark, {contrast(colour, '#F3F3F3'):.2f}:1 on light")

    view, polygons = load_glyph()
    files = []
    for size in SIZES:
        alpha = hinted(size, view, polygons)
        dot = badge(size)
        pictures = [(name, image(alpha, colour)) for name, colour in COLOURS.items()]
        pictures += [(f"{name}Problem", image(alpha, COLOURS[name], dot)) for name in PROBLEM_COLOURS]
        for name, picture in pictures:
            file = f"{name}-{size}.png"
            picture.save(args.out / file, optimize=True)
            files.append(file)
    write_qrc(args.out, sorted(files))
    print(f"wrote {len(files)} pictures and tray.qrc to {args.out}")


if __name__ == "__main__":
    main()
