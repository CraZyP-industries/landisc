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

Live QEMU runs verify boot, `LANDISC DRIVE`, reading a root file (`D:\ALPHA.TXT`), reading a 300-line / 10-sector subdirectory file (`D:\SUBDIR\MULTI.TXT`), live server-side hot-swap to `BETA.ISO`, re-reading the multi-sector subdirectory file after hot-swap, and (on DOS runs) `LANDISC DETACH` + `LANDISC ATTACH`.

| System / extender | Result | Notes |
|---|---|---|
| FreeDOS 1.3 + NE2000 (`ne2k_isa` + `NE2000.COM`) + `SHSUCDX 3.08` | Passed | All 9 `test-qemu.sh` checks passed, including both multi-sector subdirectory reads. `LANDRV.SYS` resident size 6,160 bytes, 0 KB conventional under `DEVICEHIGH`. |
| FreeDOS 1.3 + AMD PCnet (`pcnet` + `PCNTPK.COM` 3.10) + `SHSUCDX 3.08` | Passed | Same 9 checks passed, including both multi-sector subdirectory reads. |
| `JEMM386` / `DEVICEHIGH` | Passed | `MEM /C` showed `LANDRV` in upper memory with 0 KB conventional. |
| LanDisc v0.3.0 server (`op 9` rejected) | Passed | Driver fell back to the probe read, and a hot-swap still refreshed. |
| MS-DOS 6.22 + Microsoft `MSCDEX` 2.23 | Passed | Live QEMU run passed: boot, `LANDISC DRIVE`, root and 300-line multi-sector subdir reads, hot-swap to `BETA.ISO`, and `DETACH`/`ATTACH`. |
| MS-DOS 5.0 + Microsoft `MSCDEX` 2.23 | Passed | Live QEMU run passed all checks using `MSCDEX` 2.23 (MS-DOS 5.0 retail floppies do not bundle `MSCDEX` 2.21). |
| IBM PC DOS 2000 (PC DOS 7.0 Rev 1) + `MSCDEX` 2.23 | Passed | Live QEMU run passed all checks, including multi-sector subdir reads, hot-swap, and `DETACH`/`ATTACH`. |
| Caldera DR-DOS 7.03 + `NWCDEX` | Passed | Live QEMU run passed all checks with DR-DOS 7.03's bundled `NWCDEX.EXE`, including hot-swap and `DETACH`/`ATTACH`. |
| Windows 3.1 (386 enhanced mode) on MS-DOS 6.22 + `MSCDEX` 2.23 | Passed | Live QEMU run inside Windows 3.1 (`WIN /3`, `windir=C:\WINDOWS` verified): root read, exact SHA-256 on 10-sector subdir file, live hot-swap, and post-swap SHA-256 all passed. |
| Windows for Workgroups 3.11 (386 enhanced mode, standard) | Passed | Live QEMU run inside WfW 3.11 (`WIN /3`): root read, exact SHA-256 on 10-sector subdir file, live hot-swap, and post-swap SHA-256 all passed. |
| Windows for Workgroups 3.11 (386 enhanced mode + 32-bit file access) | Passed | Live QEMU run with `IFSHLP.SYS`, `VFAT.386`, `VCACHE.386`, `IFSMGR.386`, and `VSHARE.386` enabled: exact SHA-256 before and after live hot-swap. |
| Windows 98 SE real-mode DOS 7.1 (`4.10.2222`) + `MSCDEX` 2.25 | Passed (real-mode) | Live QEMU run on the Win98 SE boot environment passed all DOS checks. See the separate row for the Windows 98 SE desktop test. |
| Windows 95 OSR2, GUI (MS-DOS compatibility mode) | Passed | Live QEMU run with the v0.4.0 driver, Crynwr NE2000 packet driver, and Windows' bundled MSCDEX 2.25. The LanDisc CD-ROM appeared in My Computer/Explorer as L:, a Win32 program read a root file and the 19,500-byte multi-sector subdir file with matching SHA-256 hashes, and System Properties > Performance reported that L: uses the MS-DOS compatibility mode file system. Hot-swapping was not tested on this desktop. |
| Windows 98 SE, GUI (MS-DOS compatibility mode) | Passed | Live QEMU run with the v0.4.0 driver, Crynwr NE2000 packet driver, and Windows' bundled MSCDEX 2.25. The LanDisc CD-ROM appeared in My Computer/Explorer as L:, a Win32 program read a root file and the 19,500-byte multi-sector subdir file with matching SHA-256 hashes, and System Properties > Performance reported that L: uses the MS-DOS compatibility mode file system. Hot-swapping was not tested on this desktop. The native Windows NE2000 adapter had to be disabled in Device Manager because it conflicted with the real-mode packet driver. |
| NetWare DOS client stack (`LSL` + ODI `NE2000.COM` + `ODIPKT` 3.0) | Passed | Live QEMU run on MS-DOS 6.22 + `MSCDEX` 2.23 over `LSL.COM`, Novell ODI `NE2000.COM` (`FRAME ETHERNET_II`), and `ODIPKT.COM 0 96` passed all checks. |

## Windows 95 and Windows 98 notes

Windows 95 OSR2 and Windows 98 SE can use `LANDRV.SYS` on the desktop through the bundled `MSCDEX`. Load `LANDRV.SYS` in `CONFIG.SYS`, then put these lines in `AUTOEXEC.BAT`:

```dos
LH C:\LANDISC\NE2000.COM 0x60 9 0x300
LH C:\WINDOWS\COMMAND\MSCDEX.EXE /D:LANDISC1 /L:L
```

Choose a drive letter that Windows has not assigned to a local CD-ROM, and set `LASTDRIVE` high enough to include it (for example, `LASTDRIVE=Z`). System Properties > Performance reports the LanDisc drive as using **MS-DOS compatibility mode**. This is expected for a real-mode CD-ROM driver.

On Windows 98 SE, Windows' native NE2000 driver took over the network card. L: still appeared, but Windows could not read the disc. Disabling that adapter under Device Manager > Network adapters fixed it. Doing so disables native Windows networking on that card, so use SMB if you need native Windows networking on the same card.

## MSCDEX 2.2x and Windows 3.x notes

`landrv.asm` was checked against the Microsoft CD-ROM device driver interface used by `MSCDEX` 2.2x and verified live on MS-DOS 5.0/6.22, PC DOS 2000, DR-DOS 7.03 (`NWCDEX`), Windows 3.1, and Windows for Workgroups 3.11 (with and without 32-bit file access):

- The device header is a character device with IOCTL and OPEN/CLOSE (`0xC800`). `INIT` returns the resident break address.
- `OPEN` and `CLOSE` keep a reference count; `CLOSE` does not go below zero.
- `INPUT FLUSH` (7), Read Long Prefetch (130), and Seek (131) return success.
- IOCTL Input supports device header address (0), head location (1), device status (6), sector size (7), volume size (8), and media changed (9). IOCTL Output supports eject (0), door lock (1), reset (2), and close tray (5).
- Read Long (`cmd 128`) copies cooked 2048-byte sectors and normalizes the destination pointer before each 1024-byte copy so transfers crossing a 64 KB boundary do not wrap. Raw 2352-byte reads are deferred and return unknown command.
- Live MS-DOS testing caught one controller bug in `clients/dos/landisc.c` (not in `landrv.asm`): `LANDISC.EXE` scanned `Z:\` down to `D:\` for the SMB control share before dispatching `DRIVE`/`ATTACH`/`DETACH`/`REFRESH`, which triggered MS-DOS `INT 24h` ("Abort, Retry, Fail?") when running `LANDISC ATTACH` after `LANDISC DETACH`. `LANDISC.EXE` now dispatches the `LANDRV.SYS` IOCTL commands before scanning drive letters.

## License

MIT License — Copyright (c) 2026 CraZyP Industries LLC.
