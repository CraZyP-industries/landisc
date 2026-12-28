# LANDRV.SYS — Clean-Room MIT MS-DOS CD-ROM Driver for LanDisc

`LANDRV.SYS` is a tiny, clean-room, MIT-licensed MS-DOS character CD-ROM device driver (`0xC800`) for LanDisc, compatible with `SHSUCDX` and `MSCDEX`.

## Features (Phase 1)

- Strict 8086/8088 assembly (built with Open Watcom 2.0 `wasm -0` + `wlink`).
- Lazy Crynwr packet driver binding on first disc access (load in `CONFIG.SYS`, load packet driver later in `AUTOEXEC.BAT`).
- Built-in ARP (2-entry cache + ARP reply), IPv4, UDP, and NetDrive v3 optical client (port 2002).
- Interrupt-safe wait loops (`STI` + BIOS tick counter `0040:006C` timeouts and bounded retries) — never hangs if the server is unreachable.
- Cooked 2048-byte sector reads split into two 1024-byte NetDrive reads so nothing fragments past the 1500-byte Ethernet MTU.
- Automatic hot-swap media-change detection (`IOCTL 9` + DOS error `0Fh`).
- Compatible with `DEVICEHIGH` for 0 KB conventional memory usage.

## Usage

```dos
REM CONFIG.SYS
DEVICEHIGH=C:\LANDISC\LANDRV.SYS /D:LANDISC1 /S:192.168.1.50 /L:192.168.1.77 /I:0x60 /M:disc1

REM AUTOEXEC.BAT
LH C:\LANDISC\NE2000.COM 0x60 9 0x300
LH C:\LANDISC\SHSUCDX.COM /D:LANDISC1 /L:D
```

### Options

| Option | Meaning | Default |
|---|---|---|
| `/D:name` | Device name for `SHSUCDX`/`MSCDEX` (up to 8 chars) | `LANDISC1` |
| `/S:a.b.c.d[:port]` | LanDisc server IPv4 address and optional UDP port | port `2002` |
| `/L:a.b.c.d[/nn]` | Local DOS machine IPv4 address and optional CIDR prefix | required (`/24`) |
| `/G:a.b.c.d` | Gateway IPv4 address (only if server is off-subnet) | none |
| `/I:0xNN` | Packet driver software interrupt | auto-scan `60h`–`80h` |
| `/M:slot` | LanDisc slot or image name | `disc1` |
| `/P:port` | Local UDP port | `19524` (`0x4C44`) |
| `/T:n` | BIOS ticks to wait per try (~18.2 ticks/s) | `9` (~0.5 s) |
| `/R:n` | Retries per request | `4` (~3 s total) |

## Building

Requires Open Watcom 2.0 (`wasm` and `wlink`):

```sh
export WATCOM=/opt/watcom
export PATH="/opt/watcom/binl64:$PATH"
make
```

## License

MIT License — Copyright (c) 2026 CraZyP Industries LLC.
