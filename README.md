# LanDisc

[![CI](https://github.com/CraZyP-industries/landisc/actions/workflows/ci.yml/badge.svg)](https://github.com/CraZyP-industries/landisc/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/CraZyP-industries/landisc)](https://github.com/CraZyP-industries/landisc/releases/latest)

Open-source multi-ISO network CD-ROM/DVD server for MS-DOS, Windows, Classic Mac OS, and modern macOS and PCs, with client-side hot-swapping. It also helps modern computers that have no disc drive, and software that needs its disc in the drive.

LanDisc turns a folder of disc images into a virtual multi-disc changer. It has eight slots by default (`disc1` to `disc8`), and each slot can hold a different ISO at the same time. Clients see each slot as a normal network folder. You can swap, load, or eject the disc in any slot from the client itself, even from plain MS-DOS.

LanDisc reads ISO 9660, Joliet, Rock Ridge, UDF, BIN/CUE, and Classic Mac HFS/HFS+ images in userspace and writes each loaded image into a normal folder (the slot view). It never uses kernel loop mounts, FUSE, or a privileged container.

> Status: [v0.6.0](https://github.com/CraZyP-industries/landisc/releases/tag/v0.6.0). Multi-arch images (`linux/amd64` and `linux/arm64`) are published to GHCR as `ghcr.io/crazyp-industries/landisc` and `ghcr.io/crazyp-industries/landisc-afp`. The `0.6` tag follows the latest 0.6.x release. See [CHANGELOG.md](CHANGELOG.md) and [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Quick start

Run LanDisc in about 60 seconds with the prebuilt images:

```sh
git clone https://github.com/CraZyP-industries/landisc.git
cd landisc
mkdir -p isos cache
cp examples/landisc.yaml landisc.yaml
cp /path/to/your/*.iso isos/        # subfolders such as isos/dos/ are fine
docker compose pull && docker compose up -d
```

Then open `http://<server>:8080/` and map `\\<server>\disc1` from a client.

- **Classic Mac OS over AFP:** add the optional Netatalk sidecar with `docker compose --profile afp pull && docker compose --profile afp up -d`.
- **Build from source instead:** use `docker compose up --build` (add `--profile afp` to build the sidecar too).
- **Pin a version:** set `LANDISC_IMAGE` or `LANDISC_AFP_IMAGE`, for example `LANDISC_IMAGE=ghcr.io/crazyp-industries/landisc:0.6.0`.

Host networking is the default in `compose.yml` because DOS and Windows 9x find `\\LANDISC` by NetBIOS broadcast, which does not cross a Docker bridge. If you use bridge networking, connect by IP address instead.

## Quick start (binary)

```sh
go build -o landiscd ./cmd/landiscd
LANDISC_LIBRARY_PATH=$PWD/isos LANDISC_SERVER_DATA_DIR=$PWD/cache LANDISC_SMB_ENABLED=false ./landiscd serve
```

Install Samba (`smbd` and `nmbd`) and leave SMB enabled to serve shares. LanDisc writes its own `smb.conf` under the data directory and supervises Samba.

Useful commands:

| Command | What it does |
|---|---|
| `landiscd serve --config landisc.yaml` | Run the server |
| `landiscd scan --config landisc.yaml` | List indexed images |
| `landiscd smbconf --config landisc.yaml` | Print the generated `smb.conf` |
| `landiscd config check --config landisc.yaml` | Validate and print the effective config |
| `landiscd slot list \| load <slot> <image> \| eject <slot>` | Control a running server through its API |
| `landiscd healthcheck` | Exit 0 when the HTTP server answers |

## Shares

| Share | Access | Contents |
|---|---|---|
| `disc1` .. `disc8` | read-only, guest | The disc currently loaded in that slot |
| `landisc` | read-only, guest | All slots as subfolders |
| `images` | read-only, guest | The raw ISO files in the library |
| `_LANDISC` | writable, guest | Control folder for swapping discs |

The generated `smb.conf` allows SMB1 (CORE, LANMAN, NT1) for DOS and Windows 9x and SMB2/3 for modern clients.

## Swapping discs from the client

All four control surfaces call the same slot engine.

### 1. Legacy web UI (HTML 3.2, no JavaScript)

Open `http://<server>:8080/` or `http://<server>:8080/legacy`. Pick **Change** next to a slot, choose an image, and press **Load** or **Eject**. Works in IE 3 on Windows 95, Netscape on Mac OS 8, and Lynx or Arachne on DOS.

### 2. Modern web UI and REST API

The modern UI is at `http://<server>:8080/ui`.

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/status` | Version, uptime, services, slot count |
| GET | `/api/v1/images` | Library images (`?q=`, `?platform=`) |
| GET | `/api/v1/slots` | All slots |
| GET | `/api/v1/slots/{slot}` | One slot |
| POST | `/api/v1/slots/{slot}/load` | Load an image: `{"image":"dos/doom2.iso"}` or `image=` form field |
| POST | `/api/v1/slots/{slot}/eject` | Eject a slot |

```sh
curl -X POST -H 'Content-Type: application/json' \
  -d '{"image":"dos/doom2.iso"}' http://landisc:8080/api/v1/slots/disc1/load
```

### 3. Telnet menu (port 2323)

```sh
telnet landisc 2323
```

Use the numbered menu (`L` load, `E` eject, `B` browse, `S` status, `Q` quit), or type one-line commands:

```text
LIST
STATUS
LOAD 1 dos/doom2.iso
LOAD disc2 #3
EJECT 1
QUIT
```

Slots can be named (`disc1`) or numbered (`1`). Images can be a path, a unique file name, or a library number such as `#3`.

### 4. `_LANDISC` control folder (for pure MS-DOS)

Map the writable control share, for example `NET USE Z: \\LANDISC\_LANDISC`.

- Edit `Z:\COMMAND.TXT` in DOS `EDIT`, write one command per line (`LOAD disc1 dos/doom2.iso`), and save. LanDisc runs the commands, writes the outcome to `RESULT.TXT`, and resets `COMMAND.TXT`.
- Or copy a marker from `Z:\PICK` into `Z:\SLOTS\DISC1` to load that image, for example `COPY Z:\PICK\0002-DOOM2.ISO Z:\SLOTS\DISC1`. Create `Z:\SLOTS\DISC1\EJECT.TXT` to eject.
- Or use the batch helper shipped in the share: `LANDISC LOAD 1 DOOM2.ISO`, `LANDISC EJECT 1`, `LANDISC STATUS`. Source: [dos/LANDISC.BAT](dos/LANDISC.BAT).

`STATUS.TXT` and `LIBRARY.TXT` in the share show the current slots and the numbered library.

## Disc image formats

LanDisc also indexes floppy, nibble, flux and hard-disk images from Apple II, Classic Mac, Commodore, Amiga, Atari and other retro machines, and serves them as raw files. See [docs/formats.md](docs/formats.md) for the full format list.

| Format | Files | Notes |
|---|---|---|
| ISO 9660, Joliet, Rock Ridge | `.iso`, `.img` | PC view uses Joliet, then Rock Ridge, then plain ISO 9660 names |
| UDF (ISO/IEC 13346 / OSTA UDF) | `.iso` | UDF-only DVD/CD images. On ISO 9660 + UDF bridge discs the ISO 9660/Joliet tree is used for the PC view |
| BIN/CUE | `.cue` + `.bin` | MODE1/2048, MODE1/2352, MODE2/2352 (Form 1), MODE2/2336. Multi-track data+audio discs use the first data track for the file views; over iSCSI the audio tracks are kept (see [docs/cd-audio.md](docs/cd-audio.md)). Audio-only CDs can be loaded for iSCSI. Multi-FILE sheets are supported. A `.bin` referenced by a `.cue` is not listed twice; a standalone `.bin` is indexed on its own |
| Classic Mac HFS / HFS+ / HFSX | `.iso`, `.img`, `.toast`, `.bin/.cue` | Mac/PC hybrid discs (Apple Partition Map + HFS) give a PC view from ISO 9660 and a Mac view from HFS |
| Alcohol 120% MDS/MDF | `.mds` + `.mdf` | Sessions, tracks, pregaps and subchannel come from the `.mds` descriptor. 2352-byte and 2448-byte sectors are read as stored; 2048, 2336 and 2324-byte sectors are rebuilt into raw sectors. See [docs/protected-discs.md](docs/protected-discs.md) |
| CloneCD | `.ccd` + `.img` (+ `.sub`) | Raw sectors, the recorded table of contents and subchannel data |

Each loaded slot gets two views under the data directory:

- `slots/<slot>/pc/`: the PC view (data forks, PC file names). This is what the SMB shares serve.
- `slots/<slot>/mac/`: the Mac view. For HFS/HFS+ discs it keeps HFS names, and each file with a resource fork or Finder info gets an AppleDouble v2 sidecar `._<name>` holding the resource fork, Type/Creator codes and Finder flags. For other discs it is the same tree as the PC view.

Set `views.mac_appledouble: false` to skip the sidecars. You can browse the views over HTTP at `/slots/<slot>/` (PC) and `/mac/<slot>/` (Mac).

## Classic Mac OS and AFP (optional sidecar)

The Netatalk sidecar serves the Mac views over AFP (TCP port 548). It is behind the `afp` Compose profile, so the default `docker compose up` stays lean.

```sh
docker compose --profile afp pull && docker compose --profile afp up -d
```

Then on Mac OS 8.1 to 9.2.2: Chooser, AppleShare, "Server IP Address", and connect as Guest. Open the `LanDisc Mac` volume; each slot is a folder `<slot>/mac`. Mac OS 7.5 to 8.0 needs AppleShare Client 3.7 or later with Open Transport for AFP over TCP. AppleTalk-only System 7 setups need the RetroNAS bridge.

The sidecar config is [docker/netatalk/afp.conf](docker/netatalk/afp.conf) (`appledouble = v2`, `ea = ad`, read-only). Modern macOS clients can also read resource forks over SMB, because Samba is configured with `vfs_fruit` in Netatalk AppleDouble mode.

## Web UIs

| Route | UI | For |
|---|---|---|
| `/` and `/legacy` | HTML 3.2 retro UI, no JavaScript | Vintage browsers (IE 3-5, Netscape 4, Arachne, Lynx) |
| `/app/` and `/ui/` | Modern HTML5 UI | Current browsers |

The modern UI has slot cards with Load/Eject, library search, platform and format filters, format and platform badges, disc details, view-cache status, and live updates over Server-Sent Events (`/api/v1/events`). It is embedded in the binary and loads nothing from the internet, so it works on an offline LAN.

## Client quick-start

| Client | Connect | Swap discs | Details |
|---|---|---|---|
| MS-DOS | `LANDRV.SYS` + `SHSUCDX` over the NetDrive server (recommended CD-ROM driver), or `NET USE E: \\LANDISC\DISC1` (Microsoft Network Client 3.0) | `LANDISC.EXE REFRESH` / `ATTACH`, `_LANDISC` control share, or `LANDISC.BAT` | [docs/clients.md](docs/clients.md#landrvsys-recommended-ms-dos-cd-rom-driver) |
| Windows 95/98/ME | Map `\\LANDISC\disc1` over SMB1 | HTML 3.2 UI in Internet Explorer, Telnet, or `_LANDISC` | [docs/clients.md](docs/clients.md#windows-9x) |
| Windows XP | Map `\\LANDISC\disc1`; optional iSCSI CD-ROM LUN | Web UI, Telnet, or `_LANDISC` | [docs/clients.md](docs/clients.md#windows-xp-and-later) |
| Classic Mac OS (System 7 to OS 9) | AFP sidecar: `docker compose --profile afp up -d`, then Chooser, AppleShare | HTML 3.2 UI or `/boot/mac` for installers | [docs/clients.md](docs/clients.md#classic-mac-os) |
| Modern macOS / Linux | Finder `smb://<server>/disc1`, or `smbclient` on Linux | Modern UI at `/app/` or the REST API | [docs/clients.md](docs/clients.md#modern-macos) |

More notes for each client are below.

## Client guides

**MS-DOS (Microsoft Network Client 3.0).** Map a slot with `NET USE E: \\LANDISC\DISC1`, or use the IP address if NetBIOS names do not resolve. Swap discs with the `_LANDISC` share or `LANDISC.BAT`. Games that need a real CD-ROM drive letter should use `LANDRV.SYS` (below). The `images` share with `SHSUCDHD` and `SHSUCDX` also works when the share is mapped.

#### Known Issue (MS-DOS `NETDRIVE.SYS` CD-ROM)

LanDisc can also serve MS-DOS over the optional mTCP NetDrive server (see [docs/clients.md](docs/clients.md#mtcp-netdrive-virtual-cd-rom-and-floppy-drives)). NetDrive floppy and disk images work cleanly in MS-DOS and FreeDOS. However, the stock closed-source `NETDRIVE.SYS` (tested with the 2026-12-23 release) currently hangs on CD-ROM directory reads (`DIR D:`) because its CD read wait loop runs with CPU interrupts disabled (`IF=0`). The same hang happens against the official mTCP reference server, so it is not caused by LanDisc.

We are reporting this upstream to mTCP. On v0.3.0, MS-DOS users should use SMB (the `_LANDISC` control share) or EtherDFS for CD-ROMs.

#### Recommended MS-DOS CD-ROM driver: `LANDRV.SYS`

Since v0.4.0, the recommended MS-DOS CD-ROM driver is `LANDRV.SYS`, a tiny clean-room MIT-licensed CD-ROM device driver in [drivers/dos/landrv](drivers/dos/landrv). It works with `SHSUCDX` or `MSCDEX` and talks to the LanDisc NetDrive server (UDP port 2002) through any Crynwr-compatible packet driver. It uses about 6 KB of resident memory, and 0 KB of conventional memory when loaded with `DEVICEHIGH`. Disc swaps from iOS, the web UI, or DOS show up as a normal media change, and `LANDISC.EXE` adds `DRIVE`, `ATTACH`, `DETACH`, and `REFRESH` commands. Every network wait has a timeout, so a missing server returns "Drive not ready" instead of hanging.

Keep `NETDRIVE.SYS` for floppy and disk images, which it serves as normal drive letters. See [docs/clients.md](docs/clients.md#landrvsys-recommended-ms-dos-cd-rom-driver) for setup.

**Windows 95/98/ME.** Map `\\LANDISC\disc1` to a drive letter. Swap with the HTML 3.2 UI in Internet Explorer, the built-in Telnet client, or the `_LANDISC` share.

**Windows 2000/XP.** Same as Windows 9x. The web UI works in IE 5/6.

**Windows 7/10/11.** Use SMB2/3 and the modern UI. Modern Windows turns off guest logons by default, so enable insecure guest logons or connect with a user account.

**Classic Mac OS 8/9.** Start the AFP sidecar (`docker compose --profile afp up -d`) and connect with Chooser, AppleShare, "Server IP Address". Resource forks and Type/Creator come from the Mac view. Macs can also use HTTP (`http://<server>:8080/mac/disc1/`) and the HTML 3.2 UI in Netscape or IE, or SMB if an SMB client is installed.

**Mac OS X and modern macOS.** Connect with `smb://<server>/disc1` in Finder, use the modern UI, or download raw ISOs from `http://<server>:8080/images/`.

After any swap, refresh the folder on the client (F5 in Windows Explorer, or reopen the folder on a Mac), because clients cache directory listings.

## Configuration

See [examples/landisc.yaml](examples/landisc.yaml). Environment variables override the file, for example `LANDISC_SLOTS_COUNT=4`, `LANDISC_LIBRARY_PATH=/isos`, `LANDISC_SMB_ENABLED=false`.

## Development

```sh
go test -race ./...
go build ./cmd/landiscd
go build ./cmd/landisc-rip   # rip a physical disc to an image, see docs/disc-rip.md
```

## CD audio and ripping discs

- **CD audio:** mixed-mode and audio CDs keep their audio tracks over iSCSI, and PLAY AUDIO, PAUSE/RESUME and STOP are emulated as play status without sound. See [docs/cd-audio.md](docs/cd-audio.md).
- **Disc-to-image tool:** `landisc-rip` copies a disc in a local drive to BIN/CUE with raw sectors and subchannel, and keeps unreadable sectors unreadable. It refuses CSS/AACS-encrypted discs. See [docs/disc-rip.md](docs/disc-rip.md).

## Optional SafeDiscShim for Windows 10 and 11

The server's /clients/ page offers the separate SafeDiscShim compatibility tool. The Windows tray client asks before downloading or installing it. See [SafeDiscShim](docs/safediscshim.md) for limitations and setup. For discs with protection that checks for the original disc, see [Protected discs](docs/protected-discs.md).

## License

See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for separate third-party software.

MIT. See [LICENSE](LICENSE). Copyright (c) 2026 CraZyP Industries LLC.

The MIT License covers the source code only. The LanDisc name, the CraZyP names, and the official logo and app icon artwork are reserved to CraZyP Industries LLC. See [TRADEMARKS.md](TRADEMARKS.md).

### Mobile apps

The source for the iOS controller app in [clients/ios](clients/ios) is MIT open source, and the web UI is free for everyone. The official signed App Store and Google Play builds will be sold as a low-friction, one-time Paid Convenience Build to support LanDisc development. Forks and third-party builds on app stores should use their own name, bundle or package ID, and icon, as described in [TRADEMARKS.md](TRADEMARKS.md).

## Phase 3: iSCSI CD-ROM

Optional userspace iSCSI target. Enable it in `landisc.yaml`:

```yaml
iscsi:
  enabled: true
  listen: ":3260"
```

Each slot is a CD-ROM target named `iqn.2026-12.productions.crazyp.landisc:disc1` and so on. The LUN serves `slots/<slot>/raw/disc.iso` (2048-byte sectors). A swap or eject reports UNIT ATTENTION so the initiator can notice the new disc. See [docs/clients.md](docs/clients.md).

`dos/LANDISC.C` is an optional DOS client sketch that prints an HTTP `/do` request. It is not required.

## UDIF disk images

LanDisc reads `.dmg` UDIF images, including zlib-compressed UDZO and bzip2-compressed UDBZ files. GPT and Apple Partition Map wrappers are followed to the HFS or HFS+ volume. LZFSE and ADC compressed images return an unsupported-codec error.

## iSCSI eject delay

When `iscsi.eject_delay` is greater than zero, a swap or eject leaves the CD-ROM LUN without medium for that duration. After the delay, the new disc becomes ready and the next command reports a medium change.

## Network Boot & Hardware Recommender

LanDisc adds a dedicated `install` slot next to the disc slots, so a network-booted machine can load an installer without disturbing the other discs.

- **iPXE:** `/boot/landisc.ipxe` shows the detected machine, highlights a recommended installer when the library has matching media, lists loaded slots, and can load a library image into `install`. RetroNAS can chainload it from its PXE menu.
- **Classic Mac OS:** `/boot/mac` is an HTML 3.2 picker that groups installers by era (68k, PowerPC OS 8/9, PowerPC OS X, and Intel).
- **Boot & Clients tab:** the modern Web UI at `/app/` has a **Boot & Clients** tab with the boot links, machines LanDisc has seen (keyed by MAC address), pinning a label, OS family, or recommended installer per client, adding a client by MAC, and a searchable hardware catalog.
- **Hardware catalog:** an embedded catalog of 51 machines recommends an installer from the manufacturer and product. You can merge your own entries with `boot.hardware_db_path`.
- **Optional live lookup:** off by default. If enabled, unknown machines can be identified through SearXNG and an OpenAI-compatible endpoint (LiteLLM), including the shared RetroNAS settings in `/etc/retronas/ai-lookup.env`. Never commit API keys.

See [docs/clients.md](docs/clients.md) for the RetroNAS chainload entry, `/boot/mac`, and lookup settings.

---

<p align="center">
  <sub>LanDisc is made by <a href="https://crazypproductions.com">CraZyP Productions</a> and <a href="https://crazypindustries.com">CraZyP Industries</a>. Released under the <a href="LICENSE">MIT License</a>.</sub>
</p>
