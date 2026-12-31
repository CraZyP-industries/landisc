# Optical Disc Image & Filesystem Support Matrix

This document audits and summarizes LanDisc's support for CD, DVD, Blu-ray (BD), and HD DVD disc image containers, filesystems, and iSCSI MMC virtual optical drive behavior.

For the full retro media registry (including floppy, nibble, flux, and hard-disk images served as raw files), see [docs/formats.md](formats.md).

## Scope: Movie Disc Encryption & Proprietary Formats

- **Movie disc encryption (CSS, AACS, BD+, CPRM) is out of scope.** LanDisc serves disc images as-is and **never decrypts** encrypted movie discs or implements CSS/AACS/CPRM authentication handshakes (`REPORT KEY` AGID/challenge/key exchange, `SEND KEY`, or AACS disc-structure queries). Those commands return standard SCSI `ILLEGAL REQUEST` sense.
- **Proprietary formats with no open specification** (such as PowerISO `.daa`, MagicISO `.uif`, and encrypted/proprietary-compressed `.mdx` or `.isz` variants) are **not supported** for mounting and are documented below. They remain downloadable as raw files if present in the library.

---

## Container Formats

| Format | Extensions | Optical Slot (SMB/AFP) | iSCSI / NetDrive | Raw 2352 / Audio / Subchannel / Bad-EDC | Notes |
|---|---|---|---|---|---|
| **ISO** (plain & UDF-in-ISO) | `.iso`, `.img`, `.cdr`, `.toast` | Yes | Yes | Cooked 2048-byte (bare `.bin`/`.img` also auto-detects raw 2352-byte) | Supports CD, DVD, BD, HD DVD; 64-bit offsets (>4 GB, 25/50/100 GB) |
| **BIN/CUE** | `.cue` + `.bin`/`.iso` | Yes | Yes | Yes (single-bin, multi-bin / multi-FILE, multi-session, audio CD, bad-EDC) | Bare `.bin` without `.cue` also auto-detected |
| **CloneCD** | `.ccd` + `.img` (+ `.sub`) | Yes | Yes | Yes (raw 2352, full TOC, `.sub` subchannel, audio, bad-EDC) | Companion `.img`/`.sub` auto-resolved |
| **Alcohol 120%** | `.mds` + `.mdf` | Yes | Yes | Yes (raw 2352 & 2448 inline packed subchannel, multi-session, audio, bad-EDC) | v1.x/v2.x descriptors |
| **BlindWrite 5/6** | `.b5t`/`.b5i`, `.b6t`/`.b6i` | Yes | Yes | Yes (raw 2352, 2368 Q16, 2448 linear PW96, MCN, bad-EDC) | Added in PR #51 |
| **Apple UDIF DMG** | `.dmg` | Yes | Yes | Cooked 2048-byte | Uncompressed, zlib, bzip2 UDIF |
| **Nero Burning ROM** | `.nrg` | Planned (PR 2) | Planned (PR 2) | v1 (`NERO`) and v2 (`NER5`); cooked 2048 & raw 2352 | DAOI/DAOX, ETNF/ETN2, CUES/CUEX |
| **DiscJuggler** | `.cdi` | Planned (PR 2) | Planned (PR 2) | v2 / v3 / v3.5; cooked 2048 & raw 2352 | Multi-track / multi-session |
| **MAME CHD** | `.chd` | Yes | Yes | v4/v5 CD (2448-byte frames) & DVD (2048-byte sectors) | All current MAME CD/DVD codecs; parent/child diffs. See [MAME CHD](#mame-chd) |
| **DAEMON Tools MDX** | `.mdx` | Planned (PR 2) | Planned (PR 2) | Unencrypted/uncompressed MDX (embedded MDS + data) | Encrypted/compressed MDX not supported |
| **cdrdao TOC/BIN** | `.toc` + `.bin` | Planned (PR 2) | Planned (PR 2) | Raw 2352, Mode 1/2, Audio, multi-track | Text descriptor format |
| **ECM** | `.ecm` | Planned (PR 2) | Planned (PR 2) | Error Code Modeler; reconstructs raw 2352-byte sectors | Yellow Book sync/EDC/ECC reconstruction |
| **Pinnacle InstantCopy** | `.pdi` | Not supported | Not supported | No | Proprietary multi-part container, rarely used; raw file share only |
| **Prassi / RecordNow GI** | `.gi` | Not supported | Not supported | No | Proprietary Global Image format; raw file share only |
| **UltraISO ISZ** | `.isz` | Not supported | Not supported | No | Proprietary segmented/encrypted compression; raw file share only |
| **Compressed ISO (CSO)** | `.cso` | Not supported | Not supported | No | PSP/emulation compressed ISO; indexed as optical, raw file share only |
| **PowerISO DAA** | `.daa` | Not supported | Not supported | No | Proprietary format with no open specification |
| **MagicISO UIF** | `.uif` | Not supported | Not supported | No | Proprietary format with no open specification |

### MAME CHD

CHD v5 files can be uncompressed or use the `zlib` (raw Deflate), `lzma`, `zstd`, `flac`, and `huff` codecs. CD images can also use `cdzl`, `cdlz`, `cdzs`, and `cdfl`. This includes every codec that current `chdman` selects by default. CHD v4 supports uncompressed and zlib-compressed hunks. The separate `avhu` audio/video codec used for LaserDisc recordings is not supported.

Compressed CD sectors restore the sync and ECC bytes that `chdman` omitted, only when the CHD marks those bytes as regenerable. Other sector contents, including recorded errors, are preserved. CD audio is converted from MAME's big-endian storage to the little-endian PCM used by LanDisc. Cooked CD tracks are expanded to raw sectors.

For a CHD v5 parent/child (difference) image, keep every parent `.chd` file in the same folder as the child. LanDisc finds each parent by matching the parent SHA-1 in the child's header against the overall SHA-1 in the candidate header, so parent files can be renamed. Parent chains are supported and closed together; missing parents and cycles produce an error.

The decoders use pure Go libraries: [klauspost/compress](https://github.com/klauspost/compress) for Zstandard (BSD-3-Clause), [ulikunitz/xz](https://github.com/ulikunitz/xz) for LZMA (BSD-3-Clause), and [mewkiz/flac](https://github.com/mewkiz/flac) for FLAC (Unlicense). Huffman decoding and CD error-correction regeneration are implemented in LanDisc.

---

## Filesystems (SMB / AFP Slot Views)

| Filesystem | Versions / Extensions | Status | Notes |
|---|---|---|---|
| **ISO 9660** | Level 1–3, Joliet (UCS-2), Rock Ridge (RRIP/SUSP) | Supported | Configurable PC name preference (`auto`, `joliet`, `rockridge`, `iso9660`) |
| **HFS / HFS+ Hybrids** | HFS (MFS/HFS), HFS+, ISO+HFS hybrid | Supported | Separate Mac view with optional AppleDouble (`._*`) resource forks & Finder info |
| **UDF** | 1.02, 1.50, 2.00, 2.01 (DVD-ROM / DVD-Video / CD) | Supported | Type 1 Physical Partition, Tag 261 File Entry, 64-bit offsets (>4 GB) |
| **UDF (BD / HD DVD)** | 2.50, 2.60 (Blu-ray / HD DVD) | Supported | Type 2 `*UDF Metadata Partition` (with Metadata Mirror fallback), Tag 266 Extended File Entry, 64-bit offsets (25/50/100 GB). On UDF >= 2.50 bridge discs, UDF is preferred over stub ISO 9660 trees. |
| **UDF Sparable / Virtual** | Type 2 `*UDF Sparable Partition` / `*UDF Virtual Partition` | Partial | Volumes with unused Type 2 maps still open via physical/metadata partitions; reads routed directly through Sparable or Virtual maps return an explicit unsupported-partition error. |

---

## iSCSI MMC Virtual Optical Drive Emulation

LanDisc's iSCSI target presents each slot as a read-only SCSI MMC optical drive (peripheral device type `0x05`, removable medium) that behaves like a real optical drive for every standard read and discovery command except copy-protection authentication.

### Supported MMC / SPC Commands

| Opcode | Command | Behavior |
|---|---|---|
| `0x00` | `TEST UNIT READY` | Unit Attention on media change (`06/28/00`), Not Ready when empty (`02/3A/00`) |
| `0x03` | `REQUEST SENSE` | Fixed sense data |
| `0x12` | `INQUIRY` | Standard + VPD `0x00`, `0x80`, `0x83`. Vendor (8B), Product (16B), and Revision (4B) are configurable via `iscsi.vendor`, `iscsi.product`, `iscsi.revision` |
| `0x1A` / `0x5A` | `MODE SENSE (6)/(10)` | Pages `0x01` (Error Recovery), `0x0D` (CD Device Parameters), `0x0E` (CD Audio Control), `0x2A` (MM Capabilities & Mechanical Status, reporting CD/DVD read, audio, Mode 2, multi-session, subchannel/C2 when present), `0x3F` (All) |
| `0x15` / `0x55` | `MODE SELECT (6)/(10)` | Page `0x01` error recovery flags (TB/RC) |
| `0x25` | `READ CAPACITY (10)` | 2048-byte logical blocks (supports up to 8 TB / 100 GB BD-XL cleanly within 32-bit LBA) |
| `0x9E/0x10` | `READ CAPACITY (16)` | 64-bit last LBA and 2048-byte block length |
| `0x28` / `0xA8` | `READ (10)` / `READ (12)` | 64-bit byte offsets (`int64(lba)*2048`), bad-EDC medium-error reproduction on raw images |
| `0x42` | `READ SUB-CHANNEL` | Current position, MCN, ISRC |
| `0x43` | `READ TOC/PMA/ATIP` | Formats `0` (TOC), `1` (Session Info), `2` (Full TOC) in LBA and MSF |
| `0x45` / `0x47` / `0xA5` / `0x48` / `0x4B` / `0x4E` | Audio playback (`PLAY AUDIO`, `PAUSE/RESUME`, `STOP`) | Emulated CD-DA playback state |
| `0x46` | `GET CONFIGURATION` | Profile List (`0x0000`: CD-ROM `0x0008`, DVD-ROM `0x0010`, BD-ROM `0x0040`, HD DVD-ROM `0x0050`) + Core (`0x0001`), Morphing (`0x0002`), Removable Medium (`0x0003`), Random Readable (`0x0010`), CD Read (`0x001E`), DVD Read (`0x001F`), BD Read (`0x0040`), HD DVD Read (`0x0050`) |
| `0x4A` | `GET EVENT STATUS NOTIFICATION` | Polled Media class (`0x10`) reporting New Media (`0x02`) and Media Removal (`0x03`) |
| `0x51` | `READ DISC INFORMATION` | Complete disc/session status and track counts |
| `0x52` | `READ TRACK INFORMATION` | Track start LBA and block count |
| `0xA0` | `REPORT LUNS` | Single LUN 0 |
| `0xA4` | `REPORT KEY` | **Format `0x08` (RPC/Region state) only** (reports RPC-II, region-free mask `0x00`). All CSS/AACS/CPRM authentication formats (AGID, Challenge, Key1, Title Key, ASF, Key Classes != 0) return `ILLEGAL REQUEST / INVALID FIELD IN CDB` (`05/24/00`) |
| `0xA3` | `SEND KEY` | **Not supported** — returns `ILLEGAL REQUEST / INVALID COMMAND OPERATION CODE` (`05/20/00`) |
| `0xAC` | `GET PERFORMANCE` | Nominal read performance for CD (48x), DVD (16x), BD (6x), and HD DVD (4x) |
| `0xAD` | `READ DISC STRUCTURE` | Formats `0x00` (DVD/HD DVD Physical Format Info with SL/DL geometry; BD Disc Information `DI` with SL/DL/XL geometry), `0x01` (Copyright Info as stored/none), `0x04` (Manufacturing Info), `0xFF` (Capabilities List). CSS Disc Key (`0x02`) and AACS formats (`0x80`–`0x86`) return `05/24/00` |
| `0xBB` | `SET CD SPEED` | Accepts requested read speed and updates reported current speed in Mode Page `0x2A` |
| `0xBD` | `MECHANISM STATUS` | Tray status |
| `0xBE` / `0xB9` | `READ CD` / `READ CD MSF` | Raw 2352-byte sectors + subchannel + C2 (when present) |

### Automatic MMC Profile Selection & Overrides

When a disc is loaded, LanDisc selects its MMC profile in priority order:

1. **Per-image override:** `<image>.landisc` sidecar (`profile: cd|dvd|bd|hddvd|auto`) or `iscsi.profile_overrides` in `landisc.yaml`.
2. **Global server override:** `iscsi.profile` in `landisc.yaml` (or `LANDISC_ISCSI_PROFILE`).
3. **Filesystem markers:**
   - `HVDVD_TS` or `ADV_OBJ` root directory → **HD DVD-ROM** (`0x0050`)
   - `BDMV` or `CERTIFICATE` root directory, or UDF revision ≥ 2.50 → **BD-ROM** (`0x0040`)
   - `VIDEO_TS` or `AUDIO_TS` root directory (when larger than a CD or UDF-formatted) → **DVD-ROM** (`0x0010`)
4. **Disc size thresholds (2048-byte logical blocks):**
   - ≤ 450,000 blocks (~921 MB, 99-minute CD) → **CD-ROM** (`0x0008`)
   - ≤ 4,173,824 blocks (~8.54 GB, DVD-9 dual-layer) → **DVD-ROM** (`0x0010`, SL ≤ 2,295,104 blocks / ~4.7 GB, DL > 2,295,104 blocks)
   - > 4,173,824 blocks → **BD-ROM** (`0x0040`, SL ≤ 25 GB, DL ≤ 50 GB, BD-XL > 50 GB up to 100/128 GB)

---

## Copy-Protection Fidelity (Reproduce Only What Was Recorded)

LanDisc's rule for game copy-protection checks is strict: **reproduce exactly what the disc image recorded from the original disc, and never invent data the image does not contain.** LanDisc does not implement per-protection spoofing, CSS/AACS/CPRM key handshakes, or synthetic fakes.

| Format | Raw 2352 | 96B P-W Subchannel (incl. bad Q CRC) | Bad-EDC Read Errors | C2 Error Pointers | DPM Timing | CD-TEXT | DVD Physical / BCA | Multi-session / Odd TOC |
|---|---|---|---|---|---|---|---|---|
| **ISO** | No (2048) | No | No | No | No | No | No | No |
| **BIN/CUE** | Yes | No (synthesized Q only) | Yes | Companion `.c2` if present | No | Partial | No | Yes (multi-FILE) |
| **CloneCD (`.ccd`/`.img`/`.sub`)** | Yes | **Yes** (`.sub` verbatim) | Yes | Companion `.c2` if present | No | No | No | **Yes** (raw full TOC) |
| **Alcohol 120% (`.mds`/`.mdf`)** | Yes | **Yes** (inline packed 96B) | Yes | Companion `.c2` if present | **Yes** (MDS DPM table) | No | Parsed when present | **Yes** |
| **BlindWrite 5/6 (`.b5t`/`.b6t`)** | Yes | **Yes** (inline Q16 or linear PW96) | Yes | Companion `.c2` if present | Parsed when present | **Yes** (when stored) | **Yes** (when stored) | **Yes** |
| **Nero (`.nrg`)** | Yes (PR 2) | When stored | Yes | No | No | When stored | No | Yes |
| **DiscJuggler (`.cdi`)** | Yes (PR 2) | When stored | Yes | No | No | No | No | Yes |
| **cdrdao (`.toc`/`.bin`)** | Yes (PR 2) | When stored | Yes | No | No | When stored | No | Yes |
| **MAME CHD (`.chd`)** | Yes | Yes (2448B CD frames) | Yes | No | No | No | No | Yes |

- **Subchannel:** When an image stores 96-byte P-W subchannel (`.sub`, MDS/MDF inline packed 96B, BlindWrite linear 96B), `READ CD` and `READ SUB-CHANNEL` serve the recorded bytes verbatim—including intentionally invalid Q CRCs used by LibCrypt / SecuROM / SafeDisc.
- **Bad-EDC & C2:** Sectors stored with an invalid EDC fail `READ(10)`/`READ(12)` with `MEDIUM ERROR / L-EC UNCORRECTABLE ERROR` (configurable via `reproduce_read_errors`). C2 error pointers are advertised in `GET CONFIGURATION` / Mode Page `0x2A` only when a companion `.c2` file exists.
- **MDS DPM:** When an MDS descriptor includes a Data Position Measurement table, LanDisc exposes the recorded sector-to-sector timing deltas for read timing reproduction.
- **DVD Physical / BCA & CD-TEXT:** `READ DISC STRUCTURE` format `0x03` (BCA) and `READ TOC` format `0x05` (CD-TEXT) return the dumped bytes only when the image actually stores them; otherwise they return `ILLEGAL REQUEST / INVALID FIELD IN CDB` (`05/24/00`).

---

## Rainbow Books & Optical Media Types

| Standard / Disc Type | Format Details | iSCSI Raw / MMC | SMB / AFP Slot Exposure | Notes |
|---|---|---|---|---|
| **Red Book (CD-DA)** | 2352-byte 44.1 kHz 16-bit stereo PCM, pregaps/index 0, pre-emphasis, CD-TEXT, CD+G/CD+EG (R-W subchannel) | Full raw 2352 + 96B subchannel via `READ CD`, `PLAY AUDIO`, `READ SUB-CHANNEL`, `READ TOC` (incl. CD-TEXT) | Audio tracks exposed as `.wav` & `.cda` (PR 4) | Bit-exact DAE & drive-side playback |
| **Yellow Book (CD-ROM)** | Mode 1 (2048B user data + EDC/ECC), Mode 2 Formless (2336B) | Full raw 2352 + cooked 2048 | ISO 9660 / Joliet / Rock Ridge / HFS files | Standard data CD-ROM |
| **CD-ROM XA** | Mode 2 Form 1 (2048B + EDC/ECC) & Mode 2 Form 2 (2324B) | Full raw 2352 + cooked 2048 | Form 1 files; Form 2 streams as RIFF CDXA `.DAT` (PR 4) | Used by VCD, SVCD, Photo CD, CD-i, PS1 |
| **Mixed Mode CD** | Data Track 1 + Audio Tracks 2..N (incl. HTOA hidden pregap audio in Track 1 Index 0) | Full raw 2352 + audio playback + HTOA via `READ CD` | Data files + audio tracks as `.wav`/`.cda` (PR 4) | Common on 1990s PC games |
| **Blue Book (Enhanced CD / CD Extra)** | Multisession: Session 1 audio, Session 2 data | Full multisession TOC + audio + data | Session 2 data files + Session 1 audio tracks (PR 4) | Supported via CUE/CCD/MDS/B6T |
| **White Book (VCD / SVCD)** | Mode 2 Form 2 MPEGAV / MPEG2 tracks | Full raw 2352 | ISO 9660 tree + RIFF CDXA `.DAT` (PR 4) | Mode 2 Form 2 sectors preserved |
| **Green Book (CD-i)** | Mode 2 XA, CD-i Ready / Bridge | Full raw 2352 | Bridge ISO 9660/XA files | Raw tracks served verbatim |
| **Beige Book (Photo CD)** | Multisession CD-ROM XA | Full multisession raw 2352 | ISO 9660/XA `PHOTO_CD/` tree | Supported |
| **Orange Book (CD-R / CD-RW)** | Multisession, TAO/DAO, packet-written UDF 1.50/2.01 | Full raw 2352 / cooked 2048 | ISO 9660 + UDF files | Supported |
| **Purple Book (DDCD)** | Double Density CD (1.3 GB) | Cooked 2048 (served if imaged; note most real drives cannot read DDCD) | ISO 9660 / UDF files | Reported as DVD profile above CD size threshold unless overridden |
| **Scarlet Book (SACD)** | Hybrid SACD (CD layer + HD DSD layer) | Hybrid CD layer supported as Red Book CD-DA | CD layer audio tracks; SACD DSD `.iso` served as raw file only | High-density DSD layer is not readable by standard MMC drives |
| **DVD-ROM / DVD-Video / DVD-Audio** | Single-layer (4.7 GB) & Dual-layer (8.5 GB), ISO 9660 + UDF 1.02–2.01 | MMC Profile `0x0010` (DVD-ROM), SL/DL Physical Format Info | ISO 9660 / UDF (`VIDEO_TS`, `AUDIO_TS`) | CSS never decrypted |
| **BD-ROM / BD-R / BD-XL** | SL (25 GB), DL (50 GB), XL (100/128 GB), UDF 2.50/2.60 Metadata Partition | MMC Profile `0x0040` (BD-ROM), SL/DL/TL/QL BD Disc Info | UDF 2.50/2.60 (`BDMV/`, etc.) | AACS/BD+ never decrypted |
| **HD DVD** | SL (15 GB) & DL (30 GB), UDF 2.50 | MMC Profile `0x0050` (HD DVD-ROM), SL/DL Physical Format Info | UDF 2.50 (`HVDVD_TS/`, `ADV_OBJ/`) | AACS never decrypted |
| **8 cm Mini Discs** | Mini CD (~210 MB), Mini DVD (~1.4 GB / 2.6 GB DL), Mini BD (~7.8 GB) | Served at exact image capacity & profile | Same as full-size equivalents | Supported via size & filesystem/override |
