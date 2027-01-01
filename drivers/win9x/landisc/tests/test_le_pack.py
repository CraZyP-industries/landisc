#!/usr/bin/env python3
"""Unit tests for vxd/le_pack.py that need neither MinGW nor a built VxD."""

import os
import struct
import sys
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "vxd"))
import le_pack  # noqa: E402

CTRL = 0x50


def make_ddb():
    ddb = bytearray(le_pack.DDB_SIZE)
    struct.pack_into("<HH", ddb, 0x04, 0x0400, 0)
    ddb[0x0C:0x14] = b"LANDISC "
    struct.pack_into("<II", ddb, 0x14, 0x80000000, CTRL)
    struct.pack_into("<I", ddb, 0x40, 0x50)
    for off, tag in le_pack.DDB_TAGS:
        struct.pack_into("<I", ddb, off, tag)
    return ddb


def pack(ddb=None, size=0x1400, extra_fixups=()):
    code = bytearray(size)
    code[0:0x50] = make_ddb() if ddb is None else ddb
    for src, target in extra_fixups:
        struct.pack_into("<I", code, src, target)
    return bytearray(le_pack.build_le_vxd(bytes(code), [(0x18, CTRL), *extra_fixups]))


class LePackTest(unittest.TestCase):
    def assertRejected(self, image, pattern):
        with self.assertRaisesRegex(ValueError, pattern):
            le_pack.verify_le_vxd_bytes(bytes(image))

    def test_valid_image(self):
        info = le_pack.verify_le_vxd_bytes(bytes(pack()))
        self.assertEqual((info["pages"], info["sdk"], info["ctrl"]), (2, 0x0400, CTRL))

    def test_header_repeats_ddb_versions(self):
        self.assertEqual(struct.unpack_from("<HH", pack(), 0x40 + 0xC0), (0, 0x0400))

    def test_rejects_ddb_shifted_by_two_bytes(self):
        good = make_ddb()
        shifted = good[:4] + b"\0\0" + good[4:-2]
        self.assertRejected(pack(ddb=shifted), "DDB_SDK_Version 0x0000")

    def test_rejects_static_module_flags(self):
        image = pack()
        struct.pack_into("<I", image, 0x40 + 0x10, 0x00028000)
        self.assertRejected(image, "not a dynamic VxD")

    def test_rejects_missing_ddb_export(self):
        image = pack()
        at = image.index(b"LANDISC_DDB")
        image[at:at + 11] = b"LANDISC_XXX"
        self.assertRejected(image, "not exported as ordinal 1")

    def test_page_crossing_fixup_is_in_both_pages(self):
        for src in (0x0FFD, 0x0FFE, 0x0FFF):
            image = bytes(pack(extra_fixups=[(src, 0x1234)]))
            le_pack.verify_le_vxd_bytes(image)
            fixups = le_pack._read_fixups(image, 0x40, 2)
            self.assertEqual(fixups[(0, src)], 0x1234)
            self.assertEqual(fixups[(1, src - 0x1000)], 0x1234)

    def test_fixup_ending_at_page_boundary_is_not_duplicated(self):
        fixups = le_pack._read_fixups(bytes(pack(extra_fixups=[(0x0FFC, 0x1234)])), 0x40, 2)
        self.assertEqual(len(fixups), 2)

    def test_32_bit_target_offset(self):
        image = bytes(pack(size=0x12000, extra_fixups=[(0x100, 0x11000)]))
        le_pack.verify_le_vxd_bytes(image)
        self.assertEqual(le_pack._read_fixups(image, 0x40, 0x12)[(0, 0x100)], 0x11000)


if __name__ == "__main__":
    unittest.main()
