# LanDisc Windows 3.1 / WfW 3.11 386 Enhanced Mode Driver (`LANDISC.386`)

Clean-room MIT 32-bit Ring-0 Virtual Device Driver (`.386` LE VxD) for
running LanDisc CD-ROM drives reliably in **Windows 3.1 and Windows for
Workgroups 3.11 386 Enhanced Mode** (`WIN /3`), across both Windows
protected-mode apps (File Manager, `LANDISC16.EXE`, games) and DOS boxes.

## Design

Rather than replacing NIC-specific packet drivers or conflicting with WfW 3.11
NDIS stacks in Ring-0, `LANDISC.386` virtualizes and serializes the existing
real-mode `LANDRV.SYS` + `SHSUCDX` / `MSCDEX` / `LANCDX.COM` stack:

1. **Cross-VM Serialization**: Hooks V86 `INT 2Fh` (`Hook_V86_Int_Chain`) and
   wraps `AX=1500h..1510h` in a VMM critical section (`Begin_Critical_Section` /
   `End_Critical_Section`), preventing concurrent VMs from re-entering
   `LANDRV.SYS` or colliding on the Crynwr packet driver / NIC.
2. **Protected-Mode `INT 2Fh AX=15xxh` Translation**: Installs a PM `INT 2Fh`
   callback (`Allocate_PM_Call_Back` + `Set_PM_Int_Vector`) that chains all
   non-MSCDEX calls untouched and translates PM `ES:BX` buffers (including
   nested `1510h` IOCTL and `READ LONG` pointers) through a 4 KB global V86
   bounce buffer (`_Allocate_Global_V86_Data_Area`).
3. **Full CD-ROM Semantics Preserved**:
   - Multi-sector `1508h` and `1510h READ LONG` (cooked 2048-byte and raw
     2352-byte sectors) chunked safely through the global bounce buffer.
   - IOCTL Input `06h`–`0Eh` (TOC, track info, subchannel Q, media change) and
     `LANDRV.SYS` private `E0h`–`E3h`.
   - Damaged-sector errors (`ERR_READ_FAULT` `0Bh`, `ERR_CRC` `04h`) propagated
     verbatim to V86 and PM callers.
4. **Per-VM Media-Change Coherence**: Tracks a global media-change epoch across
   up to 32 active VMs so a disc hot-swap observed by one VM is still reported
   as `0xFF` (`MEDIA_CHANGED`) on the next `IOCTL 09h` in every other VM.
5. **VxD API (`INT 2Fh AX=1684h, BX=0x7C44`)**: Exposes status, bounce
   segment, media epoch, and call counters for `WIN386CK.COM`.

## Installation

1. Load your Crynwr packet driver, `LANDRV.SYS`, and `SHSUCDX` / `MSCDEX` /
   `LANCDX.COM` in `CONFIG.SYS` / `AUTOEXEC.BAT` as usual.
2. Copy `LANDISC.386` to `C:\WINDOWS\SYSTEM\LANDISC.386`.
3. Add the following line under `[386Enh]` in `C:\WINDOWS\SYSTEM.INI`:
   ```ini
   [386Enh]
   device=LANDISC.386
   ```
4. Start Windows in 386 Enhanced Mode (`WIN /3`), open a DOS box, and run
   `WIN386CK.COM` to verify `LANDISC.386 ACTIVE`.

## Building & Testing

```bash
make            # builds LANDISC.386 and WIN386CK.COM
make test       # verifies LE/DDB format and runs unit tests
```
