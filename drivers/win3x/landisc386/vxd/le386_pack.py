#!/usr/bin/env python3
"""
le386_pack.py - Clean-room Windows 3.1 / WfW 3.11 32-bit LE (.386) VxD Packer & Verifier

Reuses the PE-to-LE architecture of drivers/win9x/landisc/vxd/le_pack.py,
adapted for Windows 3.1 / WfW 3.11 386 Enhanced Mode conventions:
  - LE header e32_winver (0xB8) = 0x0000030A (Windows 3.10)
  - Windows 3.1 56-byte DDB (DDB_SDK_Version = 0x030A at +0x04,
    DDB_Req_Device_Number = 0x7C44 at +0x06, DDB_Name = "LANDISC " at +0x0C,
    DDB_Control_Proc at +0x18, DDB_V86_API_Proc at +0x1C, DDB_PM_API_Proc at +0x20)
  - Handles 32-bit fixups that straddle a 4096-byte page boundary per the LE spec.

License: MIT (CraZyP LanDisc)
"""

import struct
import sys

PAGE_SIZE = 4096
IMAGE_REL_BASED_HIGHLOW = 3
WIN31_SDK_VER = 0x030A
LANDISC_DEV_ID = 0x7C44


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


def build_le386_vxd(
    code: bytes,
    fixups: list,
    mod_name: str = "LANDISC",
    desc: str = "CraZyP LanDisc Win3.1 386 Enhanced Mode CD-ROM VxD",
) -> bytes:
    """Build a complete Windows 3.1 MZ + 32-bit Linear Executable (LE) .386 binary."""
    if len(code) < 0x38:
        raise ValueError("VxD image smaller than Windows 3.1 DDB (0x38 bytes)")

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

    # Object 1: READ|WRITE|EXEC|PRELOAD|RESIDENT|BIG(32-bit)
    obj_flags = 0x2047
    obj_table = struct.pack(
        "<IIIIII",
        len(code),
        0x00000000,
        obj_flags,
        1,
        num_pages,
        0,
    )

    opt = bytearray()
    for p in range(1, num_pages + 1):
        opt.extend(struct.pack(">HBB", (p >> 8) & 0xFFFF, p & 0xFF, 0x00))

    rnt = bytearray()
    mn = mod_name.encode("ascii")
    rnt.append(len(mn))
    rnt.extend(mn)
    rnt.extend(struct.pack("<H", 0))
    rnt.append(len(mn))
    rnt.extend(mn)
    rnt.extend(struct.pack("<H", 1))
    rnt.append(0)

    # Entry Table: ordinal 1 -> Object 1 offset 0 (DDB)
    et = bytearray()
    et.append(1)
    et.append(3)
    et.extend(struct.pack("<H", 1))
    et.append(0x01)
    et.extend(struct.pack("<I", 0))
    et.append(0)

    per_page = [[] for _ in range(num_pages)]
    for src_off, target_off in fixups:
        pg = src_off // PAGE_SIZE
        pg_off = src_off % PAGE_SIZE
        if pg < num_pages:
            per_page[pg].append((pg_off, target_off))
            # If 32-bit fixup straddles into the next page, add negative-offset record
            if pg_off > PAGE_SIZE - 4 and (pg + 1) < num_pages:
                per_page[pg + 1].append((pg_off - PAGE_SIZE, target_off))

    fpt = bytearray()
    frt = bytearray()
    for pg in range(num_pages):
        fpt.extend(struct.pack("<I", len(frt)))
        for pg_off, target_off in per_page[pg]:
            frt.append(0x07)  # 32-bit offset fixup
            frt.append(0x10)  # 32-bit target offset, internal reference
            frt.extend(struct.pack("<h", pg_off))
            frt.append(1)     # target object 1
            frt.extend(struct.pack("<I", target_off))
    fpt.extend(struct.pack("<I", len(frt)))

    imt = b""
    ipt = b"\x00"

    off_obj = le_hdr_size
    off_opt = off_obj + len(obj_table)
    off_rnt = off_opt + len(opt)
    off_et = off_rnt + len(rnt)
    off_fpt = off_et + len(et)
    off_frt = off_fpt + len(fpt)
    off_imt = off_frt + len(frt)
    off_ipt = off_imt + len(imt)
    loader_end = off_ipt + len(ipt)

    loader_size = off_fpt - off_obj
    fixup_size = loader_end - off_fpt

    nrnt = bytearray()
    db = desc.encode("ascii")
    nrnt.append(len(db))
    nrnt.extend(db)
    nrnt.extend(struct.pack("<H", 0))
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
    struct.pack_into("<I", le, 0x10, 0x00028000)  # Module flags: VirtualDeviceDriverModule (0x28000)
    struct.pack_into("<I", le, 0x14, num_pages)
    struct.pack_into("<I", le, 0x28, PAGE_SIZE)
    struct.pack_into("<I", le, 0x2C, last_page_sz)
    struct.pack_into("<I", le, 0x30, fixup_size)
    struct.pack_into("<I", le, 0x38, loader_size)
    struct.pack_into("<I", le, 0x40, off_obj)
    struct.pack_into("<I", le, 0x44, 1)
    struct.pack_into("<I", le, 0x48, off_opt)
    struct.pack_into("<I", le, 0x50, off_rnt)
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
    struct.pack_into("<I", le, 0xB8, 0)               # e32_winresoff (none)
    struct.pack_into("<I", le, 0xBC, 0)               # e32_winreslen (0)
    struct.pack_into("<H", le, 0xC0, LANDISC_DEV_ID)  # e32_devid
    struct.pack_into("<H", le, 0xC2, WIN31_SDK_VER)   # e32_ddkver (3.10)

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


def verify_le386_vxd(path: str) -> None:
    with open(path, "rb") as f:
        data = f.read()
    if data[0:2] != b"MZ":
        raise ValueError("Missing MZ signature")
    le_off = struct.unpack_from("<I", data, 0x3C)[0]
    if data[le_off:le_off + 2] != b"LE":
        raise ValueError("Missing LE signature")
    cpu, os_type = struct.unpack_from("<HH", data, le_off + 0x08)
    flags, num_pages = struct.unpack_from("<II", data, le_off + 0x10)
    data_off = struct.unpack_from("<I", data, le_off + 0x80)[0]
    le_dev_id, win_ver = struct.unpack_from("<HH", data, le_off + 0xC0)
    if cpu != 0x0002 or os_type != 0x0004 or (flags & 0x00038000) != 0x00028000:
        raise ValueError(f"Invalid LE VxD header fields: cpu={cpu} os={os_type} flags=0x{flags:X}")
    if le_dev_id != LANDISC_DEV_ID or win_ver != WIN31_SDK_VER:
        raise ValueError(f"Expected Win 3.1 LE dev_id=0x{LANDISC_DEV_ID:X} ddkver=0x{WIN31_SDK_VER:X}, got 0x{le_dev_id:X}/0x{win_ver:X}")

    ddb = data[data_off:data_off + 0x38]
    sdk_ver, dev_id = struct.unpack_from("<HH", ddb, 0x04)
    name = ddb[0x0C:0x14]
    ctrl_proc, v86_api, pm_api = struct.unpack_from("<III", ddb, 0x18)
    code_len = len(data) - data_off
    if sdk_ver != WIN31_SDK_VER or dev_id != LANDISC_DEV_ID or name != b"LANDISC ":
        raise ValueError(f"Invalid Win3.1 DDB: sdk=0x{sdk_ver:X} dev_id=0x{dev_id:X} name={name!r}")
    if ctrl_proc == 0 or ctrl_proc >= code_len or v86_api == 0 or pm_api == 0:
        raise ValueError(f"Invalid DDB entry offsets: ctrl=0x{ctrl_proc:X} v86=0x{v86_api:X} pm=0x{pm_api:X}")
    print(
        f"{path}: verified Win3.1 LE .386 VxD "
        f"(pages={num_pages}, size={len(data)}B, winver=0x{win_ver:X}, "
        f"DDB='LANDISC ', id=0x{dev_id:X}, ctrl=0x{ctrl_proc:X}, v86=0x{v86_api:X}, pm=0x{pm_api:X})"
    )


def main() -> int:
    if len(sys.argv) == 3 and sys.argv[1] == "--verify":
        verify_le386_vxd(sys.argv[2])
        return 0
    if len(sys.argv) != 3:
        print(f"Usage: {sys.argv[0]} <input.pe> <output.386> | --verify <file.386>", file=sys.stderr)
        return 2
    with open(sys.argv[1], "rb") as f:
        pe = f.read()
    code, fixups = parse_pe_vxd_image(pe)
    vxd = build_le386_vxd(code, fixups)
    with open(sys.argv[2], "wb") as f:
        f.write(vxd)
    verify_le386_vxd(sys.argv[2])
    return 0


if __name__ == "__main__":
    sys.exit(main())
