# LanDiscCD — Classic Mac OS CD-ROM Driver

Clean-room MIT-licensed Classic Mac OS CD-ROM driver (`.LanDiscCD`) for **System 7.0 through Mac OS 9.2.2** (68k and PowerPC).

Unlike Disk Copy (which mounts an image as a disk volume), `.LanDiscCD` presents a LanDisc optical slot as a genuine **CD-ROM drive** to the File Manager, Foreign File Access, ISO 9660 File Access, Joliet Volume Access, UDF Volume Access, and the Finder:

- **`DriverGestalt` (`csCode = 43`):** returns `'cdrm'` (`kdgCDType`) for `kdgDeviceType` (`'devt'`) and `kdgMediaType` (`'mtyp'`), plus `kdgWide = 1` for 64-bit `ioWPosOffset` positioning.
- **Apple CD-ROM `csCode` calls (TN DV 22):** implements `csReadTOC` (96, formats 1/2/3 in BCD MSF), `csReadQ` (97), `csReadHeader` (98), `csAudioStatus` (104), `csGetSpindleSpeed` (111), `csWhoIsThere` (128), and `csSetDiscMode`/`csGetDiscMode` (129/130).
- **Disk Driver & Finder integration:** registers a write-protected Drive Queue entry (`AddDrive`), returns a clean-room 32x32 CD-ROM `ICN#` (`kDriveIcon` = 21 / `kMediaIcon` = 22) and removable optical `kDriveInfo` = 23 (`0x00000408`), handles Finder Trash eject (`kEject` = 7), and rejects writes with `wPrErr` (`-44`).
- **Network transport:** reads sectors over LanDisc's **mTCP NetDrive UDP server (port 2002)** (`netdrive.enabled: true`, `clientType = 2` optical, 512-byte blocks in 1024-byte packets) via **Open Transport UDP** (System 7.5.3 – Mac OS 9.2.2) with **MacTCP `.IPP` UDP** fallback (System 7.0 – 7.5.1).
- **Automatic media-change detection:** periodic `accRun` (`csCode = 65`, every ~2 seconds) polls LanDisc's `opMediaStatus` (op 9) to detect server-side disc swaps and ejects, reconnects automatically, updates `DrvQEl`, and posts `diskEvt` so the new CD-ROM mounts on the desktop.

## Prerequisites on the LanDisc server

Enable the NetDrive UDP server in `landisc.yaml` (or `LANDISC_NETDRIVE_ENABLED=true`) and publish UDP port 2002:

```yaml
netdrive:
  enabled: true
  listen: ":2002"
```

## Building

### Host unit tests and live UDP integration tests (Linux / macOS)

```sh
cd drivers/classic-mac/landisccd
make test
```

### Classic Mac OS 68k build with Retro68

```sh
mkdir -p build-68k && cd build-68k
cmake .. -DCMAKE_TOOLCHAIN_FILE=/path/to/Retro68-build/toolchain/m68k-apple-macos/cmake/retro68.toolchain.cmake
cmake --build .
```

This produces `LanDiscCD.bin` (MacBinary), `LanDiscCD.dsk`, and `LanDiscCD.APPL`. Because 68k `DRVR` code runs natively on 68k Macs and through the built-in 68k emulator on PowerPC Macs, the 68k build covers System 7.0 through Mac OS 9.2.2.

### Experimental standalone DRVR and installer

The CMake build above produces an application. To build a flat 68k `DRVR` and a MacBinary installer that loads it, run this inside a Retro68 environment:

```sh
cd drivers/classic-mac/landisccd
python3 build_installer.py /tmp/landisccd-package 192.0.2.1 2002 disc1
```

Replace the documentation address with the LanDisc server's IPv4 address. The script expects Retro68 at `/opt/Retro68`; set `RETRO68` to use another location. If the Retro68 installation was built under a different path, make that path available as well (the Docker image used for this work needed `/tmp/Retro68-build`). The installer links the driver directly at address 0 and records absolute relocations in `LCRL` 128.

Outputs:

- `LanDiscCD.drvr`: the unrelocated flat driver image.
- `LanDiscCD-Install.bin`: a MacBinary application containing `DRVR` 128, `LCRL` 128, and `LDCF` 128. `LDCF` stores a big-endian IPv4 address, a big-endian UDP port, a one-byte slot-name length, and the slot name.

When transferred, preserve the resource fork. An HFS hybrid CD preserves it; copying a MacBinary file off a plain ISO 9660 CD into the Finder left it as a data-fork document. The installer copies the driver into the system heap, relocates it, installs it in a free Device Manager unit, opens it, and writes `LanDiscCD Log` to the root of the startup volume. The driver stays installed until the Mac restarts. This standalone build uses `-mcpu=68020 -msoft-float`. The default 68020 multilib links 68881 floating-point code for `snprintf`, and that raises system error type 10 (line 1111, an F-line exception) before `main` on the PowerPC Mac OS 9.2.2 guest tested here.

**Live test status:** On a cloned Mac OS 9.2.2 guest in QEMU, the 68020 installer crashed with system error type 10 because it contained 68881 F-line instructions. A minimal Retro68 68k application did run. Rebuilding the installer with `-msoft-float` let it start and write `LanDiscCD Log`. `_DrvrInstall` returned noErr but left the unit-table `dCtlDriver` null, so `OpenDriver(".LanDiscCD")` returned -43. Filling that DCE with the relocated driver pointer, and clearing the handle flag, made `OpenDriver` succeed (refnum -64). `SetConfig` then returned -65 (`offLinErr`) and status reported `stack=0`. MacTCP `.IPP` opened, but `UDPCreate` returned -23009 (insufficient resources). The Open Transport backend was not compiled because this Retro68 image has no `OpenTransport.h`. CD-ROM icon mount, SHA-256 file comparison, eject, and hot-swap were not verified.

## Provenance

See [PROVENANCE.md](PROVENANCE.md) for the list of public Apple and protocol specifications used. No disassembly of Apple or Toast code was performed.
