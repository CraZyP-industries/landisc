# Provenance — LanDisc Native Windows 95/98/ME CD-ROM Driver

This driver (`LANDISC.VXD` / `LANDISC.PDR`), user-mode iSCSI bridge daemon (`landisc9x.exe`), control CLI (`landisc9xctl.exe`), and LE packer (`le_pack.py`) are clean-room MIT-licensed implementations written from scratch for **CraZyP LanDisc**.

No Microsoft DDK/WDK files, Microsoft binaries, proprietary drivers, Wine/SafeDiscShim/SafeDiscLoader code, or disassembled code were copied, linked, or consulted.

## Public Specifications & Documentation Consulted

1. **IBM / Microsoft Linear Executable (LE / LX) Specification** (OS/2 2.0 & Windows 386 VxD format):
   - MZ header `e_lfanew`, LE header fields, Object Table, Object Page Table, Fixup Page Table, 32-bit Internal Offset Fixup Records, Resident/Non-Resident Name Tables, Entry Table, and VxD `DDB` export at ordinal 1.
2. **Public Windows 95/98/ME VMM & IOS Architecture Documentation**:
   - VxD Device Descriptor Block (`DDB`) layout, VMM control messages (`DEVICE_INIT`, `SYS_DYNAMIC_DEVICE_INIT`, `SYS_DYNAMIC_DEVICE_EXIT`, `SYSTEM_EXIT`, `W32_DEVICEIOCONTROL`), `DIOCParams` structure.
   - IOS Driver Registration Packet (`DRP`), Async Event Packet (`AEP`), Device Control Block (`DCB`), I/O Request (`IOR`) command codes, and `IORS_*` status codes.
3. **IETF RFC 3720** — *Internet Small Computer Systems Interface (iSCSI)*:
   - Login, Text SendTargets, SCSI Command, Data-In, SCSI Response (with 2-byte SenseLength + SenseData), NOP-In, and Logout PDUs.
4. **T10 INCITS 360-2002 (MMC-3)** & **SPC-3**:
   - SCSI CDBs (`TEST UNIT READY`, `INQUIRY`, `START STOP UNIT`, `PREVENT ALLOW`, `READ CAPACITY(10)`, `READ(10)`, `READ SUB-CHANNEL`, `READ TOC/PMA/ATIP`, `READ CD`) and fixed/descriptor Sense Data format.
5. **MinGW-w64 Free Toolchain**:
   - Cross-compiled on Linux with `i686-w64-mingw32-gcc`, `i686-w64-mingw32-as`, and `i686-w64-mingw32-ld`.
