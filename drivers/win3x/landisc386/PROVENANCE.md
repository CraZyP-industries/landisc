# Provenance

`LANDISC.386`, `WIN386CK.COM`, `le386_pack.py`, and `test_win386.c` are
original, clean-room MIT-licensed implementations written for CraZyP LanDisc.

- Zero Microsoft DDK headers, libraries, linkers, or binary fragments are used
  or committed.
- No Microsoft VxDs or OS binaries were disassembled.
- All Windows 3.1 LE header fields, DDB offsets (`DDB_SDK_Version = 0x030A`),
  VMM service ordinals, and MSCDEX `INT 2Fh AX=15xxh` interfaces are
  implemented from public specifications.
- Built exclusively with free toolchains (`i686-w64-mingw32-gcc`/`ld`, GNU
  `as`/`ld`, `gcc`, and Python 3).
