#!/usr/bin/env python3
"""Make a Windows .ico from PNGs, one per size, each stored as a PNG
(which .ico files may hold since Vista). Standard library only.

    mkico.py out.ico in-16.png in-32.png in-48.png in-256.png
"""
import struct
import sys


def size_of(png):
    if png[:8] != b"\x89PNG\r\n\x1a\n":
        sys.exit("not a PNG")
    return struct.unpack(">II", png[16:24])


def main(out, paths):
    images = [open(p, "rb").read() for p in paths]
    header = struct.pack("<HHH", 0, 1, len(images))
    offset = 6 + 16 * len(images)
    entries, data = b"", b""
    for png in images:
        w, h = size_of(png)
        entries += struct.pack(
            "<BBBBHHII", w % 256, h % 256, 0, 0, 1, 32, len(png), offset + len(data)
        )
        data += png
    with open(out, "wb") as f:
        f.write(header + entries + data)


if __name__ == "__main__":
    main(sys.argv[1], sys.argv[2:])
