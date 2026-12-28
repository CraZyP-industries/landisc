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

`test-qemu.sh` boots FreeDOS 1.3 in `qemu-system-i386` (user-mode networking, no root required) against a local `landiscd` built from this repository and runs these end-to-end checks: `DEVICEHIGH` / `MEM /C` 0 KB conventional RAM, `DIR D:` + `TYPE`, a multi-sector file in a subdirectory, `LANDISC DRIVE`, live hot-swap + `LANDISC REFRESH`, the same multi-sector subdirectory read after the hot-swap, eject + reload recovery, `LANDISC DETACH` + `ATTACH`, server-down timeout + reconnect, and `v0.3.0` `op 9` fallback.

The multi-sector check copies `D:\SUBDIR\MULTI.TXT` to the floppy and compares size and SHA-256 on the host. The ALPHA copy is 19,500 bytes (300 lines) and the BETA copy is 19,200 bytes. Both span more than four 2048-byte CD sectors, so the read uses Read Long (`cmd 128`) with more than one sector and walks into a subdirectory.

Requirements: `qemu-system-i386`, `mtools`, `python3`, `go`, `genisoimage`/`mkisofs`/`xorriso`, built `LANDRV.SYS` and `LANDISC.EXE`, and a bootable FreeDOS 1.3+ floppy image containing `HIMEMX.EXE`, `JEMM386.EXE`, `MEM.EXE`, `NE2000.COM`, and `SHSUCDX.COM`. The PCnet run also needs AMD `PCNTPK.COM`, which is not included in this repository.

```sh
export WATCOM=/opt/watcom
export PATH="/opt/watcom/binl64:$PATH"
make -C drivers/dos/landrv
make -C clients/dos

cd drivers/dos/landrv
FREEDOS_IMG=/path/to/freedos-boot.img \
  ./test-qemu.sh --landrv ./LANDRV.SYS --landisc ../../../clients/dos/LANDISC.EXE

FREEDOS_IMG=/path/to/freedos-boot.img \
  ./test-qemu.sh --nic pcnet --pcntpk /path/to/PCNTPK.COM \
  --landrv ./LANDRV.SYS --landisc ../../../clients/dos/LANDISC.EXE
```

## Compatibility matrix

Live results are from FreeDOS 1.3 in QEMU with `SHSUCDX 3.08`, `HIMEMX`, and `JEMM386` (`DEVICEHIGH`).

| System / extender | Result | Notes |
|---|---|---|
| FreeDOS 1.3 + NE2000 (`ne2k_isa` + `NE2000.COM`) + `SHSUCDX 3.08` | Passed | All checks passed, including both multi-sector subdirectory reads. `LANDRV.SYS` resident size 6,160 bytes, 0 KB conventional under `DEVICEHIGH`. |
| FreeDOS 1.3 + AMD PCnet (`pcnet` + `PCNTPK.COM` 3.10) + `SHSUCDX 3.08` | Passed | Same checks passed, including both multi-sector subdirectory reads. |
| `JEMM386` / `DEVICEHIGH` | Passed | `MEM /C` showed `LANDRV` in upper memory with 0 KB conventional. |
| LanDisc v0.3.0 server (`op 9` rejected) | Passed | Driver fell back to the probe read, and a hot-swap still refreshed. |
| MS-DOS 6.22 + Microsoft `MSCDEX` 2.23 | Not tested | No live run. See the audit notes below. |
| MS-DOS 5.0 + Microsoft `MSCDEX` 2.21 | Not tested – no image | No image was available for a live run. |
| PC DOS 7 / PC DOS 2000 | Not tested – no image | No image was available for a live run. |
| DR-DOS / Novell DOS 7 + `NWCDEX` | Not tested – no image | No image was available for a live run. |
| Windows 3.1, 386 enhanced mode | Not tested | No installed Windows 3.1 image was available for a live run. See the audit notes below. |
| Windows for Workgroups 3.11, 386 enhanced mode | Not tested | Install floppies exist in the archive, but they could not be copied for a live run. 32-bit file access was not tested. |
| Windows 95, real-mode boot then MS-DOS compatibility mode | Not tested – no image | No image was available for a live run. |
| Windows 98, real-mode boot then MS-DOS compatibility mode | Not tested | A Windows 98 SE install ISO exists in the archive, but it could not be copied for a live run. |
| NetWare DOS client stack (`LSL` + ODI MLID + `ODIPKT`) | Not tested | Not run. `ODIPKT` was not available for a live run. |

## MSCDEX 2.2x and Windows 3.1 audit

No live MS-DOS, `MSCDEX`, Windows 3.1, or Windows for Workgroups 3.11 run was done. `landrv.asm` was checked against the Microsoft CD-ROM device driver interface used by `MSCDEX` 2.2x:

- The device header is a character device with IOCTL and OPEN/CLOSE (`0xC800`). `INIT` returns the resident break address.
- `OPEN` and `CLOSE` keep a reference count. `CLOSE` does not go below zero.
- `INPUT FLUSH` (7), Read Long Prefetch (130), and Seek (131) return success.
- IOCTL Input supports the functions a data CD-ROM redirector needs: device header address (0), head location (1), device status (6), sector size (7), volume size (8), and media changed (9). Audio IOCTL functions return unknown command, which the driver spec allows when the function is not supported.
- IOCTL Output supports eject (0), door lock (1), reset (2), and close tray (5).
- Read Long (`cmd 128`) copies cooked 2048-byte sectors. The destination pointer is normalized before each 1024-byte copy, so a transfer that crosses a 64 KB boundary does not wrap inside the segment. Raw 2352-byte reads are deferred and return unknown command.
- A nested driver call is rejected with "Drive not ready". `MSCDEX` serializes requests, and Windows 3.1 enhanced mode uses `LANMAN10.386` only with `MSCDEX` versions before 2.2. The strategy routine still stores one request pointer, which is the normal DOS device-driver pattern.
- Packet driver receive callbacks run from the NIC interrupt. The wait loops keep interrupts enabled and use BIOS tick timeouts.

No edge-case bug was found in that audit, so `landrv.asm` was not changed. Real MS-DOS with `MSCDEX` 2.2x, Windows 3.1, and Windows for Workgroups 3.11 still need hardware or image testing.

## License

MIT License — Copyright (c) 2026 CraZyP Industries LLC.
