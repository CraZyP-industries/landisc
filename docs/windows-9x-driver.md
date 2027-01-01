# Native Windows 95 / 98 / ME CD-ROM Driver Design

Status: **In progress. The VxD and Win32 tools build and pass their Linux tests, but the VxD has not yet loaded on real Windows 95.**

Not implemented yet: registration with the I/O Supervisor. `LANDISC.PDR` is a copy of `LANDISC.VXD`; it has no Driver Registration Packet (`DRP`), no `ILB`, and never calls `IOS_Register`, and `DDB_Reference_Data` (where IOS looks for the `DRP`) is 0. Windows therefore cannot show a CD-ROM drive letter through this driver yet, even once the VxD loads. Do not copy `LANDISC.PDR` to `IOSUBSYS` until that exists. The IOS behavior described below is the design, not the current state.

## 1. Goals

Give Windows 95, Windows 98 (FE/SE), and Windows Millennium Edition (ME) a real, protected-mode 32-bit CD-ROM drive backed by a LanDisc server slot over the network, without dropping to real-mode DOS `LANDRV.SYS` / `MSCDEX`.

The virtual drive must behave like a real SCSI/MMC-3 CD-ROM drive so both standard software and protected discs (such as SafeDisc) work naturally:

- 32-bit protected-mode reads via the Windows 9x I/O Supervisor (`IOS.VXD` / `CDFS.VXD` / `CDVSD.VXD`).
- Unreadable sectors (bad EDC/ECC in raw disc images) returned as real read errors (`CHECK CONDITION 03/11/05` -> `IORS_UNREC_ERROR`).
- Raw 2352-byte (and 2448-byte raw+subchannel) reads (`READ CD 0xBE`).
- Subchannel data (`READ SUB-CHANNEL 0x42`) and full Table of Contents (`READ TOC/PMA/ATIP 0x43` formats 0, 1, 2).
- Direct SCSI Pass-Through (`IOR_SCSI_PASS_THROUGH` / Win32 `IOCTL_SCSI_PASS_THROUGH*` / ASPI-compatible raw CDB pass-through) preserving exact SCSI status and 18-byte sense data.
- Media change / hot-swap detection (`TEST UNIT READY` / `UNIT ATTENTION 06/28/00` -> `IORS_MEDIA_CHANGED`, `02/3A/00` -> `IORS_VOL_NOT_PRESENT`).
- 100% clean-room MIT implementation, built exclusively with free tools (`i686-w64-mingw32-gcc` + clean-room Python 32-bit `LE` VxD packer — zero Microsoft DDK files).

## 2. Architecture Choice

### Why a Split IOS Port Driver / VxD + Win32 9x iSCSI Bridge?

Windows 95/98/ME has no Microsoft iSCSI Initiator, and implementing a full TCP/IP + RFC 3720 iSCSI stack inside a ring-0 VxD (via `VTDI.386` / `VIP.386`) is fragile across 95/98/ME Winsock 1.1 vs Winsock 2 updates and risks ring-0 crashes on network errors.

Instead, we use a clean two-layer architecture tailored specifically to Windows 9x:

1. **Ring 0 — `LANDISC.VXD` / `LANDISC.PDR` (32-bit Linear Executable `LE` VxD)**:
   - Standard Windows 9x Device Descriptor Block (`DDB`, `DDB_SDK_Version = 0x0400`, `DDB_Name = "LANDISC "`) exported as `LANDISC_DDB`, ordinal 1, in the non-resident name table.
   - Handles VMM system control messages (`DEVICE_INIT`, `SYS_DYNAMIC_DEVICE_INIT`, `SYS_DYNAMIC_DEVICE_EXIT`, `SYSTEM_EXIT`, and `W32_DEVICEIOCONTROL`).
   - (Planned) Registers as an IOS Port Driver (`DRP` / `AEP` / `DCB` / `IOP`) for up to 8 virtual CD-ROM units (`DCB_type_cdrom`, 2048-byte sectors, removable, read-only).
   - Translates IOS `IOR` requests (`IOR_READ`, `IOR_SCSI_PASS_THROUGH`, `IOR_GEN_IOCTL`, `IOR_COMPUTE_GEOM`, `IOR_MEDIA_CHECK`, `IOR_MEDIA_CHECK_RESET`) into standard SCSI CDBs and queues them to the user-mode bridge via `W32_DEVICEIOCONTROL` (`IOCTL_LANDISC9X_FETCH_REQUEST` / `IOCTL_LANDISC9X_COMPLETE_REQUEST`).
2. **Ring 3 — `landisc9x.exe` (Win32 95/98/ME Bridge Daemon) + `landisc9xctl.exe` (CLI)**:
   - Compiled for PE32 subsystem `4.00` (`-DWINVER=0x0400`) with zero NT-only APIs (no SCM, no `CreateNamedPipe` server — Windows 9x cannot create named pipe servers, so `landisc9x.exe` and `landisc9xctl.exe` communicate over a local TCP loopback socket on `127.0.0.1:2095`).
   - Opens `\\.\LANDISC.VXD` via `CreateFileA` (dynamically loading the VxD if not already loaded by `IOS`) and runs one worker thread per attached unit.
   - Speaks standard **RFC 3720 iSCSI** over Winsock directly to LanDisc's existing TCP port 3260 — requiring **zero server changes** and inheriting full raw-disc, bad-EDC, subchannel, TOC, and `UNIT ATTENTION` fidelity.

### Data Flow

```
Windows 95/98/ME App / CDFS.VXD / CDVSD.VXD / Protected Disc Check
    |  IOS IOP/IOR (IOR_READ, IOR_SCSI_PASS_THROUGH, IOR_GEN_IOCTL, IOR_MEDIA_CHECK)
    v
LANDISC.PDR / LANDISC.VXD (Ring 0, 32-bit LE VxD)
    |  Translates IOR to SCSI CDB (or passes raw CDB verbatim)
    |  Exposes pending request via W32_DEVICEIOCONTROL
    v
landisc9x.exe (Ring 3 Win32 9x Daemon, Winsock)
    |  IOCTL_LANDISC9X_FETCH_REQUEST -> RFC 3720 SCSI Command PDU (TCP :3260)
    |  Receives Data-In + SCSI Response (Status + 18-byte Sense)
    |  IOCTL_LANDISC9X_COMPLETE_REQUEST -> completes IOP with mapped IORS_* status
    v
LanDisc Server (internal/iscsi, TCP :3260)
```

## 3. IOS IOR and SCSI Sense Mapping

| Windows 9x IOS Request | SCSI CDB Sent to LanDisc | Result / Error Handling |
|---|---|---|
| `IOR_READ` (0x0000) | `READ(10)` (`0x28`), 2048-byte sectors | Data copied to IOR buffer; `03/11/05` -> `IORS_UNREC_ERROR` |
| `IOR_SCSI_PASS_THROUGH` (0x0013) | Raw CDB (up to 16 bytes) verbatim | Exact SCSI status, 18-byte sense, and data buffer returned |
| `IOR_GEN_IOCTL` (CD-ROM raw read / TOC / Q-channel) | `READ CD (0xBE)`, `READ TOC (0x43)`, `READ SUB-CHANNEL (0x42)` | Raw 2352/2448 bytes, TOC, or Q-channel returned; bad-EDC -> `IORS_UNREC_ERROR` |
| `IOR_COMPUTE_GEOM` / `IOR_GET_MEDIA_INFO` | `READ CAPACITY(10)` (`0x25`) | 2048-byte sector count & geometry |
| `IOR_MEDIA_CHECK` / `IOR_MEDIA_CHECK_RESET` | `TEST UNIT READY` (`0x00`) | `06/28/00` -> `IORS_MEDIA_CHANGED`; `02/3A/00` -> `IORS_VOL_NOT_PRESENT` |
| `IOR_EJECT_MEDIA` | `START STOP UNIT` (`0x1B`, LoEj=1) | Forwarded to target |
| `IOR_LOCK_MEDIA` / `IOR_UNLOCK_MEDIA` | `PREVENT ALLOW MEDIUM REMOVAL` (`0x1E`) | Forwarded to target |

### Sense-to-IOS Status Mapping (`shared/scsi9x_util.c`)

- `0x00` (NO SENSE) / `0x01` (RECOVERED) -> `IORS_SUCCESS` (`0x0000`)
- `0x02 / 0x3A / *` (NOT READY / MEDIUM NOT PRESENT) -> `IORS_VOL_NOT_PRESENT` (`0x0015`)
- `0x02 / * / *` (NOT READY) -> `IORS_NOT_READY` (`0x0013`)
- `0x03 / 0x11 / *` (MEDIUM ERROR / UNRECOVERED READ ERROR, incl. `03/11/05`) -> `IORS_UNREC_ERROR` (`0x0017`)
- `0x05 / 0x21 / *` (ILLEGAL REQUEST / LBA OUT OF RANGE) -> `IORS_INVALID_SECTOR` (`0x001A`)
- `0x05 / * / *` (ILLEGAL REQUEST) -> `IORS_INVALID_COMMAND` (`0x0012`)
- `0x06 / 0x28 / *` (UNIT ATTENTION / MEDIUM MAY HAVE CHANGED) -> `IORS_MEDIA_CHANGED` (`0x0014`)
- `0x07 / * / *` (DATA PROTECT) -> `IORS_WRITE_PROTECT` (`0x0011`)

## 4. Clean-Room 32-Bit Linear Executable (`LE`) Build

Standard GNU `ld` does not emit IBM/Microsoft 32-bit Linear Executable (`LE`) VxD files. Instead, `vxd/le_pack.py` implements the public OS/2 & Windows 386 `LE` specification in clean-room Python:

1. `i686-w64-mingw32-gcc` and `i686-w64-mingw32-as` compile `vxd/vxd_entry.S`, `vxd/landisc9x_vxd.c`, and `shared/scsi9x_util.c` into a relocatable 32-bit i386 object (`-r`, flat single section with `DDB` at offset 0).
2. `vxd/le_pack.py` reads the COFF section bytes and 32-bit `IMAGE_REL_I386_DIR32` relocations and emits a complete MZ + `LE` binary (`LANDISC.VXD` and identical `LANDISC.PDR`) containing:
   - 64-byte MZ header with `e_lfanew = 0x40`
   - `LE` header (CPU i386 `0x0002`, OS Windows 386 `0x0004`, dynamic VxD flags `0x00038000`, 4096-byte pages, and the device ID and DDK version at `+0xC0`/`+0xC2` repeated from the DDB)
   - Object Table (Object 1: preloaded 32-bit segment, flags `0x2045`, which VMM treats as locked memory)
   - Object Page Table, Fixup Page Table, and 32-bit Internal Offset Fixup Records (`src=0x07`, 16-bit or 32-bit target offset). A fixup that crosses a page boundary is recorded in both pages
   - Resident Name Table (module name `LANDISC`) and Entry Table (ordinal 1 -> Object 1 offset 0 = `DDB`)
   - Non-Resident Name Table (description `CraZyP LanDisc Virtual CD-ROM Driver`, and `LANDISC_DDB` -> ordinal 1)
3. `le_pack.py --verify LANDISC.VXD` validates the header fields, tables, DDB members, and fixup records as part of CI.

`LANDISC_DDB` must match the Windows 95 `DDB` layout byte for byte: `DDB_SDK_Version` is the word at `+0x04`, `DDB_Req_Device_Number` the word at `+0x06`, `DDB_Name` starts at `+0x0C`, and `DDB_Control_Proc` is at `+0x18`.

## 5. Control CLI (`landisc9xctl.exe`)

```bat
landisc9xctl slots 192.168.1.10
landisc9xctl attach 192.168.1.10 disc1
landisc9xctl status
landisc9xctl refresh 0
landisc9xctl detach 0
```
