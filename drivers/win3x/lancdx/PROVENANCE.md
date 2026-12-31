# Provenance — LanDisc Windows 3.x / DOS MSCDEX Layer (`LANCDX.COM`)

`LANCDX.COM`, `WIN3XCHK.COM`, and the portable C99 ISO 9660 / MSCDEX / CD-ROM core are clean-room MIT-licensed implementations written from scratch for **CraZyP LanDisc**.

No Microsoft MSCDEX binaries, Microsoft DDK files, proprietary redirectors, or disassembled code were copied, linked, or consulted.

## Public Specifications Consulted

1. **Microsoft CD-ROM Extensions (MSCDEX) 2.25 Public Specification** & **Ralf Brown's Interrupt List (RBIL)**:
   - `INT 2Fh AX=1500h`–`1510h` register conventions and error codes.
   - CD-ROM device driver request header (`CMD 3` IOCTL Input subcommands `00h`–`0Eh`, `CMD 128` `READ LONG` cooked/raw modes, DOS driver status/error bits).
   - DOS List of Lists (`INT 21h AH=52h`) NUL device header chain traversal.
2. **ECMA-119 / ISO 9660**:
   - Primary Volume Descriptor (sector 16, `CD001`), Root Directory Record, directory record layout, and volume/path resolution.
3. **LanDisc `LANDRV.SYS` & NetDrive v3 Protocol** (`drivers/dos/landrv/`, `internal/netdrive/`):
   - Built directly on top of `LANDRV.SYS`'s `0xC800` device header, `op 9` media-generation checks, and private IOCTLs `E0h`–`E3h`.
4. **Free Toolchains**:
   - 16-bit x86 `.COM` binaries assembled with GNU `as` (`--32`, `.code16`) and linked with GNU `ld` (`-m elf_i386 --oformat binary -Ttext 0x100`).
   - Portable C99 core and tests compiled with `gcc`.
