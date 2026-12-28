# LANDRV.SYS — Clean-Room MIT MS-DOS CD-ROM Driver for LanDisc

`LANDRV.SYS` is a tiny, clean-room, MIT-licensed MS-DOS character CD-ROM device driver (`0xC800`) for LanDisc, compatible with `SHSUCDX` and `MSCDEX`.

## Features

- Strict 8086/8088 assembly (built with Open Watcom 2.0 `wasm -0` + `wlink`).
- Tiny footprint: **7,012 bytes** on disk, **6,160 bytes (6 KB)** resident, and **0 KB** conventional memory under `DEVICEHIGH`.
- Lazy Crynwr packet driver binding on first disc access (load in `CONFIG.SYS`, load packet driver later in `AUTOEXEC.BAT`).
- Built-in ARP (2-entry cache + ARP reply), IPv4, UDP, and NetDrive v3 optical client (port 2002).
- Interrupt-safe wait loops (`STI` + BIOS tick counter `0040:006C` timeouts and bounded retries) — never hangs if the server is unreachable.
- Cooked 2048-byte sector reads split into two 1024-byte NetDrive reads so nothing fragments past the 1500-byte Ethernet MTU.
- Optional NetDrive `op 9` Media Status generation-counter checks on LanDisc `v0.4.0+`, with automatic fallback to single-block PVD probe reads on `v0.3.0` servers.
- Private IOCTL control interface (`E0h`–`E3h`) via `INT 2Fh AX=1510h` for `LANDISC.EXE` runtime drive control.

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

## Companion CLI (`LANDISC.EXE`)

`LANDISC.EXE` (in `clients/dos/`) communicates with `LANDRV.SYS` through `INT 2Fh AX=1510h` using private IOCTL subfunctions `E0h`–`E3h`:

| Command | IOCTL | Description |
|---|---|---|
| `LANDISC DRIVE` | Input `E0h` (32 B) | Show driver version, server IP, slot, session, generation, media state, packet interrupt, and `op 9` status |
| `LANDISC ATTACH <slot>` | Output `E1h` (17 B) | Disconnect and attach the drive to another slot at runtime |
| `LANDISC DETACH` | Output `E2h` (1 B) | Disconnect and mark the drive empty |
| `LANDISC REFRESH` | Output `E3h` (1 B) | Force an immediate media status check and invalidate redirector cache |

## Building

Requires Open Watcom 2.0 (`wasm` and `wlink`):

```sh
export WATCOM=/opt/watcom
export PATH="/opt/watcom/binl64:$PATH"
make
```

## Automated QEMU Test Harness

`test-qemu.sh` boots FreeDOS 1.3 in `qemu-system-i386` (user-mode networking, no root required) against a local `landiscd` built from this repository and runs 8 end-to-end checks: `DEVICEHIGH` / `MEM /C` 0 KB conventional RAM, `DIR D:` + `TYPE`, `LANDISC DRIVE`, live hot-swap + `LANDISC REFRESH`, eject + reload recovery, `LANDISC DETACH` + `ATTACH`, server-down timeout + reconnect, and `v0.3.0` `op 9` fallback.

Requirements: `qemu-system-i386`, `mtools`, `python3`, `go`, `genisoimage`/`mkisofs`/`xorriso`, built `LANDRV.SYS` and `LANDISC.EXE`, and a bootable FreeDOS 1.3+ floppy image containing `HIMEMX.EXE`, `JEMM386.EXE`, `MEM.EXE`, `NE2000.COM`, and `SHSUCDX.COM`.

```sh
FREEDOS_IMG=/path/to/freedos-boot.img \
  ./test-qemu.sh --landrv ./LANDRV.SYS --landisc ../../../clients/dos/LANDISC.EXE
```

## License

MIT License — Copyright (c) 2026 CraZyP Industries LLC.
