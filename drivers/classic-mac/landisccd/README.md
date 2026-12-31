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

## Provenance

See [PROVENANCE.md](PROVENANCE.md) for the list of public Apple and protocol specifications used. No disassembly of Apple or Toast code was performed.
