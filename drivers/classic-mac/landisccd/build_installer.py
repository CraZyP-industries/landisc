#!/usr/bin/env python3
"""Build and package the experimental 68k LanDiscCD driver with Retro68.

Usage: build_installer.py OUTDIR SERVER_IPV4 [PORT] [SLOT]
Run inside a Retro68 environment with python3 available.
"""
import ipaddress
import os
import struct
import subprocess
import sys
from pathlib import Path

SRC = Path(__file__).resolve().parent


def run(*args, cwd=None):
    subprocess.run([str(a) for a in args], cwd=cwd, check=True)


def relocations(elf_path, image_len):
    elf = Path(elf_path).read_bytes()
    if elf[:6] != b"\x7fELF\x01\x02":
        raise SystemExit("expected a big-endian ELF32 driver")
    shoff, = struct.unpack_from(">I", elf, 32)
    shentsize, shnum, shstrndx = struct.unpack_from(">HHH", elf, 46)
    keys = ("name", "type", "flags", "addr", "off", "size", "link", "info", "align", "entsize")
    secs = [dict(zip(keys, struct.unpack_from(">IIIIIIIIII", elf, shoff + i * shentsize)))
            for i in range(shnum)]
    strings = secs[shstrndx]

    def name(sec):
        p = strings["off"] + sec["name"]
        return elf[p:elf.index(b"\0", p)].decode()

    for sec in secs:
        if sec["flags"] & 2 and sec["size"] and name(sec) not in (".text", ".rodata"):
            raise SystemExit("driver has unsupported allocated section " + name(sec))
    offsets = set()
    for sec in secs:
        if sec["type"] not in (4, 9):  # SHT_RELA, SHT_REL
            continue
        target = secs[sec["info"]]
        if not target["flags"] & 2:
            continue
        if sec["type"] == 9:
            raise SystemExit("unsupported REL relocation section")
        for k in range(sec["size"] // 12):
            off, info, _ = struct.unpack_from(">IIi", elf, sec["off"] + 12 * k)
            typ = info & 0xFF
            if typ == 1:  # R_68K_32
                if off + 4 > image_len:
                    raise SystemExit("relocation outside driver image: %#x" % off)
                offsets.add(off)
            elif typ not in (0, 4, 5):  # R_68K_NONE, R_68K_PC32, R_68K_PC16
                raise SystemExit("unsupported relocation type %d at %#x" % (typ, off))
    ordered = sorted(offsets)
    return b"LDCR" + struct.pack(">I", len(ordered)) + b"".join(
        struct.pack(">I", o) for o in ordered)


def macbinary(name, rsrc):
    nb = name.encode("mac_roman")
    hdr = bytearray(128)
    hdr[1] = len(nb)
    hdr[2:2 + len(nb)] = nb
    hdr[65:69] = b"APPL"
    hdr[69:73] = b"LnCD"
    hdr[87:91] = struct.pack(">I", len(rsrc))
    hdr[122] = hdr[123] = 129
    crc = 0
    for b in hdr[:124]:
        crc ^= b << 8
        for _ in range(8):
            crc = (((crc << 1) ^ 0x1021) & 0xFFFF) if crc & 0x8000 else ((crc << 1) & 0xFFFF)
    hdr[124:126] = struct.pack(">H", crc)
    return bytes(hdr) + rsrc + b"\0" * ((-len(rsrc)) % 128)


def main():
    if len(sys.argv) not in (3, 4, 5):
        raise SystemExit("usage: build_installer.py OUTDIR SERVER_IPV4 [PORT] [SLOT]")
    out = Path(sys.argv[1]).resolve()
    ip = ipaddress.IPv4Address(sys.argv[2]).packed
    port = int(sys.argv[3]) if len(sys.argv) > 3 else 2002
    slot = (sys.argv[4] if len(sys.argv) > 4 else "disc1").encode("ascii")
    if not 1 <= port <= 65535 or not 1 <= len(slot) < 64 or b"\0" in slot:
        raise SystemExit("invalid port or slot name")
    if out == SRC:
        raise SystemExit("use a separate output directory")
    out.mkdir(parents=True, exist_ok=True)

    tc = Path(os.environ.get("RETRO68", "/opt/Retro68")) / "toolchain"
    bindir = tc / "bin"
    env_path = str(bindir) + os.pathsep + os.environ.get("PATH", "")
    os.environ["PATH"] = env_path
    cc = "m68k-apple-macos-gcc"
    flags = ["-mcpu=68020", "-msoft-float", "-O2", "-Wall"]
    objs = []
    for f in ("drvr_header.s", "drvr_main.c", "cd_core.c", "nd_proto.c", "udp_ot.c", "udp_mactcp.c"):
        obj = out / (Path(f).stem + ".o")
        run(cc, *flags, "-I", SRC, "-c", SRC / f, "-o", obj)
        objs.append(obj)

    ld = tc / "m68k-apple-macos" / "bin" / "ld.real"
    if not ld.exists():
        found = subprocess.check_output([cc, "-print-prog-name=ld.real"], text=True).strip()
        ld = Path(found)
    gcclib = subprocess.check_output([cc, "-mcpu=68020", "-msoft-float", "-print-file-name=libgcc.a"], text=True).strip()
    elf = out / "driver.elf"
    run(ld, "--emit-relocs", "-e", "_drvr_start", "-Ttext=0", "-L" + str(Path(gcclib).parent),
        "-o", elf, *objs, "--start-group", "-lc", "-lgcc", "-lInterface", "--end-group")
    undefined = subprocess.check_output(["m68k-apple-macos-nm", "-u", str(elf)], text=True).strip()
    if undefined:
        raise SystemExit("undefined driver symbols:\n" + undefined)
    image = out / "LanDiscCD.drvr"
    run("m68k-apple-macos-objcopy", "-O", "binary", "-j", ".text", "-j", ".rodata", elf, image)
    reloc = relocations(elf, image.stat().st_size)
    (out / "reloc.bin").write_bytes(reloc)
    (out / "ldcf.bin").write_bytes(ip + struct.pack(">HB", port, len(slot)) + slot)

    for p in (out / "install.elf", out / ".rsrc" / "install.elf"):
        if p.exists():
            p.unlink()
    run(cc, *flags, "-I", SRC, "-o", "install.elf", SRC / "install_main.c", cwd=out)
    (out / "extra.r").write_text(
        "data 'DRVR' (128, \"LanDiscCD\") { $$Read(\"LanDiscCD.drvr\") };\n"
        "data 'LCRL' (128) { $$Read(\"reloc.bin\") };\n"
        "data 'LDCF' (128) { $$Read(\"ldcf.bin\") };\n")
    run("Rez", "--append", "extra.r", "-o", "install.elf", cwd=out)
    rsrc = (out / ".rsrc" / "install.elf").read_bytes()
    package = out / "LanDiscCD-Install.bin"
    package.write_bytes(macbinary("LanDiscCD Install", rsrc))
    print("wrote", package)


if __name__ == "__main__":
    main()
