#!/usr/bin/env python3
"""Gera app/icon.ico e app/icon.png (coração branco em fundo rosa).

O ícone não fica guardado no repositório como arquivo binário: o
GitHub Actions roda este script antes de compilar. Para gerar na
mão: pip install pillow && python scripts/gerar-icone.py
"""
import io
import math
import os
import struct

from PIL import Image, ImageDraw


def heart_points(cx, cy, scale):
    pts = []
    for i in range(200):
        t = 2 * math.pi * i / 200
        x = 16 * math.sin(t) ** 3
        y = 13 * math.cos(t) - 5 * math.cos(2 * t) - 2 * math.cos(3 * t) - math.cos(4 * t)
        pts.append((cx + x * scale, cy - y * scale))
    return pts


def render(size):
    big = size * 4
    img = Image.new("RGBA", (big, big), (0, 0, 0, 0))
    draw = ImageDraw.Draw(img)
    draw.rounded_rectangle(
        [0, 0, big - 1, big - 1], radius=int(big * 0.22), fill=(236, 64, 122, 255)
    )
    draw.polygon(heart_points(big / 2, big / 2 + big * 0.02, big / 38),
                 fill=(255, 255, 255, 255))
    return img.resize((size, size), Image.LANCZOS)


def main():
    app_dir = os.path.join(
        os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "app"
    )
    sizes = [16, 24, 32, 48, 64, 128, 256]
    pngs = []
    for size in sizes:
        buf = io.BytesIO()
        render(size).save(buf, "PNG")
        pngs.append(buf.getvalue())
    ico_path = os.path.join(app_dir, "icon.ico")
    with open(ico_path, "wb") as f:
        f.write(struct.pack("<HHH", 0, 1, len(sizes)))
        offset = 6 + 16 * len(sizes)
        for size, png in zip(sizes, pngs):
            f.write(struct.pack("<BBBBHHII", size % 256, size % 256,
                                0, 0, 1, 32, len(png), offset))
            offset += len(png)
        for png in pngs:
            f.write(png)
    render(256).save(os.path.join(app_dir, "icon.png"))
    print("icon ok", os.path.getsize(ico_path))


if __name__ == "__main__":
    main()
