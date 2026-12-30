#!/usr/bin/env python3
"""Build installer/assets/NetMode.ico from the 1024px NetMode app icon.

Usage:
    python3 installer/tools/make_ico.py \
        --source installer/assets/netmode-icon-1024.png \
        --output installer/assets/NetMode.ico

What it does
------------
* The source artwork is a rounded-square app tile painted on a white canvas.
  Every pixel outside the rounded tile (found with a corner flood fill) becomes
  transparent, and the anti-aliased rim is un-mixed from white so the icon has
  no white fringe on any Windows background.
* The tile is resampled to 16, 32, 48, 64, 128 and 256 px.
* The .ico container is written directly: 16-64 px frames are stored as 32-bit
  DIBs with an AND mask (maximum compatibility with Windows shell dialogs,
  taskbar, Alt-Tab and Inno Setup), while 128 and 256 px frames are stored as
  PNG (required for 256 px and keeps the file small).

Requires: Python 3.9+ and Pillow (pip install pillow).
"""

from __future__ import annotations

import argparse
import io
import struct
from collections import deque
from pathlib import Path

import numpy as np
from PIL import Image

ICO_SIZES = (16, 32, 48, 64, 128, 256)
PNG_FROM = 128  # frames >= this size are stored as PNG inside the .ico


def _flood_background(rgb: np.ndarray, tol: int = 16) -> np.ndarray:
    """Return a boolean mask of the white canvas connected to the corners."""
    h, w, _ = rgb.shape
    near_white = (255 - rgb.min(axis=2)) <= tol
    bg = np.zeros((h, w), dtype=bool)
    q: deque[tuple[int, int]] = deque()
    for y, x in ((0, 0), (0, w - 1), (h - 1, 0), (h - 1, w - 1)):
        if near_white[y, x] and not bg[y, x]:
            bg[y, x] = True
            q.append((y, x))
    while q:
        y, x = q.popleft()
        for ny, nx in ((y - 1, x), (y + 1, x), (y, x - 1), (y, x + 1)):
            if 0 <= ny < h and 0 <= nx < w and near_white[ny, nx] and not bg[ny, nx]:
                bg[ny, nx] = True
                q.append((ny, nx))
    return bg


def _grow(mask: np.ndarray, steps: int) -> np.ndarray:
    out = mask.copy()
    for _ in range(steps):
        grown = out.copy()
        grown[1:, :] |= out[:-1, :]
        grown[:-1, :] |= out[1:, :]
        grown[:, 1:] |= out[:, :-1]
        grown[:, :-1] |= out[:, 1:]
        out = grown
    return out


def make_tile_transparent(img: Image.Image) -> Image.Image:
    """Cut the rounded tile out of its white canvas, keeping soft edges."""
    img = img.convert("RGB")
    if img.width != img.height:
        raise SystemExit("source icon must be square")
    resample = Image.Resampling.LANCZOS if img.width != 1024 else None
    if resample is not None:
        img = img.resize((1024, 1024), resample)
    rgb = np.asarray(img, dtype=np.float32)
    bg = _flood_background(rgb)
    rim = _grow(bg, 2) & ~bg  # tile pixels touching the canvas

    # Tile edge colour (sky blue) sampled from the first fully opaque rim band.
    edge_band = _grow(bg, 5) & ~_grow(bg, 2)
    edge_rgb = rgb[edge_band].mean(axis=0) if edge_band.any() else np.array([189.0, 224.0, 252.0])

    alpha = np.where(bg, 0.0, 1.0).astype(np.float32)
    # Un-mix the anti-aliased rim: P = a * edge + (1 - a) * white.
    white = np.array([255.0, 255.0, 255.0], dtype=np.float32)
    span = white - edge_rgb
    denom = float(span @ span)
    if denom > 1.0:
        a_rim = np.clip(((white - rgb) @ span) / denom, 0.0, 1.0)
        alpha[rim] = a_rim[rim]

    out_rgb = rgb.copy()
    # Transparent / rim pixels carry the tile colour so resampling never
    # introduces a white halo.
    out_rgb[bg | rim] = edge_rgb

    rgba = np.dstack([out_rgb, alpha * 255.0])
    rgba = np.clip(np.rint(rgba), 0, 255).astype(np.uint8)
    return Image.fromarray(rgba, "RGBA")


def _dib_frame(img: Image.Image) -> bytes:
    """32-bit bottom-up DIB with AND mask, as stored inside .ico files."""
    w, h = img.size
    arr = np.asarray(img.convert("RGBA"), dtype=np.uint8)
    bgrx = arr[::-1, :, [2, 1, 0, 3]].copy()  # BGRA, bottom-up
    xor = bgrx.tobytes()
    stride = ((w + 31) // 32) * 4
    mask_row = np.zeros((h, stride), dtype=np.uint8)
    transparent = (arr[::-1, :, 3] < 16).astype(np.uint8)
    packed = np.packbits(transparent, axis=1)
    mask_row[:, : packed.shape[1]] = packed
    and_mask = mask_row.tobytes()
    header = struct.pack(
        "<IiiHHIIiiII", 40, w, h * 2, 1, 32, 0, len(xor) + len(and_mask), 0, 0, 0, 0
    )
    return header + xor + and_mask


def _png_frame(img: Image.Image) -> bytes:
    buf = io.BytesIO()
    img.save(buf, format="PNG", optimize=True)
    return buf.getvalue()


def write_ico(tile: Image.Image, output: Path) -> list[tuple[int, str, int]]:
    frames: list[tuple[int, bytes, str]] = []
    for size in ICO_SIZES:
        frame = tile.resize((size, size), Image.Resampling.LANCZOS)
        # Sharpen the tiny sizes a touch so the white lock stays readable at 16/32 px.
        if size <= 32:
            frame = frame.filter(__import__("PIL.ImageFilter", fromlist=["UnsharpMask"]).UnsharpMask(radius=0.8, percent=70, threshold=2))
        if size >= PNG_FROM:
            frames.append((size, _png_frame(frame), "PNG"))
        else:
            frames.append((size, _dib_frame(frame), "DIB"))

    count = len(frames)
    header = struct.pack("<HHH", 0, 1, count)
    offset = 6 + 16 * count
    directory = bytearray()
    body = bytearray()
    report: list[tuple[int, str, int]] = []
    for size, data, kind in frames:
        directory += struct.pack(
            "<BBBBHHII",
            size if size < 256 else 0,
            size if size < 256 else 0,
            0,
            0,
            1,
            32,
            len(data),
            offset,
        )
        body += data
        offset += len(data)
        report.append((size, kind, len(data)))
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_bytes(header + bytes(directory) + bytes(body))
    return report


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--source", default="installer/assets/netmode-icon-1024.png")
    ap.add_argument("--output", default="installer/assets/NetMode.ico")
    args = ap.parse_args()

    src = Path(args.source)
    out = Path(args.output)
    tile = make_tile_transparent(Image.open(src))
    report = write_ico(tile, out)
    print(f"wrote {out} ({out.stat().st_size:,} bytes)")
    for size, kind, nbytes in report:
        print(f"  {size:>3}px  {kind:<3}  {nbytes:>6,} bytes")


if __name__ == "__main__":
    main()
