#!/usr/bin/env python3
"""
le_pack.py - Clean-room 32-bit Linear Executable (LE) VxD/PDR Packer & Verifier

Takes a linked i386 PE image (produced by i686-w64-mingw32-ld -shared -T vxd.ld
with the VxD DDB at offset 0 of .text and base relocations in .reloc) and emits
a spec-compliant Windows 95/98/ME MZ + LE .VXD / .PDR binary per the public
IBM/Microsoft Linear Executable specification.

License: MIT (CraZyP LanDisc)
"""

import os
import struct
import sys

PAGE_SIZE = 4096
IMAGE_REL_BASED_HIGHLOW = 3

# Windows 95 VxD Device Descriptor Block: member offsets that the loader depends on.
DDB_SIZE = 0x50
DDB_SDK_VERSION = 0x04
DDB_DEVICE_ID = 0x06
DDB_FLAGS = 0x0A
DDB_NAME = 0x0C
DDB_INIT_ORDER = 0x14
DDB_CONTROL_PROC = 0x18
DDB_SIZE_FIELD = 0x40
# (offset, value) of the tags a Windows 95 DDB carries: 'Prev', 'Rsv1', 'Rsv2', 'Rsv3'.
DDB_TAGS = ((0x3C, 0x50726576), (0x44, 0x52737631), (0x48, 0x52737632), (0x4C, 0x52737633))

WIN95_DDK_VERSION = 0x0400
UNDEFINED_INIT_ORDER = 0x80000000
LE_FLAGS_DYNAMIC_VXD = 0x00038000  # a static VxD is 0x00028000, which VXDLDR will not load
LE_OBJ_FLAGS = 0x2045              # READ | EXEC | PRELOAD | 32-bit: locked VxD code/data


def parse_pe_vxd_image(pe_bytes: bytes):
    """Parse a flat single-code-section PE + .reloc and return (code_bytes, fixups)."""
    if len(pe_bytes) < 0x80 or pe_bytes[0:2] != b"MZ":
        raise ValueError("Expected MZ/PE input image")
    pe_off = struct.unpack_from("<I", pe_bytes, 0x3C)[0]
    if pe_bytes[pe_off:pe_off + 4] != b"PE\x00\x00":
        raise ValueError("Missing PE signature")

    machine, num_sections, _, _, _, opt_hdr_sz, _ = struct.unpack_from("<HHIIIHH", pe_bytes, pe_off + 4)
    if machine != 0x014C:
        raise ValueError(f"Expected i386 PE (0x014C), got 0x{machine:04X}")

    opt_off = pe_off + 24
    image_base = struct.unpack_from("<I", pe_bytes, opt_off + 28)[0]

    sh_off = opt_off + opt_hdr_sz
    text_sec = None
    reloc_sec = None
    for i in range(num_sections):
        so = sh_off + i * 40
        name, vsize, vaddr, raw_sz, raw_ptr = struct.unpack_from("<8sIIII", pe_bytes, so)
        name_s = name.rstrip(b"\x00").decode("ascii", errors="ignore")
        if name_s == ".text":
            text_sec = (vsize, vaddr, raw_sz, raw_ptr)
        elif name_s == ".reloc":
            reloc_sec = (vsize, vaddr, raw_sz, raw_ptr)

    if text_sec is None:
        raise ValueError("Missing .text section in PE input")

    t_vsize, t_vaddr, t_raw_sz, t_raw_ptr = text_sec
    img_size = max(t_vsize, t_raw_sz)
    raw = bytearray(pe_bytes[t_raw_ptr:t_raw_ptr + t_raw_sz])
    if len(raw) < img_size:
        raw.extend(b"\x00" * (img_size - len(raw)))

    # Extract 32-bit internal fixups from PE .reloc and rebase them to offset 0 of Object 1
    fixups = []
    if reloc_sec is not None:
        r_vsize, _, r_raw_sz, r_raw_ptr = reloc_sec
        r_end = r_raw_ptr + min(r_vsize, r_raw_sz)
        pos = r_raw_ptr
        while pos + 8 <= r_end:
            page_rva, block_sz = struct.unpack_from("<II", pe_bytes, pos)
            if block_sz < 8:
                break
            count = (block_sz - 8) // 2
            for j in range(count):
                entry = struct.unpack_from("<H", pe_bytes, pos + 8 + j * 2)[0]
                rtype = entry >> 12
                roff = entry & 0x0FFF
                if rtype == IMAGE_REL_BASED_HIGHLOW:
                    rva = page_rva + roff
                    if t_vaddr <= rva and (rva - t_vaddr) + 4 <= len(raw):
                        obj_off = rva - t_vaddr
                        abs_val = struct.unpack_from("<I", raw, obj_off)[0]
                        target_off = (abs_val - (image_base + t_vaddr)) & 0xFFFFFFFF
                        struct.pack_into("<I", raw, obj_off, target_off)
                        fixups.append((obj_off, target_off))
            pos += block_sz

    return bytes(raw), fixups


def build_le_vxd(code: bytes, fixups: list, mod_name: str = "LANDISC", desc: str = "CraZyP LanDisc Virtual CD-ROM Driver") -> bytes:
    """Build a complete MZ + 32-bit Linear Executable (LE) VxD binary."""
    if len(code) < DDB_SIZE:
        raise ValueError("VxD image smaller than DDB")

    num_pages = (len(code) + PAGE_SIZE - 1) // PAGE_SIZE
    last_page_sz = len(code) % PAGE_SIZE
    if last_page_sz == 0:
        last_page_sz = PAGE_SIZE

    mz = bytearray(0x40)
    mz[0:2] = b"MZ"
    struct.pack_into("<H", mz, 0x02, 0x40)
    struct.pack_into("<H", mz, 0x04, 1)
    struct.pack_into("<H", mz, 0x08, 4)
    struct.pack_into("<H", mz, 0x18, 0x40)
    struct.pack_into("<I", mz, 0x3C, 0x40)

    le_base = 0x40
    le_hdr_size = 0xC4

    obj_table = struct.pack(
        "<IIIIII",
        len(code),
        0x00000000,
        LE_OBJ_FLAGS,
        1,
        num_pages,
        0
    )

    opt = bytearray()
    for p in range(1, num_pages + 1):
        opt.extend(struct.pack(">HBB", (p >> 8) & 0xFFFF, p & 0xFF, 0x00))

    rnt = bytearray()
    mn = mod_name.encode("ascii")
    rnt.append(len(mn))
    rnt.extend(mn)
    rnt.extend(struct.pack("<H", 0))
    rnt.append(0)

    et = bytearray()
    et.append(1)
    et.append(3)
    et.extend(struct.pack("<H", 1))
    et.append(0x03)
    et.extend(struct.pack("<I", 0))
    et.append(0)

    per_page = [[] for _ in range(num_pages)]
    for src_off, target_off in fixups:
        pg = src_off // PAGE_SIZE
        pg_off = src_off % PAGE_SIZE
        if pg < num_pages:
            per_page[pg].append((pg_off, target_off))
            # The loader patches one page at a time, so a field that crosses into the
            # next page needs a second record there with a negative source offset.
            if pg_off > PAGE_SIZE - 4 and pg + 1 < num_pages:
                per_page[pg + 1].append((pg_off - PAGE_SIZE, target_off))

    fpt = bytearray()
    frt = bytearray()
    for pg in range(num_pages):
        fpt.extend(struct.pack("<I", len(frt)))
        for pg_off, target_off in per_page[pg]:
            frt.append(0x07)
            # Target flag 0x10 selects a 32-bit target offset; 16-bit is the usual form.
            if target_off > 0xFFFF:
                frt.append(0x10)
                frt.extend(struct.pack("<h", pg_off))
                frt.append(1)
                frt.extend(struct.pack("<I", target_off))
            else:
                frt.append(0x00)
                frt.extend(struct.pack("<h", pg_off))
                frt.append(1)
                frt.extend(struct.pack("<H", target_off))
    fpt.extend(struct.pack("<I", len(frt)))

    imt = b""
    ipt = b"\x00"

    off_obj = le_hdr_size
    off_opt = off_obj + len(obj_table)
    off_rnt = off_opt + len(opt)
    off_et  = off_rnt + len(rnt)
    off_fpt = off_et + len(et)
    off_frt = off_fpt + len(fpt)
    off_imt = off_frt + len(frt)
    off_ipt = off_imt + len(imt)
    loader_end = off_ipt + len(ipt)

    loader_size = off_fpt - off_obj
    fixup_size  = loader_end - off_fpt

    nrnt = bytearray()
    db = desc.encode("ascii")
    nrnt.append(len(db))
    nrnt.extend(db)
    nrnt.extend(struct.pack("<H", 0))
    # Win95 locates the DDB through the non-resident export <module>_DDB, ordinal 1.
    ddb_name = (mod_name + "_DDB").encode("ascii")
    nrnt.append(len(ddb_name))
    nrnt.extend(ddb_name)
    nrnt.extend(struct.pack("<H", 1))
    nrnt.append(0)

    nrnt_file_off = le_base + loader_end
    data_pages_off = ((nrnt_file_off + len(nrnt) + PAGE_SIZE - 1) // PAGE_SIZE) * PAGE_SIZE

    le = bytearray(le_hdr_size)
    le[0:2] = b"LE"
    le[2] = 0
    le[3] = 0
    struct.pack_into("<I", le, 0x04, 0)
    struct.pack_into("<H", le, 0x08, 0x0002)      # CPU: i386
    struct.pack_into("<H", le, 0x0A, 0x0004)      # OS: Windows 386 (VxD)
    struct.pack_into("<I", le, 0x0C, 0)
    struct.pack_into("<I", le, 0x10, LE_FLAGS_DYNAMIC_VXD)
    struct.pack_into("<I", le, 0x14, num_pages)
    struct.pack_into("<I", le, 0x28, PAGE_SIZE)
    struct.pack_into("<I", le, 0x2C, last_page_sz)
    struct.pack_into("<I", le, 0x30, fixup_size)
    struct.pack_into("<I", le, 0x38, loader_size)
    struct.pack_into("<I", le, 0x40, off_obj)
    struct.pack_into("<I", le, 0x44, 1)
    struct.pack_into("<I", le, 0x48, off_opt)
    struct.pack_into("<I", le, 0x58, off_rnt)
    struct.pack_into("<I", le, 0x5C, off_et)
    struct.pack_into("<I", le, 0x68, off_fpt)
    struct.pack_into("<I", le, 0x6C, off_frt)
    struct.pack_into("<I", le, 0x70, off_imt)
    struct.pack_into("<I", le, 0x74, 0)
    struct.pack_into("<I", le, 0x78, off_ipt)
    struct.pack_into("<I", le, 0x80, data_pages_off)
    struct.pack_into("<I", le, 0x88, nrnt_file_off)
    struct.pack_into("<I", le, 0x8C, len(nrnt))
    struct.pack_into("<I", le, 0x84, num_pages)      # preload page count
    struct.pack_into("<I", le, 0xB8, 0)               # no version resource
    # The LE header repeats the DDB's device ID and DDK version.
    struct.pack_into("<H", le, 0xC0, struct.unpack_from("<H", code, DDB_DEVICE_ID)[0])
    struct.pack_into("<H", le, 0xC2, struct.unpack_from("<H", code, DDB_SDK_VERSION)[0])

    out = bytearray()
    out.extend(mz)
    out.extend(le)
    out.extend(obj_table)
    out.extend(opt)
    out.extend(rnt)
    out.extend(et)
    out.extend(fpt)
    out.extend(frt)
    out.extend(imt)
    out.extend(ipt)
    out.extend(nrnt)
    if len(out) < data_pages_off:
        out.extend(b"\x00" * (data_pages_off - len(out)))
    out.extend(code)
    return bytes(out)


def _check(cond: bool, message: str) -> None:
    if not cond:
        raise ValueError(f"Invalid LE VxD: {message}")


def _read_names(data: bytes, pos: int) -> list:
    names = []
    while data[pos]:
        n = data[pos]
        names.append((data[pos + 1:pos + 1 + n], struct.unpack_from("<H", data, pos + 1 + n)[0]))
        pos += n + 3
    return names


def _read_fixups(data: bytes, le_off: int, num_pages: int) -> dict:
    """Decode the fixup records le_pack writes into {(page_index, source_offset): target_offset}."""
    fpt, frt = struct.unpack_from("<II", data, le_off + 0x68)
    bounds = struct.unpack_from(f"<{num_pages + 1}I", data, le_off + fpt)
    fixups = {}
    for pg in range(num_pages):
        pos, end = (le_off + frt + b for b in bounds[pg:pg + 2])
        while pos < end:
            src_type, flags, src_off, obj = struct.unpack_from("<BBhB", data, pos)
            _check(src_type == 0x07 and flags in (0x00, 0x10) and obj == 1,
                   f"unexpected fixup type=0x{src_type:X} flags=0x{flags:X} object={obj}")
            fmt = "<I" if flags & 0x10 else "<H"
            fixups[(pg, src_off)] = struct.unpack_from(fmt, data, pos + 5)[0]
            pos += 5 + struct.calcsize(fmt)
        _check(pos == end, f"fixup records of page {pg + 1} overrun the page table")
    return fixups


def verify_le_vxd_bytes(data: bytes, mod_name: str = "LANDISC") -> dict:
    """Raise ValueError unless data is a VxD that the Windows 95 loaders should accept."""
    _check(data[0:2] == b"MZ", "missing MZ signature")
    le_off = struct.unpack_from("<I", data, 0x3C)[0]
    _check(data[le_off:le_off + 2] == b"LE", "missing LE signature")

    def u32(off):
        return struct.unpack_from("<I", data, le_off + off)[0]

    cpu, os_type = struct.unpack_from("<HH", data, le_off + 0x08)
    _check(cpu == 2 and os_type == 4, f"cpu={cpu} os={os_type}, expected 2/4")
    _check(u32(0x10) == LE_FLAGS_DYNAMIC_VXD, f"module flags 0x{u32(0x10):08X} are not a dynamic VxD")
    num_pages, data_off = u32(0x14), u32(0x80)
    _check(u32(0x28) == PAGE_SIZE and u32(0x44) == 1, "expected 4096-byte pages and one object")
    obj_size, _, obj_flags, first_page, obj_pages, _ = struct.unpack_from("<6I", data, le_off + u32(0x40))
    _check(obj_flags == LE_OBJ_FLAGS, f"object flags 0x{obj_flags:X}")
    _check(first_page == 1 and obj_pages == num_pages and u32(0x84) == num_pages, "page counts disagree")
    _check((num_pages - 1) * PAGE_SIZE + u32(0x2C) == obj_size and len(data) == data_off + obj_size,
           "object size does not match the page data")

    entry = le_off + u32(0x5C)
    bundle = struct.unpack_from("<BBHBIB", data, entry)
    _check(bundle == (1, 3, 1, 3, 0, 0), "ordinal 1 is not an exported 32-bit entry at object 1 offset 0")
    _check(_read_names(data, le_off + u32(0x58)) == [(mod_name.encode("ascii"), 0)], "resident module name")
    ddb_export = ((mod_name + "_DDB").encode("ascii"), 1)
    _check(ddb_export in _read_names(data, u32(0x88))[1:], f"{mod_name}_DDB is not exported as ordinal 1")

    ddb = data[data_off:data_off + DDB_SIZE]
    sdk_ver, device_id = struct.unpack_from("<HH", ddb, DDB_SDK_VERSION)
    _check(sdk_ver == WIN95_DDK_VERSION, f"DDB_SDK_Version 0x{sdk_ver:04X}, expected 0x{WIN95_DDK_VERSION:04X}")
    _check(device_id == 0, f"DDB_Req_Device_Number 0x{device_id:04X}, expected 0")
    _check(struct.unpack_from("<HH", data, le_off + 0xC0) == (device_id, sdk_ver),
           "LE header device ID / DDK version differ from the DDB")
    _check(struct.unpack_from("<H", ddb, DDB_FLAGS)[0] == 0, "DDB_Flags must start at 0")
    name = ddb[DDB_NAME:DDB_NAME + 8]
    _check(name == mod_name.encode("ascii").ljust(8), f"DDB_Name {name!r}")
    _check(struct.unpack_from("<I", ddb, DDB_INIT_ORDER)[0] == UNDEFINED_INIT_ORDER, "DDB_Init_Order")
    _check(struct.unpack_from("<I", ddb, DDB_SIZE_FIELD)[0] == DDB_SIZE, "DDB_Size")
    for off, tag in DDB_TAGS:
        _check(struct.unpack_from("<I", ddb, off)[0] == tag, f"DDB tag at +0x{off:02X}")

    fixups = _read_fixups(data, le_off, num_pages)
    for (pg, src_off), target in fixups.items():
        _check(target < obj_size, f"fixup target 0x{target:X} is outside the object")
        if src_off > PAGE_SIZE - 4:
            _check(fixups.get((pg + 1, src_off - PAGE_SIZE)) == target,
                   f"fixup crossing out of page {pg + 1} has no record in page {pg + 2}")
    ctrl_proc = struct.unpack_from("<I", ddb, DDB_CONTROL_PROC)[0]
    _check(DDB_SIZE <= ctrl_proc < obj_size and fixups.get((0, DDB_CONTROL_PROC)) == ctrl_proc,
           f"DDB_Control_Proc 0x{ctrl_proc:X} is outside the object or has no fixup")
    return {"pages": num_pages, "data_off": data_off, "sdk": sdk_ver, "ctrl": ctrl_proc, "fixups": len(fixups)}


def verify_le_vxd(path: str) -> None:
    with open(path, "rb") as f:
        info = verify_le_vxd_bytes(f.read())
    print(f"{path}: verified LE VxD (pages={info['pages']}, data_off=0x{info['data_off']:X}, "
          f"DDB='LANDISC ', sdk=0x{info['sdk']:04X}, ctrl=0x{info['ctrl']:X}, fixups={info['fixups']})")


def main() -> int:
    if len(sys.argv) in (2, 3) and sys.argv[1] == "--verify":
        built = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "LANDISC.VXD")
        path = sys.argv[2] if len(sys.argv) == 3 else os.path.normpath(built)
        try:
            verify_le_vxd(path)
        except FileNotFoundError:
            print(f"{path}: not found; build it with make first", file=sys.stderr)
            return 1
        return 0
    if len(sys.argv) != 3:
        print(f"Usage: {sys.argv[0]} <input.pe> <output.vxd> | --verify [file.vxd]", file=sys.stderr)
        return 2
    with open(sys.argv[1], "rb") as f:
        pe = f.read()
    code, fixups = parse_pe_vxd_image(pe)
    vxd = build_le_vxd(code, fixups)
    with open(sys.argv[2], "wb") as f:
        f.write(vxd)
    verify_le_vxd(sys.argv[2])
    return 0


if __name__ == "__main__":
    sys.exit(main())
