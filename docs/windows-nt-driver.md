# Native Windows NT 4.0 / 2000 / XP CD-ROM Driver Design

Status: **Implemented (cross-compiled + protocol/unit-tested on Linux; awaiting live NT 4.0/2000/XP VM test)**

## 1. Goals

Give Windows NT 4.0, Windows 2000, and Windows XP (32-bit x86) a real CD-ROM drive letter backed by a LanDisc server slot over the network, **without requiring Microsoft's iSCSI Initiator** (which does not exist for NT 4.0 and requires a separate download/install on Windows 2000/XP).

The drive must behave like a physical SCSI/MMC-3 CD-ROM drive so that both normal software and disc-check / copy-protection schemes (such as SafeDisc) work naturally:

- Standard 2048-byte filesystem reads (`IRP_MJ_READ` for CDFS and UDF).
- Unreadable sectors (bad EDC/ECC in raw disc images) returned as real read errors (`CHECK CONDITION 03/11/05` -> `STATUS_DEVICE_DATA_ERROR`).
- Raw 2352-byte sector reads (`IOCTL_CDROM_RAW_READ` -> SCSI `READ CD 0xBE`).
- Subchannel data (`IOCTL_CDROM_READ_Q_CHANNEL` -> SCSI `READ SUB-CHANNEL 0x42`, plus raw P-W/Q subchannel via `READ CD`).
- Full Table of Contents (`IOCTL_CDROM_READ_TOC` / `IOCTL_CDROM_READ_TOC_EX` -> SCSI `READ TOC/PMA/ATIP 0x43` formats 0, 1, 2).
- Direct SCSI Pass-Through (`IOCTL_SCSI_PASS_THROUGH` and `IOCTL_SCSI_PASS_THROUGH_DIRECT`) preserving exact SCSI status bytes and 18-byte sense data (key, ASC, ASCQ, and failing LBA).
- Media change detection (disc load, hot-swap, eject) via `TEST UNIT READY` / `UNIT ATTENTION (06/28/00)` and `STATUS_VERIFY_REQUIRED`.
- Clean-room MIT implementation, built exclusively with free tools (`i686-w64-mingw32-gcc` + MinGW-w64 DDK headers — zero Microsoft DDK/WDK files).

## 2. Architecture Choice

### Considered Architectures

1. **Pure kernel-mode SCSI miniport (`scsiport.sys`) over TDI**:
   - `HwScsiStartIo` runs at `DISPATCH_LEVEL`/`DIRQL` and cannot block or call TDI directly, requiring a dedicated kernel worker thread, non-paged pool queuing, and a full kernel-mode TCP + RFC 3720 state machine.
   - TDI behavior differs subtly between NT 4.0 and 2000/XP, and any network parsing or reconnect bug in ring 0 causes a bugcheck (BSOD).
2. **Small kernel-mode virtual CD-ROM driver (`landisc.sys`) + lightweight Win32 user-mode iSCSI bridge service (`landiscdrv.exe`) + CLI control tool (`landiscctl.exe`)** *(selected)*:
   - The kernel driver (`landisc.sys`) is a small, legacy-style NT kernel driver (`SERVICE_KERNEL_DRIVER`, subsystem `native:4.0`) that uses only core NT 4.0 `ntoskrnl.exe` APIs present identically on NT 4.0, 2000, and XP.
   - `landisc.sys` creates a control device (`\Device\LanDiscCtl` / `\\.\LanDiscCtl`) and up to 8 virtual CD-ROM device objects (`\Device\LanDiscCdRom0`..`7`, `FILE_DEVICE_CD_ROM`, `FILE_REMOVABLE_MEDIA | FILE_READ_ONLY_DEVICE`) with configurable DOS drive-letter symbolic links (`\DosDevices\X:`).
   - All storage and CD-ROM IRPs are translated into standard SCSI CDBs (or passed through verbatim for `IOCTL_SCSI_PASS_THROUGH*`) and dispatched to the user-mode bridge service via an **inverted-call IOCTL queue** (`IOCTL_LANDISC_FETCH_REQUEST` / `IOCTL_LANDISC_COMPLETE_REQUEST`).
   - `landiscdrv.exe` runs in user mode as a Win32 service (or console process with `--console`), using standard Winsock2 (`ws2_32.dll`) to speak **RFC 3720 iSCSI** directly to LanDisc's existing TCP port 3260.
   - Because LanDisc's server already implements a complete, live-tested MMC-3 CD-ROM target over iSCSI (raw 2352-byte reads, bad-EDC `03/11/05` errors, subchannel, full TOC, and `UNIT ATTENTION`), **zero server-side protocol changes are needed**, and network reconnects/parsing live safely in user mode.

### Data Flow

```
Windows App / CDFS / SafeDisc (secdrv.sys)
    |  IRP_MJ_READ, IOCTL_CDROM_*, IOCTL_SCSI_PASS_THROUGH*, IOCTL_STORAGE_*
    v
landisc.sys (Ring 0, \Device\LanDiscCdRomN -> \DosDevices\X:)
    |  Translates IRP to SCSI CDB + Data buffer (or passes raw SPTI CDB)
    |  Queues request on unit's inverted-call queue
    v
landiscdrv.exe (Ring 3 Win32 Service, Winsock2)
    |  IOCTL_LANDISC_FETCH_REQUEST -> RFC 3720 SCSI Command PDU (TCP :3260)
    |  Receives Data-In + SCSI Response (Status + 18-byte Sense)
    |  IOCTL_LANDISC_COMPLETE_REQUEST -> completes original IRP with mapped NTSTATUS
    v
LanDisc Server (internal/iscsi, TCP :3260)
```

## 3. IRP and IOCTL Mapping

| Windows Request | SCSI CDB Sent to LanDisc | Result / Error Handling |
|---|---|---|
| `IRP_MJ_READ` | `READ(10)` (`0x28`), 2048-byte blocks | Data copied to IRP buffer; `03/11/05` -> `STATUS_DEVICE_DATA_ERROR` |
| `IOCTL_CDROM_RAW_READ` | `READ CD` (`0xBE`), 2352-byte sectors (flags per `TrackMode`) | Raw sector bytes returned; bad-EDC -> `STATUS_DEVICE_DATA_ERROR` |
| `IOCTL_CDROM_READ_TOC` | `READ TOC/PMA/ATIP` (`0x43`, format 0, MSF=1) | Standard `CDROM_TOC` returned |
| `IOCTL_CDROM_READ_TOC_EX` | `READ TOC/PMA/ATIP` (`0x43`, requested format/MSF/track) | Full/raw TOC returned |
| `IOCTL_CDROM_READ_Q_CHANNEL` | `READ SUB-CHANNEL` (`0x42`, format 1/2/3) | `SUB_Q_CHANNEL_DATA` returned |
| `IOCTL_CDROM_GET_LAST_SESSION` | `READ TOC` (`0x43`, format 1) | Last session info returned |
| `IOCTL_SCSI_PASS_THROUGH` / `_DIRECT` | Raw CDB (up to 16 bytes) verbatim | Exact SCSI status, 18-byte sense data, and data buffer returned |
| `IOCTL_SCSI_GET_ADDRESS` | Local unit metadata | `SCSI_ADDRESS` (Port, Path=0, Target=unit, Lun=0) |
| `IOCTL_CDROM_CHECK_VERIFY` / `IOCTL_STORAGE_CHECK_VERIFY*` | `TEST UNIT READY` (`0x00`) | `06/28/00` -> increments change count, `STATUS_VERIFY_REQUIRED`; `02/3A/00` -> `STATUS_NO_MEDIA_IN_DEVICE` |
| `IOCTL_CDROM_GET_DRIVE_GEOMETRY` / `IOCTL_DISK_GET_DRIVE_GEOMETRY` / `IOCTL_DISK_GET_LENGTH_INFO` | `READ CAPACITY(10)` (`0x25`) | 2048-byte sector geometry & byte length |
| `IOCTL_STORAGE_QUERY_PROPERTY` | `INQUIRY` (`0x12`) | `STORAGE_DEVICE_DESCRIPTOR` (Vendor `CraZyP`, Product `LanDisc CD-ROM`, `BusTypeScsi`, removable) |
| `IOCTL_DISK_IS_WRITABLE` | Local (read-only) | `STATUS_MEDIA_WRITE_PROTECTED` |
| `IOCTL_CDROM_EJECT_MEDIA` / `IOCTL_STORAGE_EJECT_MEDIA` | `START STOP UNIT` (`0x1B`, LoEj=1) | Forwarded to target |
| `IOCTL_MOUNTDEV_QUERY_DEVICE_NAME` / `_UNIQUE_ID` | Local unit metadata | Windows 2000/XP Mount Manager support |

## 4. Sense-to-NTSTATUS Mapping

The shared module `shared/scsi_util.c` translates SCSI Sense Key / ASC / ASCQ to NTSTATUS per public SCSI-3 / MMC-3 and Windows storage conventions:

- `0x00` (NO SENSE) -> `STATUS_SUCCESS`
- `0x02 / 0x3A / *` (NOT READY / MEDIUM NOT PRESENT) -> `STATUS_NO_MEDIA_IN_DEVICE`
- `0x02 / 0x04 / *` (NOT READY / BECOMING READY) -> `STATUS_DEVICE_NOT_READY`
- `0x03 / 0x11 / *` (MEDIUM ERROR / UNRECOVERED READ ERROR, including `03/11/05` L-EC UNCORRECTABLE ERROR) -> `STATUS_DEVICE_DATA_ERROR`
- `0x05 / 0x21 / *` (ILLEGAL REQUEST / LBA OUT OF RANGE) -> `STATUS_INVALID_PARAMETER`
- `0x05 / * / *` (ILLEGAL REQUEST) -> `STATUS_INVALID_DEVICE_REQUEST`
- `0x06 / 0x28 / *` (UNIT ATTENTION / MEDIUM MAY HAVE CHANGED) -> `STATUS_VERIFY_REQUIRED`
- `0x06 / * / *` (other UNIT ATTENTION) -> `STATUS_MEDIA_CHANGED`

## 5. Control Tool (`landiscctl.exe`)

Consistent with `LANDISC.EXE` (DOS) and `LanDiscTray.exe` (Win32):

```cmd
landiscctl attach <server[:port]> <slot> [drive:]
landiscctl detach <drive:|unit>
landiscctl refresh <drive:|unit>
landiscctl status
landiscctl slots <server[:port]>
landiscctl install
landiscctl uninstall
```

`landiscctl.exe` talks to `landiscdrv.exe` over a local named pipe (`\\.\pipe\LanDiscDrv`) and can also install/uninstall the kernel driver (`LanDiscDrv`) and user-mode service (`LanDiscSvc`) via the Service Control Manager (SCM).

## 6. Future Option: Native SafeDisc Handling

If a future Windows build or retro configuration cannot run `secdrv.sys` or `SafeDiscShim`, this split kernel+user architecture provides a clean extension point: because every SCSI command and `IOCTL_SCSI_PASS_THROUGH` already passes through `landisc.sys` and `landiscdrv.exe`, an optional, explicitly enabled SafeDisc compatibility helper could be hosted alongside `landiscdrv.exe` without redesigning the driver. **No SafeDisc responder or bypass is implemented in this driver** — it faithfully reproduces raw sectors, subchannel data, TOC, and bad-EDC read errors from the user's own disc images.

## 7. Building and Testing

See `drivers/winnt/landisc/README.md` for build commands, CI coverage, and Windows NT 4.0 / 2000 / XP installation steps.
