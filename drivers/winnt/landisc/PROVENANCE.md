# Provenance — LanDisc Native Windows NT 4.0/2000/XP CD-ROM Driver

This driver (`landisc.sys`), user-mode bridge service (`landiscdrv.exe`), and control CLI (`landiscctl.exe`) are clean-room MIT-licensed implementations written from scratch for **CraZyP LanDisc**.

No Microsoft DDK/WDK files, Microsoft binaries, proprietary drivers, or disassembled code were copied, linked, or consulted.

## Public Specifications & Documentation Consulted

1. **IETF RFC 3720** — *Internet Small Computer Systems Interface (iSCSI)*:
   - Basic Header Segment (BHS) layout, Login Request/Response (0x03/0x23), Text Request/Response SendTargets (0x04/0x24), SCSI Command (0x01), SCSI Data-In (0x25), SCSI Response (0x21), NOP-Out/NOP-In (0x00/0x20), Logout (0x06/0x26).
2. **T10 INCITS 360-2002 (MMC-3)** & **SPC-3**:
   - SCSI Command Descriptor Blocks (CDBs): `TEST UNIT READY (0x00)`, `REQUEST SENSE (0x03)`, `INQUIRY (0x12)`, `START STOP UNIT (0x1B)`, `READ CAPACITY(10) (0x25)`, `READ(10) (0x28)`, `READ SUB-CHANNEL (0x42)`, `READ TOC/PMA/ATIP (0x43)`, `READ CD (0xBE)`.
   - Fixed-format SCSI Sense Data layout (Sense Key, ASC, ASCQ, Information field).
3. **Microsoft Public Windows Driver Documentation** (learn.microsoft.com):
   - Legacy NT kernel driver entry (`DriverEntry`, `IoCreateDevice`, `IoCreateSymbolicLink`, `IRP_MJ_READ`, `IRP_MJ_DEVICE_CONTROL`, inverted-call I/O pattern).
   - Public CD-ROM, Disk, Storage, Mount Manager, and SCSI Pass-Through IOCTL structures (`IOCTL_CDROM_RAW_READ`, `IOCTL_CDROM_READ_TOC`, `IOCTL_CDROM_READ_TOC_EX`, `IOCTL_CDROM_READ_Q_CHANNEL`, `IOCTL_SCSI_PASS_THROUGH`, `IOCTL_SCSI_PASS_THROUGH_DIRECT`, `IOCTL_STORAGE_QUERY_PROPERTY`, `IOCTL_MOUNTDEV_*`).
   - Microsoft PE/COFF Specification (PE32 optional header CheckSum algorithm).
4. **MinGW-w64 & ReactOS Free Headers**:
   - Built with `i686-w64-mingw32-gcc` using the open-source MinGW-w64 runtime and ReactOS-derived DDK headers (`ddk/ntddk.h`, `ntddcdrm.h`, `ntddscsi.h`, `ntddstor.h`, `ddk/mountdev.h`) and import libraries (`libntoskrnl.a`, `libhal.a`).
5. **LanDisc Server Source**:
   - `internal/iscsi/` in this repository, for verifying exact target IQN format (`iqn.2026-12.productions.crazyp.landisc:<slot>`) and supported MMC-3 opcodes.
