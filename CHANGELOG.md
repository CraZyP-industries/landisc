# Changelog

## Unreleased

- Fix: iSCSI media-change notifications now survive initiator reconnects and are reported on first contact after a server restart, through both UNIT ATTENTION and GET EVENT STATUS NOTIFICATION. While a disc is loading, media commands return NOT READY / BECOMING READY (02/04/01) instead of blocking.

- BlindWrite 5/6 (`.b6t`/`.b6i` and `.b5t`/`.b5i`) optical disc image support: descriptor parsing for sessions, tracks, pregaps, raw 2352-byte and cooked 2048-byte sectors, linear 96-byte PW and 16-byte Q subchannel data, library companion indexing, and bad-EDC read-error reproduction over iSCSI and NetDrive.

- Fix: the NetDrive server now reports raw-image sectors with a bad EDC or a broken sync pattern as read errors, for the DOS, Windows 3.x and Classic Mac drivers. It is on by default and uses the same settings as iSCSI: `iscsi.reproduce_read_errors`, `iscsi.read_errors_off` and per-image `.landisc` files. See `docs/protected-discs.md`.

## 0.6.0 - 2026-12-31

- Documented Tiberian Sun gameplay on Windows 10 and 11 (#46). The main menu was hidden behind the title image. To play, place the cnc-ddraw 7.1.0.0 display shim as `ddraw.dll` in the game folder, launch the game without administrator rights, and turn off Smart App Control on Windows 11. Campaign and skirmish gameplay were tested on Windows 11, and campaign gameplay on Windows 10, with the LanDisc disc still mounted. See `docs/safediscshim.md`.
- iSCSI CD-ROM/DVD drives answer SCSI GET PERFORMANCE (0xAC). A Type 0 request returns one nominal performance descriptor with a fixed speed (48x CD, 16x DVD). Other types return CHECK CONDITION / INVALID FIELD IN CDB. This stops the repeated `unsupported scsi opcode 0xac` log messages from Windows.
- Alcohol 120% MDS/MDF: images whose `.mdf` stores 2048, 2336 or 2324-byte sectors, including DVD images, can now be loaded and read as rebuilt raw sectors. Session numbers, INDEX 00 pregaps and stored pregap sectors are read from the descriptor.
- CD audio over iSCSI: audio-only CDs (BIN/CUE, CloneCD, Alcohol 120%) can be loaded into a slot. PLAY AUDIO (10), PLAY AUDIO MSF, PLAY AUDIO (12) and PLAY AUDIO TRACK INDEX are emulated as play status with a position that advances in real time, with PAUSE/RESUME, STOP PLAY/SCAN and the audio status and play position in READ SUB-CHANNEL. No sound is sent over iSCSI. READ(10)/READ(12) of audio sectors return ILLEGAL MODE FOR THIS TRACK. See `docs/cd-audio.md`.
- New `landisc-rip` tool copies a physical CD to BIN/CUE with raw 2352-byte sectors and a `.sub` file when the drive supports it, or an unencrypted data DVD to ISO. Unreadable data sectors are stored with a bad EDC so LanDisc reproduces the read error. CSS/AACS-encrypted discs are refused. Linux uses SG_IO, Windows uses SPTI, and macOS is not supported yet. See `docs/disc-rip.md`.
- Documented the Windows 10 iSCSI CD-ROM test: built-in initiator, drives `F:` and `G:`, 436 of 436 files matching before and after a reboot. Documented the Windows 10 Tiberian Sun test with SafeDiscShim 0.9.0: unelevated launches reached the title screen with the disc present and after a reload, without the Windows 11 `drvmgt.dll` crash, and the game asked for the CD-ROM when no Tiberian Sun disc was visible.
- Documented the Windows 11 iSCSI CD-ROM test: built-in initiator, `iscsi.advertise` behind NAT, drive `F:`, 436 of 436 files matching, and the drive returning after a reboot. Documented the Windows 11 Tiberian Sun test with SafeDiscShim 0.9.0: the first launch reached the title screen and then crashed in `drvmgt.dll`, ejecting the disc made the game ask for the CD-ROM, and reloading it led to the same crash at startup.
- New experimental native Windows NT 4.0, 2000 and XP CD-ROM driver (`landisc.sys`), with its own iSCSI bridge service and control tool. No Microsoft iSCSI Initiator is needed. Not yet tested on those versions of Windows (#38). See `docs/windows-nt-driver.md`.
- New experimental native Windows 95, 98 and ME CD-ROM driver (`LANDISC.VXD` / `LANDISC.PDR`), with an iSCSI bridge and control tool. Not yet tested on those versions of Windows (#39). See `docs/windows-9x-driver.md`.
- New `LANCDX.COM`, an MSCDEX 2.25 replacement for MS-DOS and Windows 3.x that works with `LANDRV.SYS`. Self-tests passed in DOSBox-X with Windows 3.1; a full networked File Manager test has not been run (#40). See `docs/windows-3x-driver.md`.
- New experimental Classic Mac OS CD-ROM driver, `.LanDiscCD`, for System 7.0 through Mac OS 9.2.2 (#41). Fixed the Mac OS 9.2.2 installer crash (system error type 10) by building the installer with soft-float, and fixed opening the driver (#48). The driver now loads, but the disc does not mount yet: MacTCP `UDPCreate` fails, and this build does not include Open Transport. Still experimental; AFP remains the recommended way to use LanDisc on Classic Mac OS. See `drivers/classic-mac/landisccd/README.md`.
- New `LANDISC.386`, a VxD for Windows 3.1 and Windows for Workgroups 3.11 in 386 Enhanced Mode, which shares the `LANDRV.SYS` CD-ROM path between virtual machines (#47). Tested live on Windows 3.1 in 386 Enhanced Mode: File Manager showed the CD-ROM drive, hot-swapping worked, a DOS box accessed the disc, and copied files matched by SHA-256. Windows for Workgroups 3.11 has not been tested. See `docs/windows-3x-driver.md`.
- Documented modern macOS clients: SMB, attaching downloaded disc images with `hdiutil`, AFP and iSCSI limitations (#36).
- Documented the Windows 11 SafeDiscShim crash workaround: turning off Smart App Control prevented the `drvmgt.dll` crash. This reduces Windows security protection (#42).
- Alcohol 120% MDS/MDF also supports 2328-byte Mode 2 Form 2 sectors (#35).
- Fix: the control share now updates `STATUS.TXT` and the slot status before resetting `COMMAND.TXT`, and no longer misses a command written right after that reset (#44).
- Known gap: NetDrive, used by the DOS, Windows 3.x and Classic Mac drivers, does not yet report sectors with a bad EDC as read errors.
- README updated for v0.6.0, and default `compose.yml` uses the 0.6 images.

## v0.5.0

- iSCSI slots are presented as SCSI MMC CD-ROM/DVD devices, so Windows 2000/XP and Linux can mount them (#25).
- README updated for v0.4.0 (#26).
- Default `compose.yml` uses the 0.4 images (#27).
- Optional separate SafeDiscShim program for Windows 10 and 11, with a downloads page at `/clients/` (#28).
- Windows XP SP3 and Windows 2000 SP4 live tests of the iSCSI CD-ROM drive, and optional `iscsi.advertise` so SendTargets can return the address clients should use behind NAT (#30).
- Raw disc reads over iSCSI, including stored read errors for protected discs, plus `docs/protected-discs.md` (#31).
- Windows 2000 installer note: on a fresh Windows 2000 SP4 install, the unchanged Microsoft iSCSI Initiator 2.08 installer succeeded, and after reboots the LanDisc drive was present and its files matched. The earlier failure is tied to starting the extracted installer by a relative path. That link is likely, not proven.
- Corrected CD subchannel formats in READ CD; READ SUB-CHANNEL now follows the last read and returns recorded catalog numbers and track codes; full CloneCD table of contents; protection status table (#32).
- README updated for v0.5.0, and default `compose.yml` uses the 0.5 images.

## v0.4.0

- `LANDRV.SYS`, a clean-room MIT MS-DOS CD-ROM driver. It presents a real CD-ROM device to `MSCDEX`, `SHSUCDX`, or `NWCDEX` and reads LanDisc slots over the read-only NetDrive server (UDP port 2002). This replaces the `NETDRIVE.SYS` CD-ROM path, which hangs on CD reads.
- Resident size 6,160 bytes, and 0 KB of conventional memory when loaded with `DEVICEHIGH`.
- Static local IP on the `/L:` option in `CONFIG.SYS`. No DHCP and no `MTCP.CFG`.
- Disc swaps show up as a normal media change. Optional NetDrive `op 9` Media Status checks on v0.4.0 servers, with fallback to probe reads on v0.3.0 servers. Network waits have a timeout.
- `LANDISC.EXE` drive control: `LANDISC DRIVE`, `ATTACH <slot>`, `DETACH`, and `REFRESH`.
- Fix: `LANDISC ATTACH` right after `LANDISC DETACH` no longer raises MS-DOS "Abort, Retry, Fail?".

## v0.3.0

- 79 retro disk image extensions (87 format variants), including optical, PC floppy, Apple II, Classic Mac, Commodore, Amiga, Atari, and flux formats.
- 124-title disc-required app and game catalog, with auto-mount, `POST /api/v1/apps/detect`, and verified Redump PC and Classic Mac HFS volume labels.
- Read-only MIT mTCP NetDrive UDP (`:2002`) server for MS-DOS and Windows 3.1. Known issue: stock `NETDRIVE.SYS` hangs on CD-ROM reads.
- Native client controllers: `LANDISC.EXE` for MS-DOS, `LANDISC16.EXE` for Windows 3.1, `LanDiscTray.exe` for Windows 95 through XP, Classic Mac OS 68k and PowerPC apps, a modern macOS menu bar app, and iOS controller source.
- Brand polish for CraZyP Productions / CraZyP Industries LLC.

## v0.2.1

- Pass `VERSION` build arg in the GHCR Docker publish workflow so published images report their release version instead of `0.1.0-mvp`.
- Default `compose.yml` to prebuilt multi-arch GHCR images (`0.2`) while keeping `--build` for local builds, and polish `README.md` with quick-start and client setup tables.

## v0.2.0

- Dedicated `install` slot alongside `disc1`–`disc4`.
- Hardware-aware `/boot/landisc.ipxe` and `/boot/ipxe-load`, with `sanboot` and `--keep`, plus the HTML 3.2 `/boot/mac` picker.
- 3-layer hardware recommender with a 51-entry embedded `hardware-db.yaml`, auto-seen MAC clients in `clients.json`, and optional SearXNG/OpenAI-compatible LLM live lookup, including the RetroNAS `/etc/retronas/ai-lookup.env` fallback.
- Modern Web UI **Boot & Clients** tab for pinning client installers and browsing the hardware catalog.
- Co-located RetroNAS view paths (`<data_dir>/views/` and `views-mac/`) and BeigeBoot discovery metadata plus lazy SHA-256 (`?hash=1`).

## v0.1.0

First release of LanDisc, a Docker-first multi-ISO network CD-ROM server.

- Slot engine with hot-swap over the web UI, REST API, Telnet, and the `_LANDISC` control share.
- Readers for ISO 9660, Joliet, Rock Ridge, BIN/CUE, UDF, classic HFS, HFS+, GPT and Apple Partition Map volumes, and compressed UDIF `.dmg` images (UDZO zlib and UDBZ bzip2).
- Mac views with AppleDouble sidecars for resource forks and Finder Type/Creator codes, plus an optional Netatalk AFP sidecar.
- Samba shares for DOS, Windows, and macOS clients.
- Optional userspace iSCSI CD-ROM target, one LUN per slot, with unit attention on swap and an `iscsi.eject_delay` offline gap.
