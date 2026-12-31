# Native Windows 3.x / DOS MSCDEX Replacement (`LANCDX.COM`)

Status: **Implemented (16-bit x86 TSR built with free GNU `as`/`ld`, C99 ISO 9660 / MSCDEX / raw-CD core tested on Linux + live Go NetDrive server, and live-tested in DOSBox-X on a copy of Windows 3.1)**

## 1. Building on `LANDRV.SYS`

LanDisc already provides `LANDRV.SYS` (`drivers/dos/landrv/landrv.asm`): a clean-room 6 KB 8086 MS-DOS character CD-ROM device driver (`0xC800`) that talks UDP/IPv4 NetDrive v3 (port 2002) over a Crynwr packet driver, handles `op 9` media-generation checks, and exposes private control IOCTLs `E0h`–`E3h`.

However, `LANDRV.SYS` is a low-level CD-ROM device driver and previously required stock Microsoft `MSCDEX.EXE` (or third-party `SHSUCDX`) to expose a DOS/Windows 3.1 drive letter and answer `INT 2Fh AX=15xxh`.

`LANCDX.COM` fills that layer with a clean-room MIT **MSCDEX 2.25 replacement & Windows 3.x-friendly CD-ROM redirector** that binds directly to `LANDRV.SYS` (no stock `MSCDEX.EXE` needed).

## 2. Architecture

```
Windows 3.1 / 3.11 (File Manager, GetDriveType -> DRIVE_CDROM, LANDISC16.EXE)
    |  DOS INT 21h / INT 2Fh AX=15xxh (1500h..1510h)
    v
LANCDX.COM (16-bit x86 TSR, ~1.5 KB resident, clean-room MSCDEX 2.25 layer)
    |  Walks DOS device chain to bind /D:LANDISC1
    |  Answers INT 2Fh AX=1500h, 1501h, 1505h, 1508h, 1509h, 150Bh (0xADAD),
    |  150Ch (v2.25), 150Dh, 150Eh, 1510h (direct device driver pass-through)
    |  Chains all other INT 2Fh calls (including Win 3.x 16xxh Enhanced Mode)
    v
LANDRV.SYS (drivers/dos/landrv, 0xC800 CD-ROM driver, UDP NetDrive v3 :2002)
    |  Crynwr Packet Driver (INT 60h..80h)
    v
LanDisc Server (internal/netdrive, UDP :2002)
```

### Key Capabilities

1. **Windows 3.1 / 3.11 Compatibility**:
   - `INT 2Fh AX=1500h` returns drive count and starting drive letter.
   - `INT 2Fh AX=150Bh` returns `BX=0xADAD, AX=1` for LanDisc's drive letter so Windows 3.1 `GetDriveType()` reports `DRIVE_CDROM` (5) and `LANDISC16.EXE` detects the drive automatically.
   - `INT 2Fh AX=150Ch` reports MSCDEX `2.25` (`BH=2, BL=25`).
   - Chains `INT 2Fh AX=16xxh` cleanly so Windows 3.1 / 3.11 386 Enhanced Mode startup and shutdown broadcasts pass through undisturbed.
2. **Damaged Sectors, Raw 2352-Byte Reads, TOC, Subchannel & Hot-Swap**:
   - `INT 2Fh AX=1508h` (Absolute Disk Read) and `1505h` (Read VTOC) forward `READ LONG` requests to the underlying CD-ROM driver and propagate `ERR_READ_FAULT` (`0Bh`) / `ERR_CRC` (`04h`) via `CF=1` so damaged sectors show up as real read errors.
   - `INT 2Fh AX=1510h` forwards arbitrary MSCDEX device driver request headers verbatim:
     - `READ LONG` (`CMD 128`) mode 0 (cooked 2048-byte) and mode 1 (raw 2352-byte)
     - `IOCTL Input` (`CMD 3`) subcommands `06h` (Device Status), `07h` (Sector Size cooked/raw), `08h` (Volume Size), `09h` (Media Changed -> `FFh` triggers ISO 9660 PVD/directory cache invalidation), `0Ah` (Audio Disc Info / TOC), `0Bh` (Audio Track Info), `0Ch` (Audio Q-Channel / Subchannel), `0Eh` (UPC/MCN), and `LANDRV.SYS` private `E0h`–`E3h`.
3. **Portable C99 ISO 9660 & MSCDEX Core (`drivers/win3x/lancdx/core/`)**:
   - Implements full ISO 9660 Primary Volume Descriptor parsing, path resolution, directory listing, file reading, bad-sector error propagation, raw 2352-byte / TOC / subchannel Q IOCTL handling, and media-change cache invalidation, tested in CI both standalone and live against LanDisc's Go `internal/netdrive.Server`.

## 3. Usage on DOS + Windows 3.1 / 3.11

```dos
REM CONFIG.SYS
DEVICEHIGH=C:\LANDISC\LANDRV.SYS /D:LANDISC1 /S:192.168.1.50 /L:192.168.1.77 /I:0x60 /M:disc1

REM AUTOEXEC.BAT
LH C:\LANDISC\NE2000.COM 0x60 9 0x300
LH C:\LANDISC\LANCDX.COM /D:LANDISC1 /L:D
WIN
```

### Self-Test Mode (`/T`)

Passing `/T` (e.g. `LANCDX.COM /L:D /T`) binds `LANCDX.COM` to its built-in clean-room CD-ROM stub device so `INT 2Fh AX=15xxh` and `WIN3XCHK.COM` can be verified in DOSBox / DOSBox-X without a Crynwr packet driver.

---

## 5. 386 Enhanced Mode VxD (`LANDISC.386`)

Status: **Implemented and live-tested in Windows 3.1 386 Enhanced Mode (`WIN /3`) over UDP NetDrive**

In Windows 3.1 and Windows for Workgroups 3.11 **386 Enhanced Mode**, Windows
runs protected-mode applications (File Manager, `LANDISC16.EXE`, games) in the
System VM alongside V86 DOS boxes. `LANDISC.386` (`drivers/win3x/landisc386/`)
is a clean-room MIT 32-bit Ring-0 Windows 3.1 LE VxD (`DDB_SDK_Version = 0x030A`,
OEM Device ID `0x7C44`, built with free `i686-w64-mingw32-gcc/ld` and
`le386_pack.py`) that virtualizes and serializes the real-mode `LANDRV.SYS` +
`MSCDEX`/`SHSUCDX`/`LANCDX.COM` stack across VMs:

- **Cross-VM Serialization**: Hooks V86 `INT 2Fh` (`Hook_V86_Int_Chain`) and
  serializes `AX=1500h..1510h` through VMM critical sections
  (`Begin_Critical_Section` / `End_Critical_Section`), preventing concurrent VMs
  from re-entering `LANDRV.SYS` or colliding on the Crynwr packet driver.
- **Protected-Mode `INT 2Fh 15xxh` Translation**: Installs a PM `INT 2Fh`
  callback (`Allocate_PM_Call_Back` + `Set_PM_Int_Vector`) that chains all
  non-MSCDEX calls untouched and translates PM `ES:BX` buffers (including nested
  `1510h` IOCTL and `READ LONG` cooked 2048-byte / raw 2352-byte transfers)
  through a 4 KB global V86 bounce buffer (`_Allocate_Global_V86_Data_Area`),
  preserving `CF` and error codes (`ERR_READ_FAULT` `0Bh`, `ERR_CRC` `04h`).
- **Per-VM Media-Change Coherence**: Tracks a global media-change epoch across
  up to 32 VMs so a hot-swap observed by one VM is still delivered once as
  `0xFF` (`MEDIA_CHANGED`) on `IOCTL 09h` in every other VM.
- **Diagnostic API**: Exposes `INT 2Fh AX=1684h, BX=0x7C44` for `WIN386CK.COM`
  to verify `LANDISC.386` status, bounce segment, epoch, and V86/PM/serialized
  call counters.

### Installation

1. Copy `LANDISC.386` to `C:\WINDOWS\SYSTEM\LANDISC.386`.
2. Add `device=LANDISC.386` under `[386Enh]` in `C:\WINDOWS\SYSTEM.INI`.
3. Start Windows in 386 Enhanced Mode (`WIN /3`) and run `WIN386CK.COM` in a
   DOS box to verify `LANDISC.386 ACTIVE`.
