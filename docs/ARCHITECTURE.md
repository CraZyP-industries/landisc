# LanDisc Architecture and Protocol Specification

**Project:** LanDisc, an open-source network CD-ROM / ISO server
**Home:** CraZyP Productions, `github.com/CraZyP-industries/landisc` (the repo does not exist yet; nothing has been created)
**Status:** Draft v0.1, written December 28, 2026 (ET), ready to build from
**License target:** MIT, matching the other public CraZyP-industries repos

---

## 0. Summary

LanDisc is one small server that turns a folder of disc images into a **virtual multi-disc changer**. It has N slots (`disc1`..`discN`, or named slots). Each slot holds one image, and every slot is visible to clients at the same time.

- **Language:** Go. It builds one static binary, `landiscd`, that runs the slot engine, the image parsers, the control plane (web UIs, REST API, Telnet menu, magic control share logic) and the process supervisor.
- **Legacy file serving:** **Samba** (`smbd` + `nmbd`) runs as a child process in the same container. It is the only practical server that speaks SMB1 (CORE / LANMAN / NT LM 0.12) to MS-DOS and Windows 9x **and** SMB2/3 to modern Windows and macOS. The pure-Go SMB servers checked for this spec (for example `go-filesystems/smb`, `gosamba`) speak SMB2/3 only.
- **No kernel mounts:** LanDisc reads ISO 9660, Joliet, Rock Ridge, UDF, HFS and HFS+ **in userspace**. When an image is loaded into a slot, LanDisc writes that image's file tree into a normal directory, the **slot view**. Samba, Netatalk, HTTP, FTP and WebDAV then serve that directory like any other folder. This needs no `mount -o loop`, no FUSE and no privileged container.
- **True CD-ROM emulation (optional):** `landiscd` has its own built-in userspace Go iSCSI target (`internal/iscsi/iscsi.go`) that serves each slot as an iSCSI LUN with SCSI device type `cd` (peripheral type 0x05). This works in an unprivileged container. Kernel LIO cannot do it: LIO always reports type 0x00 (disk).
- **Classic Mac OS:** an optional **Netatalk sidecar** container serves AFP over TCP (port 548) from the Mac slot views, which keep resource forks, Type/Creator and Finder flags as AppleDouble files. AppleTalk/DDP for older System 7 setups comes from the **RetroNAS VM** integration, because AppleTalk needs a kernel stack.
- **Client-side swapping** works from every target OS through at least one of these:
  - the HTML 3.2 web UI
  - the Telnet menu
  - the `_LANDISC` magic control share, where you edit `COMMAND.TXT` or copy a small trigger file
  - `LANDISC.BAT` / `LANDISC.EXE` on DOS
  - the modern web UI or REST API

---

## 1. Goals and non-goals

### 1.1 Requirements (from Paul)

| # | Requirement | How the design meets it |
|---|---|---|
| R1 | Clients: MS-DOS, Windows 95/98/ME/2000/XP/7/10/11, Classic Mac OS (System 7 / 8 / 9), Mac OS X / modern macOS | SMB1 + SMB2/3 (Samba), AFP (Netatalk sidecar or RetroNAS), HTTP/FTP fallbacks, optional iSCSI CD-ROM (§5) |
| R2 | Several ISOs mounted at the same time | N slot views, each exported as its own share `disc1`..`discN` (plus one combined `landisc` share) and optionally its own iSCSI CD LUN (§4) |
| R3 | Swap, eject or change the ISO in any slot **from the client**, including vintage OSes | Four control tiers: HTML 3.2, modern UI + REST, Telnet, `_LANDISC` magic share (§6) |
| R4 | Docker-first, unprivileged, no loop mounts or kernel modules for core operation | Userspace parsers plus materialized slot views; Samba in userspace plus the built-in Go iSCSI target (§4, §8) |
| R5 | RetroNAS installer module later, bridging slots into Netatalk/AFP and RetroNAS shares | `integrations/retronas/` module plan (§9) |

### 1.2 Non-goals (v1)

- Writing to discs. Every slot is read-only.
- Running inside a privileged container, or using FUSE. FUSE stays an optional later optimization (§4.7).
- AppleTalk/DDP inside Docker. Use the RetroNAS VM bridge for that.
- Defeating copy protection. LanDisc never cracks, patches or bypasses a disc check. For raw images, the iSCSI drive reproduces a disc faithfully, including sectors stored as unreadable, so software that checks for its original disc sees the disc it expects. See [protected-discs.md](protected-discs.md). Plain mixed-mode and audio discs are partly covered (§4.6).
- CHD and NRG. These come later through a conversion step. MDS/MDF and CCD can be loaded, and the iSCSI drive reads their raw sectors. v1 reads `.iso`, `.bin/.cue`, `.img` (2048-byte sectors) and `.toast`.

---

## 2. Language and runtime

### 2.1 Decision: Go

| Criterion | Go | Rust |
|---|---|---|
| Static single binary, small container | Yes (`CGO_ENABLED=0`) | Yes |
| Idle RAM | ~15–30 MB for `landiscd` | Similar or lower |
| HTTP/1.0, HTML templates, Telnet, WebDAV, FTP | `net/http` handles HTTP/1.0 and HTTP/1.1; `golang.org/x/net/webdav`; FTP via a small library or ~500 lines of our own | Good crates, but more glue |
| Userspace ISO 9660 / Joliet / Rock Ridge | `github.com/go-filesystems/iso9660` (BSD-3) | `iso9660-rs` and others |
| Userspace UDF | `golift.io/udf` (BSD-3, a maintained fork of `mogaika/udf`) | `udf` crates |
| Classic HFS with resource forks | `github.com/tinyrange/trex/filesystem/hfs` (Apache-2.0) reads classic HFS with data and resource forks kept separate. It sits inside a larger module, so vendor or reimplement the reader if the dependency is too heavy | `atlas-hfs` (MPL-2.0), `fstool` |
| Cross-compiling linux/amd64 + arm64 | Trivial | Easy |
| Contributor pool for a retro hobby project | Large | Smaller |

Go wins on standard-library coverage for the legacy protocols (HTTP/1.0, raw TCP for Telnet) and on simple builds. Rust is a fine second choice, but it brings no protocol advantage here.

### 2.2 Exact components

| Concern | Component | Notes |
|---|---|---|
| Core daemon | Go 1.25+ (whatever the current stable release is), `CGO_ENABLED=0` | Binary `landiscd`. Subcommands: `serve`, `scan`, `slot`, `library`, `config check`, `healthcheck`, `version` |
| ISO 9660 / Joliet / Rock Ridge | `github.com/go-filesystems/iso9660` | Decodes Joliet UCS-2 names, Rock Ridge NM/PX/SL and multi-extent files. Pin a version and run it against the fixture corpus (§10.4) |
| UDF (DVD, some CD-R) | `golift.io/udf` | Used when a UDF descriptor is found and the config prefers UDF, or when there is no ISO 9660 tree |
| HFS+ / HFSX | `github.com/go-filesystems/hfsplus` (BSD-3) for the catalog, **plus our own resource-fork reader** | The library states that resource forks are *not handled*. LanDisc reads the resource-fork extents from the catalog file record itself (inline extents plus the extents-overflow B-tree) |
| Classic HFS | `github.com/tinyrange/trex/filesystem/hfs`, or our own small reader | Must return both forks, Finder type/creator and Finder flags |
| Apple Partition Map / hybrid detection | Our own code (~200 lines) | Detect `ER` DDR at block 0 and `BD`/`H+` MDB/volume header at offset 1024 |
| BIN/CUE | Our own CUE parser and sector reader | Handles MODE1/2048, MODE1/2352, MODE2/2352 (Form 1), multi-FILE CUEs, and audio tracks |
| AppleDouble writer | Our own code | AppleDouble v2 sidecar files (§4.5) |
| SMB1/2/3 + NetBIOS | **Samba 4.x** from the Debian stable packages (`samba`, `samba-common-bin`) | Child process. Config generated by `landiscd` |
| iSCSI CD-ROM (optional) | Built-in userspace Go iSCSI target (`internal/iscsi`) | Runs inside `landiscd`, SCSI peripheral type 0x05 (CD-ROM) |
| AFP (optional) | **Netatalk 3/4** in a sidecar container | Reads the Mac slot views |
| Modern UI | Server-rendered Go `html/template` plus a small amount of vanilla JS | No Node build step |
| Legacy UI | Go `html/template`, HTML 3.2 output | §6.1 |
| Config | `gopkg.in/yaml.v3` | `landisc.yaml` |
| Logs | `log/slog` | JSON or text to stdout, which suits Docker |

### 2.3 Why Samba and not a Go SMB server

- MS-DOS with Microsoft Network Client 3.0 negotiates **CORE / COREPLUS / LANMAN 2.1** dialects.
- Windows 95/98/ME use **NT LM 0.12 (SMB1)** with LANMAN or NTLMv1 authentication.
- The pure-Go servers found (`github.com/go-filesystems/smb`, `github.com/ahmetozer/gosamba`) implement SMB2/3 only. `go-filesystems/smb` says outright that it "will not speak" SMB1.
- Samba is proven with these clients. RetroNAS already ships a legacy-friendly Samba profile, and LanDisc reuses those settings (§5.1).

Samba is a separate GPL program that `landiscd` starts as a child process. The iSCSI target is part of `landiscd` itself, so it is MIT like the rest of LanDisc's own code. The image must include the GPL license texts and a source offer.

---

## 3. System overview

```
                         ┌──────────────────────── LanDisc container (unprivileged) ───────────────────────┐
  library/ (ro)  ───────►│  landiscd (Go)                                                                  │
  .iso .bin/.cue         │   ├─ Library index (scan, metadata, platform tags)                              │
                         │   ├─ Image readers: ISO9660/Joliet/RR · UDF · HFS · HFS+ · BIN/CUE (userspace)  │
                         │   ├─ Slot engine: slot table, generations, materializer, state.json             │
                         │   ├─ Control plane: HTTP :8080 (HTML 3.2 + modern UI + REST + WebDAV + raw ISO) │
                         │   │                 Telnet :2323 · _LANDISC command watcher                     │
                         │   └─ Supervisor: smbd, nmbd; iSCSI :3260 (optional)                             │
                         │                                                                                 │
  state/ (rw)   ◄───────►│  slots/disc1/{pc,mac,raw}  slots/disc2/...   control/ (_LANDISC share)          │
                         │  smbd :445/:139   nmbd :137-138/udp   iSCSI :3260 (optional)                    │
                         └─────────────────────────────────────────────────────────────────────────────────┘
                                   │                                   │
              DOS / Win9x / NT / modern Windows / macOS (SMB)     Windows 2000+ / Linux (iSCSI CD LUN)
                                                                       │
                         ┌──── Netatalk sidecar (optional) ────────────┴──┐     ┌──── RetroNAS VM (optional) ────┐
                         │  afpd :548, AFP over TCP, reads slots/*/mac    │     │  Netatalk incl. AppleTalk/DDP, │
                         │  Classic Mac OS 7.5+ (AppleShare 3.7+) – OS X  │     │  Samba re-share, LIO (disk)    │
                         └────────────────────────────────────────────────┘     └────────────────────────────────┘
```

Data flow for a swap:

1. A client asks for a swap through any control tier. All tiers call the same `SlotManager.Load(slot, image)` function.
2. The slot engine opens the image with the right reader and writes a new view into `slots/.staging/<slot>-<gen>/`.
3. It swaps the view into place with `rename()`, which is atomic. The old view directory is renamed to `slots/.trash/` and deleted once nothing still has it open. Open Unix file handles keep working because the inode stays alive.
4. It updates `state.json`, regenerates the `_LANDISC` status files, and optionally updates the iSCSI slot state, which makes the built-in iSCSI target report a media-change unit attention.
5. It bumps the slot **generation**. Clients see the new files the next time they list the directory. See §4.4 for client caching.

---
## 4. Virtual Disc Slot Engine

### 4.1 Slots

- `slots.count` (default **8**) creates `disc1`..`discN`.
- `slots.names` can optionally define **named slots**, for example `[dosgames, win98, mac, doom]`. Names must match `^[a-z0-9][a-z0-9_-]{0,11}$`, because SMB1 share names are limited to 12 characters and DOS uppercases them.
- Each slot has this state:
  ```
  Slot {
    Name        string      // "disc1"
    Image       string      // library-relative path, "" when empty
    Generation  uint64      // increments on every load/eject
    State       enum        // empty | loading | ready | error
    LoadedAt    time
    LoadedBy    string      // "web", "telnet:192.168.1.50", "control-share", "api", "cli"
    Views       { PC: path, Mac: path, Raw: path }
    Label       string      // volume label / HFS volume name
    Format      string      // "iso9660+joliet", "iso9660+hfs-hybrid", "bin/cue mode2", "udf", ...
    LastError   string
  }
  ```
- State is saved to `/var/lib/landisc/state.json` (atomic write plus rename) and restored at startup. Slots are re-materialized only if their view directory is missing or the image changed (size + mtime + optional sha256).

### 4.2 Library

- `/library` is mounted read-only. LanDisc never writes to it.
- A scan walks the tree and records each image's path, size, mtime, format, volume label, detected platforms and whether it is a hybrid Mac/PC disc.
- **Platform tags** come from folder names (`library/dos/...`, `library/mac/...`), an optional `library/landisc-library.yaml` sidecar, and heuristics:
  - an HFS volume means Mac
  - `AUTORUN.INF` or PE files mean Windows
  - `SYSTEM.CNF` means PlayStation, which is indexed but not a target client
- The index is cached in `/var/lib/landisc/library.json`. It is rescanned on startup, every `library.rescan_interval`, on `SIGHUP`, and through the API or UI "Rescan" button.
- Uploads (modern UI or API) go to `library/uploads/`. This needs the library mounted read-write. Uploads are off by default.

### 4.3 Image readers (all userspace)

| Image | Detection | PC view source | Mac view source |
|---|---|---|---|
| ISO 9660 (.iso, 2048-byte sectors) | `CD001` at sector 16 | Joliet SVD if present, else Rock Ridge, else plain ISO 9660 | Same tree, unless HFS is present |
| ISO + Joliet | SVD with escape `%/E`, `%/C`, `%/D` | Joliet (long Unicode names) | |
| ISO + Rock Ridge | `SP`/`NM` system-use entries | Rock Ridge if there is no Joliet | |
| Hybrid Mac/PC | ISO 9660 **and** HFS `BD` (or HFS+ `H+`) at offset 1024, often with an Apple Partition Map `ER` at block 0 | ISO 9660 / Joliet | HFS / HFS+ partition, keeping both forks |
| HFS-only Mac CD | `BD` at 1024, no `CD001` | HFS data forks (so PC clients can still read the files) | HFS |
| BIN/CUE | `.cue` with `FILE ... BINARY` | First data track (MODE1/2048, MODE1/2352 at offset 16, MODE2/2352 Form 1 at offset 24) | Same, if the data track holds HFS |
| UDF | UDF VRS (`BEA01`, `NSR02`/`NSR03`) | UDF tree | UDF tree |
| Multi-session | Last session's volume descriptors | Last session | |

BIN/CUE sector extraction: for a 2352-byte raw sector, the 2048 bytes of user data start at byte 16 (MODE1) or byte 24 (MODE2 Form 1). The reader exposes an `io.ReaderAt` of 2048-byte logical blocks, and the ISO/HFS parsers run on top of it unchanged. The raw BIN is also hard-linked or copied into `slots/<slot>/raw/` for iSCSI and raw download (§4.6).

### 4.4 Materialized slot views (instead of loop mounts)

For each loaded slot, LanDisc writes:

```
/var/lib/landisc/slots/disc1/
  pc/                 # PC/Windows/DOS view: Joliet/Rock Ridge/ISO names, data forks
  mac/                # Mac view: HFS names, data forks + AppleDouble sidecars "._<name>"
  raw/                # the image as 2048-byte sectors (.iso), plus original .bin/.cue if any
  .view.json          # generation, source image, format, file count, bytes
```

Why materialize instead of serving on the fly:

- Samba and Netatalk serve **directories**. Without a custom VFS module or FUSE, the parsed tree has to exist as files.
- Extraction is a one-time cost per swap. A 700 MB CD takes a few seconds on modern disks.
- Every protocol gets identical content, including resource forks through AppleDouble.

Rules:

- **Disk budget:** `slots.cache_max_bytes` (default 16 GiB) caps the space used by views. If a load would go over the cap, LanDisc refuses it with a clear error. Old views in `.trash` are removed first.
- **Hard links:** when two slots hold the same image, the second view is hard-linked from the first. The view cache `views/<image-hash>/` keeps recently used views, so reloading a recent image is instant.
- **Names:**
  - PC view: keep Joliet/Rock Ridge names. Replace characters that are invalid or dangerous on the host (`/`, NUL). Samba's `mangled names = yes` (the default) gives DOS clients 8.3 names.
  - Mac view: decode HFS names from MacRoman (or the volume's text encoding) to UTF-8. Store `/` from HFS names as `:` on disk, which is the Netatalk convention, so AFP clients see the original `/`.
  - Names are normalized to Unicode NFC.
- **Symlinks** (Rock Ridge): skipped by default (`views.symlinks: skip`). The other options are `keep` (created inside the view only) and `follow`.
- **Read-only:** view files are `0444` and directories `0555`, owned by the LanDisc user. Samba shares are `read only = yes`.

### 4.5 Mac metadata: AppleDouble

For every HFS/HFS+ file, LanDisc writes the data fork as the file itself and, when the file has a resource fork or non-default Finder info, an AppleDouble v2 sidecar `._<name>` in the same directory:

```
AppleDouble v2
  magic    0x00051607
  version  0x00020000
  filler   "Mac OS X" + 8 zero bytes (16 bytes)
  entries  2
  entry 9  Finder Info   32 bytes: FInfo (type, creator, flags...) + FXInfo, then 16 bytes extended Finder info for folders
  entry 2  Resource Fork <bytes from the HFS resource fork>
```

- The Finder flags keep the **Bundle bit**, custom icon, name-locked and so on, which Classic Mac apps need.
- Netatalk reads these with `appledouble = v2` (sidecar files). Samba reads them with `vfs_fruit` and `fruit:metadata = netatalk`, `fruit:resource = file`, so macOS clients also get resource forks over SMB.
- Directories with Finder info get a `._<dirname>` sidecar too.
- The desktop database files some CDs carry are left as ordinary files.

### 4.6 Audio and mixed-mode discs

- **File view:** audio tracks appear in the PC view as `AUDIO/TRACK02.WAV` (2352-byte sectors wrapped as 44.1 kHz 16-bit stereo WAV) when `views.audio_tracks: wav`. The default is `skip`.
- **iSCSI view:** raw images deliver raw 2352-byte sectors, the full track layout with audio tracks, and subchannel data (see [protected-discs.md](protected-discs.md)). CD audio playback is emulated as play status only; see [cd-audio.md](cd-audio.md).

### 4.7 Hot-swap safety

| Concern | Behavior |
|---|---|
| Swap while files are open | The old view is renamed into `.trash`. Existing file handles (Samba keeps fds open) keep reading the old content until closed. New opens see the new view. Nothing is deleted while it is open. |
| Readers during swap | `rename()` swaps are atomic, so a client never sees a half-written tree. |
| Two swaps on one slot at once | A per-slot mutex serializes them. The last request wins, and each request gets its own generation number back. |
| Failed load (corrupt image) | The staging view is discarded and the slot keeps its previous content. The slot's `LastError` is set and shown on every control tier. |
| Client caches | SMB redirectors and the Classic Mac Finder cache directory listings. LanDisc cannot force a refresh over SMB file shares. The UIs tell the user to refresh: F5 in Windows Explorer, re-open the folder on Mac. The combined `landisc` share changes the **mtime of the slot folder** on swap, which helps some clients notice. |
| iSCSI clients | A real media change: the built-in iSCSI target notices the new slot generation, and the LUN reports UNIT ATTENTION "NOT READY TO READY CHANGE, MEDIUM MAY HAVE CHANGED" (ASC 0x28). Windows then re-reads the disc. Optional `iscsi.eject_delay` (default 2 s) leaves the LUN empty briefly so the OS registers an eject followed by an insert. |
| Eject | The slot view becomes an empty read-only directory that contains `EMPTY.TXT`. The iSCSI LUN goes offline or has no media. |

Optional later optimization: a FUSE view (`/dev/fuse` + `SYS_ADMIN`) that serves images without extraction. It is **not** required and stays off by default, because it needs extra container privileges.

---

## 5. Client access protocols per OS

### 5.1 Share layout (SMB)

Default layout `shares.layout: per-slot`:

| Share | Path | Access | Purpose |
|---|---|---|---|
| `disc1` .. `discN` | `slots/discN/pc` (or `mac` if `slots.<name>.view: mac`) | read-only, guest | One drive letter or volume per slot |
| `landisc` | `slots/` showing `disc1`..`discN` as subfolders (through a `slots/_all/` directory of symlinks or bind-style copies) | read-only, guest | One mapping that shows every slot, useful when drive letters are scarce |
| `images` | `/library` | read-only, guest | Raw `.iso/.bin/.cue` files, for DOS `SHSUCDHD` and for copying |
| `_LANDISC` | `control/` | **writable** (guest or user) | Magic control share (§6.4) |

`shares.layout: combined` exports only `landisc`, `images` and `_LANDISC`.

Generated `smb.conf` (legacy-friendly, modelled on the RetroNAS Samba role):

```ini
[global]
   workgroup = WORKGROUP
   netbios name = LANDISC
   server min protocol = CORE
   lanman auth = yes
   ntlm auth = yes
   unix extensions = no
   server signing = auto
   map to guest = Bad User
   guest account = landisc
   mangled names = yes
   load printers = no
   disable spoolss = yes
   smb ports = 445 139
   # macOS / OS X resource forks stored as Netatalk-style AppleDouble files
   vfs objects = fruit streams_xattr
   fruit:metadata = netatalk
   fruit:resource = file
   fruit:encoding = native

[disc1]
   path = /var/lib/landisc/slots/_all/disc1
   read only = yes
   guest ok = yes

[_LANDISC]
   path = /var/lib/landisc/control
   read only = no
   guest ok = yes
   create mask = 0666
   directory mask = 0777
   vfs objects = fruit streams_xattr
```

Notes:
- `slots/_all/discN` is a symlink to `slots/discN/pc`. Use `allow insecure wide links = yes` with `wide links = yes` on the `landisc` share, or bind mounts if symlinks cause trouble for old clients. The implementation tests both with Win98 and DOS.
- Newer Samba versions may need `ntlm auth = ntlmv1-permitted` instead of `yes`. `landiscd` checks with `testparm` at startup and picks the accepted form.

### 5.2 Client matrix

| Client | Main protocol | How to connect | Swap from the client | Notes |
|---|---|---|---|---|
| **MS-DOS** (Microsoft Network Client 3.0) | SMB1 CORE/LANMAN over NetBIOS (TCP 139) or NetBEUI | `NET USE E: \\LANDISC\DISC1` (or by IP: `NET USE E: \\192.168.1.20\DISC1`) | `_LANDISC` share + `COMMAND.TXT` / trigger files; `LANDISC.BAT`; Telnet (for example mTCP Telnet); Arachne over HTTP | Needs TCP/IP + NetBIOS, or NetBEUI. NetBIOS name lookup needs broadcasts on the same LAN, otherwise use the IP or an LMHOSTS entry |
| MS-DOS (EtherDFS client) | EtherDFS (raw Ethernet) | Not in v1 | n/a | Optional later. The server needs `AF_PACKET` (NET_RAW) and host networking |
| MS-DOS (NetWare) | mars_nwe | Not in v1 | n/a | RetroNAS has mars_nwe. A later bridge could re-export slot views |
| MS-DOS true CD letter | `images` share + `SHSUCDHD /F:I:\GAME.ISO` + `SHSUCDX` | Map `images` as `I:` | Mount a different ISO file with `SHSUCDHD` | Gives a real MSCDEX CD-ROM drive letter for games that need one |
| **Windows 95/98/ME** | SMB1 (NT LM 0.12) on 139/445 | `\\LANDISC\disc1` mapped to a drive letter | HTML 3.2 UI in IE 3–5; Telnet (built in); `_LANDISC` share | Enable NTLM/LANMAN as above. Win9x browsing needs nmbd on the LAN |
| **Windows 2000/XP** | SMB1 (NT LM 0.12) | `\\landisc\disc1` | Web UI (IE 5/6), Telnet, `_LANDISC`; iSCSI with the Microsoft iSCSI Initiator 2.0 | iSCSI gives a real CD-ROM drive |
| **Windows 7/10/11** | SMB2/3 | `\\landisc\disc1` | Modern web UI; iSCSI (built-in initiator) | Modern Windows disables SMB1 and guest logons by default. Either turn on "insecure guest logons" or give LanDisc a user account. iSCSI avoids SMB issues |
| **Classic Mac OS 7.5–7.6** | AFP over TCP only with AppleShare Client 3.7+ and Open Transport; otherwise AFP over AppleTalk | Chooser → AppleShare → IP address | HTTP UI (Netscape 3/4, IE); NCSA Telnet; `_LANDISC` if an SMB client is installed (for example DAVE) | AppleTalk needs the RetroNAS VM bridge (§9) |
| **Mac OS 8.1–9.2.2** | AFP over TCP (built in), port 548 | Chooser → AppleShare → "Server IP Address" | HTTP UI (Netscape 4, IE 5, Classilla on OS 9); Telnet; `_LANDISC` through an SMB client | Resource forks and Type/Creator come from the Mac view |
| **Mac OS X 10.0–10.4** | AFP, SMB1 | `afp://landisc/` or `smb://landisc/disc1` | Web UI (Safari, IE 5 Mac), Telnet | |
| **Mac OS X 10.5+ / modern macOS** | SMB2/3, WebDAV, AFP (until removed) | Finder → Go → Connect to Server | Modern web UI; raw ISO download | macOS mounts ISO files directly, so downloading the raw `.iso` over HTTP is often the simplest path |

### 5.3 iSCSI CD-ROM target mode (optional)

- `landiscd` runs its own built-in userspace Go iSCSI target (`internal/iscsi/iscsi.go`) in the same process. It does not use `tgt`/`tgtd` or any external target daemon. It needs no kernel modules and no privileges beyond binding port 3260.
- One target per slot: `iqn.2026-12.productions.crazyp.landisc:disc1` and so on. INQUIRY reports SCSI peripheral device type 0x05 (CD-ROM) with the removable bit set.
- The backing file is `slots/discN/raw/disc.iso` (2048-byte sectors). For BIN/CUE, LanDisc writes a cooked 2048-byte `.iso` of the data track into `raw/`.
- Swap sequence:
  1. A swap or eject bumps the slot generation, which the target notices on the next command.
  2. If `iscsi.eject_delay` is greater than zero, the LUN reports no medium for that duration.
  3. The new disc becomes ready, and the next command reports UNIT ATTENTION "NOT READY TO READY CHANGE, MEDIUM MAY HAVE CHANGED".
- The target tracks reported media generations per initiator, slot, and LUN across reconnects, separately for UNIT ATTENTION and GET EVENT STATUS NOTIFICATION. A new server instance treats each initiator's first contact as a possible media change.
- While a slot is loading or ejecting, its media commands return NOT READY / LOGICAL UNIT IS IN PROCESS OF BECOMING READY (02/04/01). Other slots remain available.
- Empty slot: the LUN reports no medium.
- Clients: Windows 2000/XP (Microsoft iSCSI Initiator), Windows Vista+, Linux open-iscsi. There is no built-in macOS initiator, and DOS and Classic Mac have none.
- Security: login uses `AuthMethod=None`; there is no CHAP. Access is open on the LAN, like the RetroNAS iSCSI module's demo mode. Document that it is for a private LAN only.

### 5.4 HTTP, WebDAV and FTP

All of these are served by `landiscd` on the HTTP port (default 8080):

- `/slots/discN/`: directory listing of the PC view (HTML 3.2) and file download. Works in any browser, and DOS can fetch files with an HTTP client.
- `/images/<path>`: raw image download, with Range support so modern tools can resume.
- `/webdav/slots/discN/` and `/webdav/landisc/`: read-only WebDAV (`golang.org/x/net/webdav`), which macOS Finder and Windows "Map network drive → WebDAV" can mount.
- FTP (optional, port 2121): read-only anonymous FTP of slot views and the library, for DOS FTP clients and old Mac FTP clients (Fetch). It is a fallback, not a mounted drive.

---
## 6. Client-side swap control plane

All tiers call one internal API:

```go
type Control interface {
    Slots() []Slot
    Library(filter LibraryFilter) []Image
    Load(slot, image, actor string) (Slot, error)
    Eject(slot, actor string) (Slot, error)
    Rescan() error
}
```

Every change is written to the log with its actor, for example `slot=disc2 load=dos/doom.iso by=telnet:192.168.1.77`.

### 6.1 Tier 1: HTML 3.2 over HTTP/1.0 (legacy web UI)

- URL: `http://landisc:8080/` (or `http://<ip>:8080/`). Plain HTTP, no TLS, no JavaScript, no cookies required, no CSS required.
- Markup is limited to HTML 3.2: `<TABLE>`, `<FORM METHOD="POST">`, `<SELECT>`, `<INPUT TYPE="SUBMIT">`, `<A>`, `<PRE>`. Pages stay under about 16 KB. Responses use `Connection: close` and HTTP/1.0 when the request is HTTP/1.0.
- Character set: `iso-8859-1` by default for legacy clients. Modern browsers get UTF-8 on `/app/`.
- Pages:
  - `GET /`: slot table. Columns are Slot, Disc (label), Image, State, and actions.
  - `GET /swap?slot=disc1`: a form with `<SELECT NAME="image">` listing the library (optionally filtered by `?platform=dos`), plus **Load** and **Eject** buttons.
  - `POST /swap` with `slot=disc1&image=dos/doom.iso` or `slot=disc1&action=eject`. The response is a result page with a link back.
  - `GET /library`: library list with links that open a slot picker.
  - `GET /status.txt`: plain text status for command-line tools.
- Direct links make swapping possible from simple clients: `GET /do?slot=disc1&image=dos/doom.iso`. It is accepted only when `control.allow_get_actions: true` (default true on a trusted LAN), because GET actions can be triggered by link prefetching.
- Tested targets: IE 3/5 on Win95/98, Netscape 4 and IE 5 on Mac OS 8/9, Classilla, Arachne and Lynx on DOS, iCab, and modern browsers.

Example slot page:

```html
<HTML><HEAD><TITLE>LanDisc</TITLE></HEAD>
<BODY BGCOLOR="#FFFFFF" TEXT="#000000">
<H1>LanDisc</H1>
<TABLE BORDER="1" CELLPADDING="3">
<TR><TH>Slot</TH><TH>Disc</TH><TH>Image</TH><TH>Action</TH></TR>
<TR><TD>disc1</TD><TD>DOOM2</TD><TD>dos/doom2.iso</TD><TD><A HREF="/swap?slot=disc1">Change</A></TD></TR>
<TR><TD>disc2</TD><TD>(empty)</TD><TD>-</TD><TD><A HREF="/swap?slot=disc2">Load</A></TD></TR>
</TABLE>
<P><A HREF="/library">Library</A> | <A HREF="/app/">Modern UI</A></P>
</BODY></HTML>
```

### 6.2 Tier 2: modern web UI and REST JSON API

- UI at `/app/`: responsive layout, slot cards, library search and filter by platform, one-click swap, drag-and-drop upload (if uploads are enabled), and live updates by polling `/api/v1/slots` every 2 s (or Server-Sent Events).
- REST API (`/api/v1`):

| Method | Path | Body / query | Result |
|---|---|---|---|
| GET | `/api/v1/status` | | version, uptime, services, slot count |
| GET | `/api/v1/slots` | | array of slots |
| GET | `/api/v1/slots/{slot}` | | one slot |
| PUT | `/api/v1/slots/{slot}` | `{"image":"dos/doom2.iso"}` | load; returns the slot with its new generation |
| DELETE | `/api/v1/slots/{slot}` | | eject |
| GET | `/api/v1/library` | `?q=&platform=&limit=&offset=` | images |
| POST | `/api/v1/library/rescan` | | rescan result |
| POST | `/api/v1/library/upload` | multipart | stored image (if enabled) |
| GET | `/api/v1/events` | SSE | slot change events |

- Errors use `{"error":{"code":"image_not_found","message":"..."}}` with the right HTTP status.
- Auth: off by default on a LAN. Optional HTTP Basic auth (`control.password`) for the modern UI and API. Legacy tiers can be exempt (`control.legacy_auth: false`) because old clients handle auth poorly.

### 6.3 Tier 3: Telnet / plain TCP menu (port 2323)

- Plain TCP with a simple text menu. Telnet option negotiation (IAC) bytes from clients are stripped, and the server sends none.
- Line endings: accepts CR, LF and CR LF. Output uses CR LF. ASCII only, 80 columns.
- Optional password (`telnet.password`). Idle timeout 10 minutes. At most 8 sessions.

```
LanDisc 0.1 - network disc changer
----------------------------------
Slot   Disc             Image
1      DOOM2            dos/doom2.iso
2      (empty)          -
3      MAC OS 9         mac/os9-install.iso

[L] Load  [E] Eject  [B] Browse library  [S] Status  [Q] Quit
> L
Slot number: 2
Library filter (blank = all): doom
  1  dos/doom.iso          DOOM
  2  dos/doom2.iso         DOOM2
Image number (0 = cancel): 1
Loaded dos/doom.iso into disc2. Refresh the folder on your computer.
```

- Clients: Windows 9x/NT/XP built-in `telnet`, mTCP Telnet or NCSA Telnet on DOS, NCSA Telnet / BetterTelnet on Classic Mac, and `telnet`/`nc` everywhere else.
- A one-line mode suits scripts: send `load disc2 dos/doom.iso`, `eject disc2` or `list`, and the server replies with `OK ...` or `ERR ...`.

### 6.4 Tier 4: `_LANDISC` magic control share

This tier works from any client that can **write a file to an SMB share**, including plain DOS with Microsoft Network Client. No browser or Telnet is needed.

Layout of the writable `_LANDISC` share:

```
_LANDISC/
  README.TXT          how to use this share (plain ASCII, CR LF)
  STATUS.TXT          current slots, regenerated on every change
  LIBRARY.TXT         numbered library list: "  12  dos/doom2.iso"
  RESULT.TXT          result of the last command, with a timestamp
  COMMAND.TXT         edit and save: one command per line
  SLOTS/
    DISC1/
      CURRENT.TXT     what is in disc1
      EJECT.TXT       create or overwrite this file to eject disc1
    DISC2/ ...
```

Mechanisms:

1. **Command file.** Edit `COMMAND.TXT` in DOS `EDIT`, Windows Notepad or Mac SimpleText and save it. Example:
   ```
   LOAD disc1 dos/doom2.iso
   EJECT disc3
   LOAD disc2 #12
   ```
   `landiscd` watches the control directory with fsnotify (inotify) and also polls every 2 s, because writes over SMB/Netatalk do not always produce reliable inotify events. It waits until the file has been stable for 1 s, runs the commands, writes `RESULT.TXT`, and then truncates `COMMAND.TXT` back to a short comment header, so the next edit starts clean.
2. **Trigger files.** `_LANDISC/PICK/` holds one zero-byte marker file per library image, named with the library number and a short 8.3-safe name, for example `0012-DOOM2.ISO`. To load image 12 into disc1, the user copies that marker into `SLOTS/DISC1/`. LanDisc sees the new file, loads the image, and deletes the copied marker. Creating a file named `EJECT` in `SLOTS/DISC1/` ejects disc1.
   - DOS example: `COPY Z:\PICK\0012-DOOM2.ISO Z:\SLOTS\DISC1`
   - Classic Mac users with an SMB client can drag the marker into the slot folder in the Finder.
3. **DOS batch helper.** `LANDISC.BAT` is shipped in the `_LANDISC` share root:
   ```bat
   @ECHO OFF
   REM LANDISC [LIST | STATUS | LOAD slot image | EJECT slot]
   IF "%1"=="" GOTO MENU
   ...
   ECHO %1 %2 %3 > Z:\COMMAND.TXT
   ```
   It assumes `_LANDISC` is mapped to `Z:`. `LANDISC.EXE`, a small FreeDOS/OpenWatcom client that talks HTTP to `/do`, is a Phase 3 extra.

Limits: the share is writable by guests by default, so anyone on the LAN can swap discs. That is fine for a home retro LAN. `control.share_write_auth: true` can require a Samba user.

### 6.5 Which tier each client uses

| Client | Best tier | Also works |
|---|---|---|
| MS-DOS | `_LANDISC` + `LANDISC.BAT` | Arachne/Lynx HTML 3.2, mTCP Telnet |
| Windows 95/98/ME | HTML 3.2 in IE | Telnet, `_LANDISC` |
| Windows 2000/XP | HTML 3.2 or modern UI | Telnet, `_LANDISC` |
| Windows 7–11 | Modern UI | all |
| Classic Mac OS | HTML 3.2 in Netscape/IE/Classilla | NCSA Telnet / BetterTelnet; `_LANDISC` through an SMB client |
| Mac OS X / modern macOS | Modern UI | all |

---
## 7. Configuration (`landisc.yaml`)

```yaml
server:
  name: LANDISC              # NetBIOS / display name, max 15 chars
  workgroup: WORKGROUP
  data_dir: /var/lib/landisc
  log_level: info            # debug | info | warn | error
  log_format: text           # text | json

library:
  path: /library
  rescan_interval: 5m
  follow_symlinks: false
  uploads: false             # needs library mounted read-write
  upload_dir: uploads

slots:
  count: 8                   # creates disc1..disc8
  names: []                  # optional named slots, overrides count
  restore_on_start: true
  cache_max_bytes: 17179869184   # 16 GiB for materialized views
  keep_view_cache: true
  defaults:
    view: pc                 # pc | mac   (which view the slot's SMB share shows)

views:
  pc_names: auto             # auto (Joliet > Rock Ridge > ISO9660) | joliet | rockridge | iso9660
  symlinks: skip             # skip | keep | follow
  audio_tracks: skip         # skip | wav
  mac_appledouble: true

smb:
  enabled: true
  layout: per-slot           # per-slot | combined
  guest: true
  users: []                  # [{name: paul, password_file: /run/secrets/landisc_smb}]
  expose_images_share: true
  expose_control_share: true
  netbios: true              # run nmbd for browsing / name lookup

http:
  enabled: true
  listen: ":8080"
  legacy_charset: iso-8859-1
  webdav: true
  raw_images: true

telnet:
  enabled: true
  listen: ":2323"
  password: ""

ftp:
  enabled: false
  listen: ":2121"

iscsi:
  enabled: false
  listen: ":3260"
  iqn_prefix: iqn.2026-12.productions.crazyp.landisc
  eject_delay: 2s
  chap_user: ""
  chap_password: ""

control:
  allow_get_actions: true
  password: ""               # protects /app and /api when set
  legacy_auth: false
  share_write_auth: false
```

Environment overrides use the form `LANDISC_<SECTION>_<KEY>`, for example `LANDISC_SLOTS_COUNT=4`. `landiscd config check` validates the file and prints the effective config.

---

## 8. Docker packaging and repository layout

### 8.1 Repository layout

```
landisc/
  README.md
  LICENSE                     MIT
  ARCHITECTURE.md             this document
  go.mod / go.sum
  cmd/
    landiscd/main.go
  internal/
    config/                   load, defaults, env overrides, validation
    library/                  scan, index, platform tags, metadata
    image/                    container detection (iso, bin/cue, udf, hfs)
      cue/                    CUE parser + 2352->2048 sector reader
      iso9660/                wrapper around go-filesystems/iso9660
      udf/                    wrapper around golift.io/udf
      hfs/                    classic HFS reader (both forks, Finder info)
      hfsplus/                HFS+ catalog + resource-fork extents
      hybrid/                 Apple Partition Map / hybrid detection
    appledouble/              AppleDouble v2 writer
    slots/                    slot table, generations, materializer, view cache, state.json
    control/                  shared Control interface, audit log
    legacyweb/                HTML 3.2 UI
    modernweb/                /app UI
    api/                      REST + SSE
    telnet/                   menu + one-line mode
    controlshare/             _LANDISC file protocol + watcher
    dav/                      WebDAV
    ftp/                      optional read-only FTP
    samba/                    smb.conf generator, process management, user setup
    iscsi/                    built-in userspace iSCSI CD-ROM target
    supervisor/               child process lifecycle, signals, health
  web/
    legacy/templates/*.html
    modern/templates/*.html
    modern/static/
  clients/
    dos/LANDISC.BAT
    dos/README.md
    dos/landisc-exe/          Phase 3
  docker/
    Dockerfile
    entrypoint.sh
    netatalk/Dockerfile
    netatalk/afp.conf
  compose.yml
  compose.afp.yml             optional sidecar override
  examples/
    landisc.yaml
  integrations/
    retronas/                 RetroNAS installer module (lives in crazyp83/retronas when merged)
      README.md
  docs/
    clients/dos.md
    clients/windows.md
    clients/classic-mac.md
    clients/macos.md
    protocols.md
  test/
    fixtures/                 small generated images: joliet, rockridge, hybrid hfs, hfs+, bin/cue, udf
    integration/              container tests with smbclient, curl, telnet
```

### 8.2 Dockerfile

```dockerfile
# syntax=docker/dockerfile:1
FROM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/landiscd ./cmd/landiscd

FROM debian:stable-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
      samba samba-common-bin \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --system --home /var/lib/landisc --shell /usr/sbin/nologin landisc \
 && mkdir -p /var/lib/landisc /library /etc/landisc \
 && chown -R landisc:landisc /var/lib/landisc
COPY --from=build /out/landiscd /usr/local/bin/landiscd
COPY docker/entrypoint.sh /usr/local/bin/entrypoint.sh
COPY examples/landisc.yaml /etc/landisc/landisc.yaml
VOLUME ["/var/lib/landisc", "/library"]
EXPOSE 445 139 137/udp 138/udp 8080 2323 3260
HEALTHCHECK --interval=30s --timeout=5s CMD ["/usr/local/bin/landiscd", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
CMD ["serve", "--config", "/etc/landisc/landisc.yaml"]
```

- `landiscd` runs as PID 1 (or under `entrypoint.sh`) and supervises `smbd` and `nmbd`, and runs the built-in iSCSI target in-process when it is enabled. It forwards SIGTERM and restarts a child that crashes.
- Samba's guest account `landisc` must exist as a Unix user, which the Dockerfile creates.
- Running as root **inside** the container is acceptable, because ports below 1024 (139/445) need it and the container itself stays unprivileged. To run as a non-root user, publish high container ports or add `NET_BIND_SERVICE`.
- No `--privileged`, no `/dev/loop*`, no `/dev/fuse`, no kernel modules.
- Multi-arch builds: `linux/amd64` and `linux/arm64`.

### 8.3 compose.yml

```yaml
services:
  landisc:
    image: ghcr.io/crazyp-industries/landisc:latest
    build: .
    container_name: landisc
    restart: unless-stopped
    # Recommended on Linux: host networking lets NetBIOS broadcasts (UDP 137/138)
    # reach DOS and Win9x clients, so \\LANDISC resolves and browsing works.
    network_mode: host
    volumes:
      - ./library:/library:ro
      - ./state:/var/lib/landisc
      - ./landisc.yaml:/etc/landisc/landisc.yaml:ro
    # With bridge networking instead, drop network_mode and publish ports:
    # ports:
    #   - "445:445"
    #   - "139:139"
    #   - "137:137/udp"
    #   - "138:138/udp"
    #   - "8080:8080"
    #   - "2323:2323"
    #   - "3260:3260"
```

`compose.afp.yml` (optional Classic Mac sidecar):

```yaml
services:
  landisc-afp:
    build: ./docker/netatalk
    container_name: landisc-afp
    restart: unless-stopped
    network_mode: host
    volumes:
      - ./state:/var/lib/landisc:ro
    depends_on:
      - landisc
```

Netatalk sidecar `afp.conf`:

```ini
[Global]
  afp listen = 0.0.0.0
  uam list = uams_guest.so
  appledouble = v2

[LanDisc Mac]
  path = /var/lib/landisc/slots
  read only = yes
  ea = ad
```

The sidecar exports `slots/`, so each Mac slot appears as a folder `discN/mac`. A later version can export each slot as its own AFP volume through generated volume entries.

AFP over TCP reaches Mac OS 8.1 and later out of the box, and Mac OS 7.5–8.0 with AppleShare Client 3.7 or later plus Open Transport. Older System 7 setups that only speak AppleTalk use the RetroNAS bridge.

### 8.4 Networking notes

- **Bridge vs host:** with bridge networking, published TCP ports 139/445 work when clients connect by IP. NetBIOS name lookup and Network Neighborhood browsing rely on broadcasts, which do not cross a Docker bridge. Use host networking or macvlan on Linux for the full vintage experience.
- **Docker Desktop (macOS/Windows):** host networking behaves differently, and macOS uses port 445 for File Sharing. Map another host port (for example 4450) for testing, as the RetroNAS Docker test setup on the iMac does.
- **VLANs:** SMB by IP, HTTP, Telnet and iSCSI all route across VLANs. NetBIOS broadcasts and AppleTalk do not.

---

## 9. RetroNAS integration plan

Goal: a RetroNAS installer module in Paul's fork (`crazyp83/retronas`, VM-first) that runs LanDisc on the VM and optionally bridges its slots into Netatalk/AFP and RetroNAS Samba shares. Nothing goes upstream to retronas/retronas without following its contribution policy.

### 9.1 Two ways to run LanDisc on the RetroNAS VM

| Mode | How | When |
|---|---|---|
| **A. Native binary** (preferred on the VM) | Install `landiscd` + Samba drop-in config under `/opt/retronas`; systemd unit `retronas-landisc.service` | Simplest on a VM that already runs Samba and Netatalk |
| **B. Docker container** | Run the LanDisc image with `--network host`, state dir under `{{ retronas_path }}/landisc` | Keeps LanDisc isolated; needs Docker on the VM |

In both modes, **RetroNAS Samba stays the SMB server**. LanDisc's own `smbd` is disabled (`smb.enabled: false`) to avoid a port 445 conflict. RetroNAS Samba exports the slot views instead.

### 9.2 Files and menu

- Proposed menu entry: **111 "landisc"** in `config/menu/install.json` (110 is currently macos9_netboot).
- `ansible/install_landisc.yml` installs the binary or pulls the image, creates folders, writes config, and adds the systemd unit.
- `config/menu/landisc.json` items: Install, Status, Open Web UI URL, List Slots, Load Slot, Eject Slot, Rescan Library, Enable AFP Bridge, Enable SMB Bridge, Enable iSCSI CD-ROM, Logs.
- Library folder: `{{ retronas_path }}/landisc/library`. Slot views: `{{ retronas_path }}/landisc/slots`.

### 9.3 AFP bridge (Classic Mac OS, including AppleTalk)

- Add a Netatalk volume pointing at the slot views, for example in the netatalk 4 `afp.conf`:
  ```ini
  [LanDisc]
  path = /data/retronas/landisc/slots
  read only = yes
  ea = ad
  ```
- Because the Mac views already contain AppleDouble sidecars with resource forks and Finder info, Classic Macs see correct icons, Type/Creator and working applications.
- On a VM with an AppleTalk-capable kernel (`CONFIG_ATALK`), the same volume is visible over AppleTalk/DDP in the Chooser, which covers System 7 clients that cannot use AFP over TCP. AppleTalk routing across UniFi VLANs follows the separate AppleTalk roadmap work.
- The module writes its volume block to a drop-in file and never overwrites the user's existing Netatalk config. It restarts Netatalk only when the user enables the bridge.

### 9.4 SMB bridge

- Drop-in `/etc/samba/retronas-landisc.conf`, included from RetroNAS's Samba config, with `[disc1]`..`[discN]`, `[landisc]`, and `[_LANDISC]` share definitions pointing at the slot views and control directory.
- RetroNAS already sets `min protocol = CORE`, `lanman auth = yes` and `ntlm auth = yes`, so DOS and Win9x clients work.

### 9.5 iSCSI

- The RetroNAS iSCSI module uses kernel LIO, which reports discs as type 0x00 (disk), so Windows does not treat an ISO LUN as a CD-ROM.
- For real CD-ROM behavior, the LanDisc module can use `landiscd`'s built-in userspace Go iSCSI target on the VM on port 3260, or on 3261 if LIO already uses 3260.

### 9.6 Control plane on RetroNAS

All four control tiers keep working, because they are part of `landiscd`. The `_LANDISC` share is exported by RetroNAS Samba.

---
## 10. Implementation plan

### 10.1 Phase 1: MVP core (slots + SMB + legacy control)

Deliverables:

1. Repo skeleton, Go module, CI (build, `go vet`, unit tests), MIT license, Dockerfile, `compose.yml`.
2. Config loader and `landisc.yaml` schema.
3. Library scanner and index for `.iso` and `.bin/.cue`.
4. Readers: ISO 9660 + Joliet + Rock Ridge; BIN/CUE data tracks (MODE1/2048, MODE1/2352, MODE2/2352 Form 1).
5. Slot engine: N slots, materialized `pc/` views, atomic swap, generations, trash handling, `state.json` restore, view cache.
6. Samba integration: generated `smb.conf`, `disc1`..`discN`, `landisc`, `images`, supervisor.
7. Control tiers: HTML 3.2 UI, Telnet menu + one-line mode, REST API (slots, library, load, eject).
8. `/slots/` HTTP directory listing and raw image download.

Exit criteria:

- `docker compose up` on Linux starts with no privileged flags.
- `smbclient -m NT1 //host/disc1 -N -c ls` and `smbclient -m SMB3 ...` both list files.
- Loading 8 different ISOs puts 8 different discs in 8 shares at the same time.
- A swap through each of the three control tiers changes the share contents, and a file opened before the swap can still be read to the end.
- DOS (Microsoft Network Client 3.0) and Windows 98 in the iMac client lab can map `disc1` and read files.

### 10.2 Phase 2: Classic Mac, more formats, magic share

1. Classic HFS and HFS+ readers, including **resource forks**, Type/Creator and Finder flags.
2. Hybrid detection and the `mac/` view with AppleDouble v2 sidecars.
3. Netatalk sidecar image and `compose.afp.yml`.
4. UDF reader.
5. `_LANDISC` magic control share: `COMMAND.TXT`, trigger files, `STATUS.TXT`, `LIBRARY.TXT`, `RESULT.TXT`, and `LANDISC.BAT`.
6. Modern web UI at `/app/`, library search and platform filters, optional upload.
7. WebDAV, and optional read-only FTP.
8. Audio tracks as WAV (optional setting).

Exit criteria:

- Mac OS 9 in the client lab mounts the AFP volume over TCP and launches a Classic application from a hybrid CD with its icon and resource fork intact.
- A file copied back from the AFP volume to the Mac keeps its Type/Creator (checked with ResEdit or FileTyper).
- From DOS, `COPY Z:\PICK\0003-....ISO Z:\SLOTS\DISC2` swaps disc2.

### 10.3 Phase 3: iSCSI CD-ROM, clients, RetroNAS module, release

1. Built-in Go iSCSI target (`internal/iscsi`): one CD LUN per slot, media-change on swap, eject.
2. `LANDISC.EXE` for DOS (optional), talking HTTP to `/do`.
3. RetroNAS installer module in `crazyp83/retronas` (menu 111), with AFP and SMB bridges, tested on the iMac lab VM only.
4. Docs per client OS, multi-arch image publish to GHCR, v0.1.0 release. Creating the GitHub repo, publishing images and releasing all need Paul's OK.

Exit criteria:

- Windows XP with the Microsoft iSCSI Initiator sees each slot LUN as a **CD-ROM drive** with the disc's volume label and autorun.
- Swapping a slot makes Windows notice the new disc without reconnecting the target.
- The RetroNAS module installs on the iMac lab VM, and the AFP bridge serves slots to a Classic Mac client.

### 10.4 Test fixtures and checks

- Generate small fixtures with `xorriso`/`genisoimage` (ISO 9660, Joliet, Rock Ridge, HFS hybrid) and `hfsutils`/`hformat` or `genisoimage -hfs`. Compare listings and extracted bytes against `isoinfo`, `iso-read`, `xorriso -extract` and `hfsutils`.
- Unit tests: CUE parsing, sector offsets, name decoding (MacRoman, UCS-2), AppleDouble layout (byte-for-byte against a Netatalk-written sidecar), slot state machine, command parser.
- Integration tests in the container: `smbclient` (NT1 and SMB3), `curl --http1.0`, a Telnet script, `open-iscsi` + `lsscsi` (expect `CD-ROM`), and AFP checks with `afpfs-ng` or a macOS client.
- Live client tests on Paul's iMac lab: DOS, Windows 98, Windows XP, Mac OS 9, and modern macOS. The live RetroNAS server (192.168.1.209) is not used for testing.

---

## 11. Risks and open questions

| Risk / question | Mitigation / proposed answer |
|---|---|
| Pure-Go HFS+ library does not read resource forks | Read resource-fork extents directly from the catalog record. Covered by fixture tests against `hfsutils`/`hfsexplorer` output |
| Classic HFS Go reader is inside the larger `tinyrange/trex` module | Vendor the needed files or write a small reader. Decide in Phase 2 after a spike |
| Materialized views use extra disk space | View cache with a size cap and hard links for duplicate images. Optional FUSE later |
| Clients cache directory listings after a swap | Document "refresh". iSCSI gives real media-change events |
| Win9x / DOS name resolution needs NetBIOS broadcasts | Recommend host networking or macvlan; document connecting by IP and LMHOSTS |
| Modern Windows blocks SMB1 and guest access | Use SMB2/3 with a LanDisc user, enable insecure guest logons, or use iSCSI |
| Newer Samba may reject `ntlm auth = yes` | Detect with `testparm` and fall back to `ntlmv1-permitted` |
| System 7 without AppleShare 3.7 needs AppleTalk | RetroNAS VM bridge with an AppleTalk-capable kernel |
| iSCSI mixed-mode / audio / subchannel fidelity | v1 serves the data track as 2048-byte blocks only; document the limit |
| Name "LanDisc" | A quick name screen was requested separately. This spec does not depend on its result |

---

## 12. Decision log

- **Go** for the core daemon.
- **Samba** for SMB, because DOS and Windows 9x need SMB1 and the Go SMB servers only speak SMB2/3.
- **Materialized slot views** instead of loop mounts or FUSE, so the container stays unprivileged and every protocol can read plain files.
- **Built-in Go iSCSI target** (`internal/iscsi`) for optional iSCSI CD-ROM, because it runs in userspace, needs no extra daemon, and presents SCSI type 0x05.
- **Netatalk sidecar** for AFP over TCP; **RetroNAS VM** for AppleTalk.
- **Four control tiers**, with the `_LANDISC` magic share as the no-browser option for DOS.
