#!/usr/bin/env python3
"""
pe_checksum.py - Compute and write the standard PE32 Optional Header CheckSum.

Windows NT 4.0, 2000, and XP kernel loader (MmLoadSystemImage) verifies the PE
Optional Header CheckSum on .sys kernel drivers and rejects CheckSum == 0.
Implements the public Microsoft PE/COFF CheckSum algorithm (16-bit one's
complement sum folded to 32-bit, plus file length).
"""

import struct
import sys


def compute_pe_checksum(data: bytes) -> tuple[int, int]:
    if len(data) < 0x40 or data[:2] != b"MZ":
        raise ValueError("Not a valid MZ/PE file")
    pe_offset = struct.unpack_from("<I", data, 0x3C)[0]
    if pe_offset + 0x5C > len(data) or data[pe_offset:pe_offset + 4] != b"PE\x00\x00":
        raise ValueError("Missing PE signature")
    checksum_offset = pe_offset + 24 + 64  # COFF header (24) + OptionalHeader.CheckSum offset (64)

    buf = bytearray(data)
    struct.pack_into("<I", buf, checksum_offset, 0)
    if len(buf) & 1:
        buf.append(0)

    total = 0
    for i in range(0, len(buf), 2):
        word = buf[i] | (buf[i + 1] << 8)
        total += word
        total = (total & 0xFFFF) + (total >> 16)
    total = (total & 0xFFFF) + (total >> 16)
    checksum = (total + len(data)) & 0xFFFFFFFF
    return checksum_offset, checksum


def main() -> int:
    if len(sys.argv) != 2:
        print(f"Usage: {sys.argv[0]} <file.sys>", file=sys.stderr)
        return 2
    path = sys.argv[1]
    with open(path, "rb") as f:
        data = f.read()
    offset, checksum = compute_pe_checksum(data)
    out = bytearray(data)
    struct.pack_into("<I", out, offset, checksum)
    with open(path, "wb") as f:
        f.write(out)
    print(f"{path}: PE CheckSum set to 0x{checksum:08X}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
