# Provenance — LanDisc Native Windows 95/98/ME CD-ROM Driver

This driver (`LANDISC.VXD` / `LANDISC.PDR`), user-mode iSCSI bridge daemon (`landisc9x.exe`), control CLI (`landisc9xctl.exe`), and LE packer (`le_pack.py`) are clean-room MIT-licensed implementations written from scratch for **CraZyP LanDisc**.

No Microsoft DDK/WDK files, Microsoft binaries, proprietary drivers, Wine/SafeDiscShim/SafeDiscLoader code, or disassembled code are copied into this repository, linked into the driver, or needed to build it.

The Windows 95 DDK was consulted as a reference for interface facts only: the `DDB` member offsets and default values, the VMM control message numbers, and the documented VxD loading rules. Its linker was also run once, outside the repository, on LanDisc's own object code to check that `le_pack.py` produces an equivalent `LE` file. No DDK text, headers, samples, or tools are included here, and no Microsoft binary was disassembled.

## Public Specifications & Documentation Consulted

1. **IBM / Microsoft Linear Executable (LE / LX) Specification** (OS/2 2.0 & Windows 386 VxD format):
   - MZ header `e_lfanew`, LE header fields, Object Table, Object Page Table, Fixup Page Table, 32-bit Internal Offset Fixup Records, Resident/Non-Resident Name Tables, Entry Table, and VxD `DDB` export at ordinal 1.
2. **Public Windows 95/98/ME VMM & IOS Architecture Documentation**:
   - VxD Device Descriptor Block (`DDB`) layout (checked against the Windows 95 DDK), VMM control messages (`DEVICE_INIT`, `SYS_DYNAMIC_DEVICE_INIT`, `SYS_DYNAMIC_DEVICE_EXIT`, `SYSTEM_EXIT`, `W32_DEVICEIOCONTROL`), `DIOCParams` structure.
   - IOS Driver Registration Packet (`DRP`), Async Event Packet (`AEP`), Device Control Block (`DCB`), I/O Request (`IOR`) command codes, and `IORS_*` status codes.
3. **IETF RFC 3720** — *Internet Small Computer Systems Interface (iSCSI)*:
   - Login, Text SendTargets, SCSI Command, Data-In, SCSI Response (with 2-byte SenseLength + SenseData), NOP-In, and Logout PDUs.
4. **T10 INCITS 360-2002 (MMC-3)** & **SPC-3**:
   - SCSI CDBs (`TEST UNIT READY`, `INQUIRY`, `START STOP UNIT`, `PREVENT ALLOW`, `READ CAPACITY(10)`, `READ(10)`, `READ SUB-CHANNEL`, `READ TOC/PMA/ATIP`, `READ CD`) and fixed/descriptor Sense Data format.
5. **MinGW-w64 Free Toolchain**:
   - Cross-compiled on Linux with `i686-w64-mingw32-gcc`, `i686-w64-mingw32-as`, and `i686-w64-mingw32-ld`.
