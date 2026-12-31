# LanDisc Windows 3.x / DOS MSCDEX Replacement (`LANCDX.COM`)

Clean-room MIT 16-bit x86 MSCDEX 2.25 replacement and Windows 3.x-friendly CD-ROM layer built on top of `LANDRV.SYS` (`drivers/dos/landrv/`).

Gives DOS and Windows 3.1 / 3.11 a LanDisc CD-ROM drive letter (`INT 2Fh AX=1500h`–`1510h`, including `150Bh` `0xADAD` for Windows 3.1 `GetDriveType()` -> `DRIVE_CDROM`) without stock `MSCDEX.EXE`. Besides the MSCDEX API, it registers the chosen drive letter in the DOS Current Directory Structure and serves it through the DOS network redirector interface (`INT 2Fh AX=11xxh`) with its own ISO 9660 reader, so `DIR`, `COPY`, `TYPE` and Windows 3.x File Manager work with `LANCDX.COM` alone. It passes through damaged-sector read errors, raw 2352-byte reads, TOC, subchannel Q, and hot-swap media changes.

See [`docs/windows-3x-driver.md`](../../../docs/windows-3x-driver.md) and [`PROVENANCE.md`](PROVENANCE.md).

## Build (Linux with Free GNU `as`/`ld` + `gcc`)

```bash
make -C drivers/win3x/lancdx all
make -C drivers/win3x/lancdx test
```

## Usage on DOS + Windows 3.1 / 3.11

```dos
REM CONFIG.SYS
DEVICEHIGH=C:\LANDISC\LANDRV.SYS /D:LANDISC1 /S:192.168.1.50 /L:192.168.1.77 /I:0x60 /M:disc1

REM AUTOEXEC.BAT
LH C:\LANDISC\NE2000.COM 0x60 9 0x300
LH C:\LANDISC\LANCDX.COM /D:LANDISC1 /L:D
WIN
```

For standalone DOSBox / Windows 3.1 self-testing without a packet driver:

```dos
LANCDX /L:D /T
WIN3XCHK
```
