# LanDisc client notes

LanDisc serves extracted slot views. After a swap, refresh the client view.

## MS-DOS

Use the `_LANDISC` control share or Telnet on port 2323. `LANDISC.BAT` can load and eject slots. HTTP `/do?slot=disc1&image=dos/doom.iso&action=load` also works from a DOS HTTP client.

### LANDRV.SYS (recommended MS-DOS CD-ROM driver)

`LANDRV.SYS` has been the recommended MS-DOS CD-ROM driver since v0.4.0. It is a clean-room MIT driver in [drivers/dos/landrv](../drivers/dos/landrv). It presents a real CD-ROM device to `SHSUCDX` or `MSCDEX` and reads LanDisc slots over the NetDrive server (UDP port 2002) through a Crynwr-compatible packet driver. It uses about 6 KB of resident memory, and 0 KB of conventional memory when loaded with `DEVICEHIGH`. Disc swaps show up as a normal media change. Keep `NETDRIVE.SYS` for floppy and disk images.

The NetDrive server must be enabled (`netdrive.enabled: true`). `LANDRV.SYS` needs a static local IP on the `/L:` option. It does not use DHCP or `MTCP.CFG`.

```
REM CONFIG.SYS
DOS=HIGH,UMB
DEVICE=C:\DOS\HIMEM.SYS
DEVICE=C:\DOS\EMM386.EXE NOEMS
DEVICEHIGH=C:\LANDISC\LANDRV.SYS /D:LANDISC1 /S:192.168.1.50 /L:192.168.1.77 /I:0x60 /M:disc1

REM AUTOEXEC.BAT
LH C:\LANDISC\NE2000.COM 0x60 9 0x300
LH C:\LANDISC\SHSUCDX.COM /D:LANDISC1 /L:D
```

Use the packet driver that matches the network card. For an AMD PCnet card, `PCNTPK.COM INT=0x60` works in place of `NE2000.COM`. Load the packet driver in `AUTOEXEC.BAT`, after `LANDRV.SYS`. The driver binds to it on the first disc access. For a Novell NetWare ODI stack, load `LSL.COM`, the ODI MLID (with `FRAME ETHERNET_II` in `NET.CFG`), and `ODIPKT.COM 0 96` before `MSCDEX`/`SHSUCDX`.

`LANDRV.SYS` is verified live in QEMU on FreeDOS 1.3 (`SHSUCDX`), MS-DOS 5.0 and 6.22 (`MSCDEX` 2.23), IBM PC DOS 2000, Caldera DR-DOS 7.03 (`NWCDEX`), Windows 3.1, Windows for Workgroups 3.11 (including 32-bit file access), Windows 98 SE real-mode DOS 7.1 (`MSCDEX` 2.25), Windows 95 OSR2 and Windows 98 SE desktops, and the NetWare ODI + `ODIPKT` stack. See [drivers/dos/landrv/README.md](../drivers/dos/landrv/README.md#compatibility-matrix) for the full table.

Replace the example addresses with your server and DOS machine addresses. `/S:` is the LanDisc server. `/L:` is this DOS machine. `/M:` is the slot name.

`LANDISC.EXE` drive controls (from `clients/dos/`):

| Command | What it does |
|---|---|
| `LANDISC DRIVE` | Show driver version, server, slot, session, generation, media state, and packet interrupt |
| `LANDISC ATTACH <slot>` | Switch the CD-ROM drive to another slot |
| `LANDISC DETACH` | Disconnect and mark the drive empty |
| `LANDISC REFRESH` | Check media status now and refresh the CD-ROM view |

For floppy or disk images, keep using `NETDRIVE.SYS` as described below. Do not use stock `NETDRIVE.SYS` for CD-ROM reads: it can hang on `DIR D:` because its CD read wait loop runs with interrupts disabled.

### mTCP NetDrive virtual CD-ROM and floppy drives

LanDisc can act as an mTCP NetDrive server. This gives MS-DOS and Windows 3.1 a real CD-ROM device (used through `MSCDEX` or `SHSUCDX`) and floppy or hard-disk images as drive letters, without the Microsoft SMB client.

The server is off by default. Turn it on with `netdrive.enabled: true` (or `LANDISC_NETDRIVE_ENABLED=true`). It listens on UDP port 2002 unless `netdrive.listen` or `LANDISC_NETDRIVE_LISTEN` changes it. With bridge networking, publish `2002:2002/udp`. Everything is read-only, so a retro client cannot change library images.

Lean DOS setup (about 19.8 KB loaded low, close to 0 KB of conventional memory with `DOS=HIGH,UMB`):

```
REM CONFIG.SYS
DOS=HIGH,UMB
DEVICE=C:\MTCP\NETDRIVE.SYS -d:1 -c:1

REM AUTOEXEC.BAT
LH C:\DRIVERS\PKTDRV.COM 0x60
SET MTCPCFG=C:\MTCP\MTCP.CFG
LH C:\MTCP\SHSUCDX /D:NETCD000
C:\MTCP\NETDRIVE CONNECT landisc:2002 disc1 X:
```

Measured footprint: `NETDRIVE.SYS` 9.1 KB, packet driver 4.6 KB, `SHSUCDX` 6.1 KB. `SHSUCDX` is smaller than `MSCDEX` (about 27 KB). `DEVICE=NETDRIVE.SYS -c:1` creates one CD-ROM unit; `-d:1` reserves one block-device drive letter for floppy or disk images. Use `NETDRIVE CONNECT landisc:2002 boot.img D:` for a floppy image, and `NETDRIVE DISCONNECT` to release it.

Names:

- A slot name (`disc1`, `disc2`, ..., `install`) serves that slot's cooked image, `slots/<slot>/raw/disc.iso`. `disc1.iso` also works.
- A library floppy or disk image is served by file name or library path: `.img`, `.ima`, `.vfd`, `.dsk`, `.flp`. A bare name must be unique.
- Library `.iso` files can also be opened by name without loading a slot.

Protocol notes: protocol versions 1, 2 and 3 are accepted. Client type 1 is the DOS block device (512-byte sectors) and client type 2 is the DOS CD-ROM device. The DOS CD-ROM client still talks in 512-byte blocks and multiplies CD sector numbers by four, and the connect reply for client type 2 returns the 2048-byte sector count, the lead-out MSF, and the 64-bit image size. Protocol v3 read-ahead hints are honored. If a slot is swapped or ejected, reads on the old session fail with "medium changed" so the client can reconnect and see the new disc. `GET /api/v1/status` reports `netdrive_enabled` and `netdrive_port`.

If a slot holds a raw CD image and the client reads a sector with a bad EDC, NetDrive returns a read error (result code 1) instead of data. This is on by default and uses the same settings as iSCSI; see [Protected discs](protected-discs.md#what-the-netdrive-server-does-with-a-raw-image).

## Windows 9x

| `LANDRV.SYS` v0.4.0 + `MSCDEX` 2.25 | Result | Notes |
|---|---|---|
| Windows 95 OSR2 desktop | Passed | The LanDisc CD-ROM appeared in My Computer, and files read inside Windows had the correct SHA-256 hashes. |
| Windows 98 SE desktop | Passed, after disabling the native network adapter | The same checks passed once the Windows NE2000 adapter was disabled in Device Manager, leaving the card to the real-mode packet driver. |

On both desktops, System Properties > Performance reports the LanDisc drive as using MS-DOS compatibility mode, which is expected. See the [Windows 95 and Windows 98 notes](../drivers/dos/landrv/README.md#windows-95-and-windows-98-notes) for setup details.

To use native Windows networking instead:

Map `\\LANDISC\disc1` over SMB1. If the name does not resolve, connect by IP and use LMHOSTS. Refresh Explorer with F5 after a swap.

## Windows XP and later

SMB2/3 guest access may need the insecure guest policy. For a real CD-ROM drive, enable the optional iSCSI target and connect with the Microsoft iSCSI Initiator to `iqn.2026-12.productions.crazyp.landisc:disc1`. Each slot is a CD-ROM LUN. A swap reports a medium change. When `iscsi.eject_delay` is greater than zero, the LUN reports medium not present for that time, then reports the new disc as ready.

## Classic Mac OS

### `.LanDiscCD` CD-ROM driver (System 7.0 – Mac OS 9.2.2)

For a real CD-ROM drive (the way Toast mounts a disc, rather than as a Disk Copy disk volume), use the clean-room MIT driver in [drivers/classic-mac/landisccd](../drivers/classic-mac/landisccd). It presents a read-only optical device (`DriverGestalt` `'devt'` = `'cdrm'`, Apple CD-ROM `csReadTOC` / `csReadQ` / `csAudioStatus`, CD-ROM `ICN#`, and removable optical `kDriveInfo`) to the File Manager, Foreign File Access, ISO 9660 File Access, Joliet Volume Access, and UDF Volume Access, and reads a LanDisc slot over the NetDrive UDP server (port 2002, `netdrive.enabled: true`) using Open Transport UDP (7.5.3–9.2.2) or MacTCP `.IPP` UDP (7.0–7.5.1). Periodic `accRun` polling via `opMediaStatus` (op 9) detects server-side swaps and ejects and posts `diskEvt` on media change.

Status: protocol codec, `DriverGestalt` / `csReadTOC` / `DrvSts` logic, and live UDP reads/hot-swaps against LanDisc's NetDrive server are verified in C unit tests and Go integration tests; the 68k Classic Mac OS application/driver sources compile cleanly with Retro68 (`m68k-apple-macos-gcc` 9.1.0) into `LanDiscCD.bin` and `LanDiscCD.dsk`. Live Classic Mac OS guest verification (packaging the standalone `DRVR` resource and booting Mac OS 9.2.2 in QEMU PPC against UDP 2002) is not yet run.

### AFP file share (Netatalk sidecar)

For file-share access without a CD-ROM driver, start the optional Netatalk sidecar (`docker compose --profile afp up -d`) and mount the `landisc mac` volume over AFP on TCP 548. Mac views include AppleDouble `._*` sidecars with resource forks and Finder Type/Creator codes. `.dmg` images are supported, including compressed UDZO and UDBZ files.

## Modern macOS

Tested live on macOS 15.8.5 (Intel, Build 24H350) against LanDisc 0.5.0.

### SMB (recommended for live slot browsing)

Connect in Finder to `smb://<host>/<slot>` or from Terminal:

```bash
mkdir -p /tmp/landisc-disc1
mount_smbfs -N "//guest@<host>/disc1" /tmp/landisc-disc1
```

- **How it appears:** a read-only SMB 3.1.1 network **disk volume** (`SMB_SHARE_TYPE: DISK`), not an optical CD-ROM device (`diskutil info` does not expose a block device).
- **Verified:** files on both `disc-a.iso` and `disc-b.iso` mounted without a password and matched source SHA-256 checksums. Resource forks on Mac views are stored as AppleDouble (`._*`) sidecars.
- **Swap and eject limits:** macOS's `smbfs` client briefly caches directory listings and file contents across a server-side swap or eject. Immediately after swapping `disc-a.iso` to `disc-b.iso`, `ls` and reads of an unchanged filename can still return the previous disc's cached content while newly added filenames open immediately with matching hashes; after an eject, `EMPTY.TXT` opens immediately even before the directory listing refreshes. Refresh Finder or remount the share to clear stale entries.

### LanDisc Menu Bar App and `hdiutil attach`

The repository includes a SwiftUI `MenuBarExtra` controller for macOS 13+ in [clients/macos](../clients/macos) (sharing `LanDiscKit` with the iOS app; all 24 `LanDiscKit` tests pass on macOS 15.8.5 / Swift 6.2.4). Each slot offers two ways to open media:

- **Open slot share in Finder:** opens `smb://<host>/<slot>` (live network volume, as above).
- **Attach disc image:** downloads the slot's raw image from `/images/<path>` (requires raw image downloads enabled on the server) and attaches it locally with `hdiutil attach`.
  - Pure ISO 9660/Joliet images mount via `cd9660` as a read-only removable **Disk Image** volume (`Protocol: Disk Image`, `File System Personality: ISO Joliet`).
  - Hybrid HFS/ISO images mount their `Apple_HFS` partition as a read-only removable Disk Image volume.
  - Because `hdiutil attach` works on a downloaded local copy, it does not present a live network CD-ROM drive and does not follow server-side hot-swaps automatically.

### AFP sidecar (deprecated on modern macOS)

On macOS 15.8.5, `mount_afp` prints Apple's *AFP Network Disk Obsoletion Warning* ("AFP client is deprecated in the current version and will be removed in a future version of macOS"), and guest mounts against the `landisc-afp` Netatalk sidecar (`uams_guest.so`, `afp://guest:@<host>/landisc%20mac`) fail with `AFPMountURL returned error 2, errno is 13` (`EACCES`). Use SMB on modern macOS and reserve the AFP sidecar for Classic Mac OS (System 7 through Mac OS 9) and older Mac OS X clients.

### iSCSI CD-ROM (not supported natively)

macOS has **no built-in iSCSI initiator**, so modern macOS cannot natively attach LanDisc's iSCSI MMC CD-ROM targets (`iqn.2026-12.productions.crazyp.landisc:disc1`).

Third-party macOS iSCSI initiators exist, but none are free, maintained, and kernel-extension-free on current macOS:

| Initiator | License / cost | Notes |
|---|---|---|
| ATTO Xtend SAN | Commercial (paid) | Maintained macOS DriverKit/system extension for Intel and Apple Silicon; primarily targets block disks rather than MMC optical drives. |
| Studio Network Solutions globalSAN | Commercial (paid) | Historically kext-based; verify current macOS compatibility before purchasing. |
| KernSafe iSCSI Initiator X | Commercial (paid) | Commercial third-party initiator. |
| `iscsi-osx` / `iSCSIInitiator` | Open source (free) | Archived/unmaintained kernel extension; requires lowering SIP and does not work reliably on modern macOS. |

For modern macOS, use SMB (or `LanDiscMenu` with `hdiutil attach` when you need a local ISO/HFS disk image mount).

## iSCSI

The target is off by default. Set `iscsi.enabled: true`. It listens on TCP 3260 unless changed. It is meant for a private LAN. CHAP is not required by default.

Targets:

- `iqn.2026-12.productions.crazyp.landisc:disc1` through `discN`

The backing file is `slots/<slot>/raw/disc.iso`, the data track as 2048-byte sectors. Audio tracks are not delivered as raw 2352-byte sectors.

### MMC CD-ROM/DVD device

Each slot is presented as a SCSI MMC CD-ROM (peripheral device type 5, removable). Images larger than about 450,000 sectors (bigger than a 99-minute CD) are reported as DVD-ROM (profile 0x0010) instead of CD-ROM (profile 0x0008).

Supported commands:

| Command | Response |
|---|---|
| INQUIRY | Standard data (type 5, RMB set), VPD pages 0x00, 0x80 (serial `LANDISC-<SLOT>`), and 0x83 |
| TEST UNIT READY | UNIT ATTENTION 06/28/00 once per initiator after a swap or eject (including across reconnects) and on first contact after a server restart; NOT READY 02/04/01 while loading; NOT READY 02/3A/00 when the slot is empty |
| REQUEST SENSE | Current sense: media change, no medium, or no sense |
| READ CAPACITY(10) | Last LBA and 2048-byte block size |
| READ(10), READ(12) | 2048-byte sectors; LBA out of range returns 05/21/00 |
| READ TOC/PMA/ATIP | Formats 0, 1, and 2, in LBA or MSF (format 2 is always MSF) |
| GET CONFIGURATION | Current profile plus Profile List, Core, Morphing, Removable Medium, Random Readable, and CD Read features |
| READ DISC INFORMATION, READ TRACK INFORMATION | One complete session with one data track |
| GET EVENT STATUS NOTIFICATION | Polled media class: NewMedia (2) after a swap or load, MediaRemoval (3) after an eject |
| MODE SENSE(6), MODE SENSE(10) | Pages 0x01, 0x0E, 0x2A (capabilities), and 0x3F (all); write-protect bit set |
| MODE SELECT(6), MODE SELECT(10) | Changes the read error recovery page 0x01; see [Protected discs](protected-discs.md) |
| PREVENT/ALLOW MEDIUM REMOVAL, START STOP UNIT, MECHANISM STATUS | Accepted |
| REPORT LUNS | LUN 0 only |
| Anything else | ILLEGAL REQUEST 05/20/00 |

### Linux (open-iscsi)

```bash
sudo iscsiadm -m discovery -t sendtargets -p <server>:3260
sudo iscsiadm -m node -T iqn.2026-12.productions.crazyp.landisc:disc1 -p <server>:3260 --login
lsblk            # the slot shows up as /dev/srN
sudo mount -t iso9660 -o ro /dev/srN /mnt
```

Live check (Debian 13 guest in QEMU, open-iscsi 2.1.11): `disc1` appeared as `/dev/sr1`, "LanDisc Virtual CD-ROM", SCSI type 5. It mounted as ISO 9660, and the SHA-256 of every file matched the source (41 files on disc A, 26 files on disc B). After a hot-swap from disc A to disc B, udev reported `DISK_MEDIA_CHANGE=1` on `/dev/sr1` and the new label `LANDISC_B`. After an eject, reads failed with "No medium found". After a reload, disc A mounted again with matching checksums.

### Windows 2000 and XP (Microsoft iSCSI Initiator)

See [Windows 2000/XP iSCSI how-to](windows-iscsi.md). Status: live tested on Windows XP SP3 and Windows 2000 SP4 with Microsoft iSCSI Initiator 2.08. On both, `disc1` appeared as a CD-ROM drive, every file matched by SHA-256 (41 on disc A, 26 on disc B), a hot-swap to disc B showed the new disc, an eject showed an empty drive, and a reload of disc A matched again. On the first Windows 2000 test machine the vendor installer failed in its WMI step and rolled back, so the initiator was installed by hand. On a fresh Windows 2000 SP4 install the unchanged vendor installer succeeded, including after a reboot.

## RetroNAS PXE chainload

Add a chainload entry from RetroNAS `pxe-rebuild-menu.sh` to the LanDisc iPXE menu:

```ipxe
:landisc
chain http://${next-server}:8080/boot/landisc.ipxe?arch=${arch}&platform=${platform}&manufacturer=${manufacturer}&product=${product}&mac=${mac}&return=tftp://${next-server}/pxe/ipxe/menu.ipxe || goto start
```

The menu shows the detected machine, highlights a recommended installer when the library has matching media, lists loaded slots, and can load a library image into the `install` slot. Normal boot uses `sanboot --drive 0x81`. The keep option uses `sanboot --keep` and then boots the local disk, for installers that need the virtual CD attached.

`GET /boot/ipxe-load?slot=install&image=<urlencoded>&keep=0|1&return=<urlencoded>` loads the image and returns an iPXE script that runs `sanboot` against `iscsi:${next-server}:3260::0:iqn.2026-12.productions.crazyp.landisc:install`.

## Mac OS 9 NetBoot and /boot/mac

Classic Macs that can open a web page can use `http://<host>:8080/boot/mac`. The page is HTML 3.2 and groups installers by era: 68k, PowerPC OS 8/9, PowerPC OS X, and Intel. A recommendation is shown when the catalog or MAC matches. Each Load button puts that image in the `install` slot.

For a co-located RetroNAS host, point Samba and Netatalk at the stable view links instead of publishing LanDisc's own SMB or AFP ports:

- `<data_dir>/views/disc1` through `disc4`, `<data_dir>/views/install`, and `<data_dir>/views/_LANDISC`
- `<data_dir>/views-mac/<slot>` for the Mac AppleDouble views

## BeigeBoot

BeigeBoot can map LanDisc shares by IP. Use drive letters `D:` through `G:` for `disc1` through `disc4`, and `L:` for the control share. Set the host with `SET LANDISC_HOST=<ip>` and connect to `\\%LANDISC_HOST%\disc1` and the other slot shares, including `\\%LANDISC_HOST%\install`.

`GET /api/v1/status` reports `install_slot`, `iscsi_iqn_prefix`, `iscsi_port`, and `shares`. `GET /api/v1/slots/<name>?hash=1` adds a SHA-256 of the loaded image, cached by image size and modification time, for readiness checks.

## Optional hardware lookup

Live lookup is off by default. Enable it only if you want unknown machines identified through SearXNG and an OpenAI-compatible chat endpoint:

```yaml
boot:
  install_slot: install
  hardware_db_path: ""
  lookup:
    enabled: false
    searxng_url: ""
    llm_url: ""
    llm_api_key: ""
    llm_model: ""
    timeout: 8s
```

Environment overrides are `LANDISC_BOOT_SEARXNG_URL`, `LANDISC_BOOT_LLM_URL`, `LANDISC_BOOT_LLM_API_KEY`, and `LANDISC_BOOT_LLM_MODEL`. When `RETRONAS_AI_LOOKUP_ENABLED=1`, unset values fall back to `RETRONAS_SEARXNG_URL`, `RETRONAS_LLM_URL`, `RETRONAS_LLM_API_KEY`, and `RETRONAS_LLM_MODEL`. RetroNAS can keep those shared values in `/etc/retronas/ai-lookup.env`. Do not commit keys.

Seen clients are stored in `<data_dir>/clients.json`, keyed by MAC address. Pin a client with `PUT /api/v1/boot/clients/<mac>`.

## App and game disc catalog and auto-mount

LanDisc ships a built-in catalog of 124 retro apps and games that want their CD present, covering MS-DOS, Windows 3.1, Windows 95/98/XP, and Classic Mac OS. Controllers can ask which disc a program needs and mount it before launch.

Matching uses three layers:

1. The built-in catalog, merged by `id` with an optional user catalog from `apps.catalog_path` (JSON or YAML).
2. Per-client app-to-image rules saved in `<data_dir>/app-rules.json`, keyed by client id or MAC address.
3. An optional live lookup, off by default, that reuses `boot.lookup` and the RetroNAS ai-lookup environment.

User and client rules always win over built-in and live results. Live results are cached in `<data_dir>/app-lookup-cache.json` and never overwrite rules.

Endpoints:

- `GET /api/v1/apps/catalog?os=<family>&q=<text>` lists catalog entries. `os` is one of `dos`, `win31`, `win95`, `win98`, `winxp`, or `mac-classic`.
- `GET /api/v1/apps/match?exe=<exe>&folder=<folder>&os=<family>&client=<id>` returns the matched rule or catalog entry, ranked library images, the chosen `image`, and `recommended_slot` (default `disc1`). Programs are matched by executable or Mac app name, case-insensitive. Generic names such as Diablo II's `Game.exe`, and names shared by several titles, use the `folder` hint to tell titles apart. Library images match verified volume labels first (including edition labels such as `QUAKE101` and `QUAKE106`). Generic labels such as `DISK1`, and entries without labels, fall back to title and file name matching.
- `GET /api/v1/apps/clients/<id>/rules` reads a client's saved rules.
- `PUT /api/v1/apps/clients/<id>/rules` replaces them. Send `{"rules":[{"exe":"game.exe","folder":"Diablo II","os":"win98","image":"games/d2.iso","slot":"disc1"}]}` or a bare JSON array. A rule may set `folder`, `os`, `app_id`, and `slot`.
- `POST /api/v1/apps/launch` with `{"exe":"quake.exe","folder":"","os":"dos","client":"","slot":"disc1","image":""}` mounts the matched disc, or the explicit `image`, into `slot` (default `disc1`, or the slot saved in a client rule). It returns the slot state, the mounted image, and the match metadata. It returns 404 when nothing matches.

### Detecting programs that need a disc

`POST /api/v1/apps/detect` checks a list of installed programs and reports which ones need their CD. Each item may include `name`, `exe`, `folder`, `files` (file names in the install folder), and `config_snippets` (lines from INI, CFG, or BAT files).

It checks three layers:

1. **Catalog or client rule.** A program that matches the catalog or a saved client rule gets `requires_disc: "yes"` with `confidence: "catalog"`.
2. **Heuristics.** For unlisted programs, copy-protection and disc-check files (SafeDisc `SECDRV.SYS`, `CLCD16.DLL`, `CLCD32.DLL`, `00000001.TMP`, `DRVMGT.DLL`; SecuROM `CMS16.DLL`, `CMS32_95.DLL`, `CMS32_NT.DLL`; LaserLock `LASERLOK.IN`; `CDCHECK.DLL`, `CDROM.CFG`, `CD.INI`, `DISC1.ID`) or config lines that point at a CD (`CDROM=`, `CDPATH=`, `CDDRIVE=`, `MSCDEX`, `INSERT CD`, or a `D:\` style path next to words like `cd`, `disc`, `video`, or `audio`) give `requires_disc: "likely"` with `confidence: "heuristic"`.
3. **Library cross-match.** If a library image matches the program by volume label, title, or file name, it is attached as `suggested_image`. A program still marked `unknown` becomes `likely` with `confidence: "library_match"`.

Programs marked `yes` or `likely` include a `suggested_rule` that can be saved with `PUT /api/v1/apps/clients/<id>/rules`. The response also has a `summary` with `total`, `yes`, `likely`, and `unknown` counts.

```bash
curl -X POST -H 'Content-Type: application/json' \
  -d '{"os":"dos","items":[{"name":"Duke Nukem 3D","exe":"DUKE3D.EXE","folder":"C:\\DUKE3D"},{"name":"My Racer","exe":"RACER.EXE","files":["RACER.EXE","SECDRV.SYS"]}]}' \
  http://landisc.local:8080/api/v1/apps/detect
```

```json
{"results":[
  {"name":"Duke Nukem 3D","exe":"DUKE3D.EXE","requires_disc":"yes","confidence":"catalog","app_id":"dos-duke-nukem-3d","reasons":["listed in the disc catalog as Duke Nukem 3D (Atomic Edition)"]},
  {"name":"My Racer","exe":"RACER.EXE","requires_disc":"likely","confidence":"heuristic","reasons":["found SafeDisc driver SECDRV.SYS"]}
],"summary":{"total":2,"yes":1,"likely":1,"unknown":0}}
```

```yaml
apps:
  catalog_path: ""
  lookup:
    enabled: false
```

Environment overrides are `LANDISC_APPS_CATALOG_PATH` and `LANDISC_APPS_LOOKUP_ENABLED`. The lookup uses the same SearXNG and OpenAI-compatible settings as the hardware lookup. Do not commit keys.
