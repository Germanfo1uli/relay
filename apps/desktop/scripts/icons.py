"""Render Relay's app and template menu-bar icons (macOS, no Python packages)."""
import math
import struct
import zlib
from pathlib import Path

OUT = Path(__file__).resolve().parents[1] / "src-tauri" / "icons"


def distance(x, y, a, b):
    dx, dy = b[0] - a[0], b[1] - a[1]
    t = min(1.0, max(0.0, ((x - a[0]) * dx + (y - a[1]) * dy) / (dx * dx + dy * dy)))
    return math.hypot(x - a[0] - t * dx, y - a[1] - t * dy)


def render(size, tray=False):
    segment = ((.22, .65), (.37, .65), (.52, .35), (.76, .35))
    pixels = bytearray()
    for j in range(size):
        pixels.append(0)
        for i in range(size):
            x, y = (i + .5) / size, (j + .5) / size
            thickness = .043 if tray else .033
            line = min(distance(x, y, a, b) for a, b in zip(segment, segment[1:]))
            ring = min(abs(math.hypot(x - a, y - b) - .072) for a, b in (segment[0], segment[-1]))
            inside_ring = any(math.hypot(x - a, y - b) < .053 for a, b in (segment[0], segment[-1]))
            mark = min(ring - .019, line - thickness if not inside_ring else 1)
            opacity = int(min(1., max(0., .5 - mark * size)) * 255)
            if tray:
                pixels.extend((0, 0, 0, opacity))
            else:
                qx, qy = max(0, abs(x - .5) - .28), max(0, abs(y - .5) - .28)
                body = int(min(1., max(0., .5 + (.165 - math.hypot(qx, qy)) * size)) * 255)
                dark, mint = (29, 23, 42), (173, 148, 255)
                pixels.extend(round(d + (m - d) * opacity / 255) for d, m in zip(dark, mint))
                pixels.append(body)

    def chunk(name, data):
        block = name + data
        return struct.pack(">I", len(data)) + block + struct.pack(">I", zlib.crc32(block))

    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", size, size, 8, 6, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(pixels)) + chunk(b"IEND", b"")


if __name__ == "__main__":
    OUT.mkdir(exist_ok=True)
    (OUT / "tray.png").write_bytes(render(36, tray=True))
    cache = {size: render(size) for size in (16, 32, 64, 128, 256, 512, 1024)}
    for size in (32, 128, 256):
        (OUT / f"{size}x{size}.png").write_bytes(cache[size])
    (OUT / "icon.png").write_bytes(cache[512])
    chunks = b"".join(tag + struct.pack(">I", len(cache[size]) + 8) + cache[size]
                      for tag, size in [(b"ic07", 128), (b"ic08", 256), (b"ic09", 512), (b"ic10", 1024)])
    (OUT / "icon.icns").write_bytes(b"icns" + struct.pack(">I", len(chunks) + 8) + chunks)
