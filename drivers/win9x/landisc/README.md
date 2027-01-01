# LanDisc Native Windows 95 / 98 / ME CD-ROM Driver

Clean-room MIT Windows 95/98/ME 32-bit Linear Executable (`LE`) VxD / IOS Port Driver (`LANDISC.VXD` / `LANDISC.PDR`), Win32 9x user-mode RFC 3720 iSCSI bridge daemon (`landisc9x.exe`), and CLI control tool (`landisc9xctl.exe`).

**Status: in progress.** The VxD has not yet loaded on real Windows 95, and it does not register with the Windows I/O Supervisor yet, so no drive letter appears. Do not copy `LANDISC.PDR` to `IOSUBSYS` for now.

The goal is to give Windows 95, Windows 98 (FE/SE), and Windows ME a real 32-bit protected-mode CD-ROM drive backed by a LanDisc server slot over TCP port 3260 — preserving bad-EDC read errors (`03/11/05` -> `IORS_UNREC_ERROR`), raw 2352/2448-byte reads, subchannel data, full TOC, direct SCSI Pass-Through, and hot-swap media change detection.

See [`docs/windows-9x-driver.md`](../../../docs/windows-9x-driver.md) for the architecture design and [`PROVENANCE.md`](PROVENANCE.md) for clean-room sources.

## Build (Linux with Free MinGW-w64 + Python 3)

```bash
sudo apt-get install -y gcc-mingw-w64-i686 python3

# Cross-compile LANDISC.VXD, LANDISC.PDR, landisc9x.exe, and landisc9xctl.exe:
make -C drivers/win9x/landisc

# Check the LE structure and DDB of the built files:
make -C drivers/win9x/landisc verify

# Run Linux C99 unit & Ring-0 VxD state-machine tests:
make -C drivers/win9x/landisc test
```

## Installation & Usage on Windows 95 / 98 / ME

1. Copy `LANDISC.VXD` to `C:\WINDOWS\SYSTEM`, and `landisc9x.exe` + `landisc9xctl.exe` to `C:\LanDisc\`. No `device=` line in `SYSTEM.INI` is needed: `landisc9x.exe` loads the VxD itself. Do not use `LANDISC.INF` yet, because it also installs `LANDISC.PDR`.
2. Start `landisc9x.exe`.
3. Attach a LanDisc slot from a Command Prompt:

```bat
landisc9xctl slots 192.168.1.10
landisc9xctl attach 192.168.1.10 disc1 E:
landisc9xctl status
landisc9xctl refresh E:
landisc9xctl detach E:
```
