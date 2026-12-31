# Disk image formats

> For the detailed optical disc container, UDF/ISO/HFS filesystem, iSCSI MMC drive profile, and copy-protection fidelity matrix, see [docs/FORMATS.md](FORMATS.md).

LanDisc indexes every common retro optical, floppy, nibble/bitstream, flux and hard-disk image format. Each library entry says what kind of media it is and how LanDisc can serve it.

## How images are served

| Media kind | Examples | Optical CD/DVD slot | Raw file (HTTP, SMB, AFP) |
|---|---|---|---|
| `optical` | `.iso`, `.cue`/`.bin`, `.chd`, `.toast`, `.dmg` | Yes, when LanDisc can read the file system (ISO 9660, Joliet, UDF, HFS/HFS+) | Yes |
| `floppy` | `.img`, `.ima`, `.d64`, `.adf`, `.do`, `.po`, `.atr`, `.st` | No | Yes |
| `floppy_nibble` | Apple II `.nib`, `.woz`, Commodore `.g64`, nibtools `.nib`, `.ipf` | No | Yes |
| `floppy_flux` | `.a2r`, `.hfe`, `.scp`, `.mfm`, `.dfi`, `.ufi` | No | Yes |
| `disk` | `.hdv`, `.hdf`, `.hfv`, large raw `.img` | No | Yes |

- **Optical slots.** Loading a non-optical image into a slot fails with a clear error such as `apple2/game.nib is a floppy_nibble image (apple2-nib), not an optical disc, so it cannot be loaded into CD-ROM slot disc1`. The slot keeps the disc it had. The legacy swap page only lists optical images.
- **Raw file serving.** Every indexed image can be downloaded as-is. Emulators and hardware floppy emulators (FloppyEmu, FujiNet, Gotek/FlashFloppy, BlueSCSI) can use these files directly. Enable raw image downloads to browse the library at `/images/`.
- **Raw blocks.** Images with `raw_block: true` are headerless 512-byte-sector images, which block servers such as the mTCP NetDrive server can serve directly.

## Library fields

`GET /api/v1/library` keeps all earlier fields (`index`, `path`, `size`, `mtime`, `format`, `label`, `platform`, `mac`) and adds:

| Field | Meaning |
|---|---|
| `media_kind` | `optical`, `floppy`, `floppy_nibble`, `floppy_flux` or `disk` |
| `format_id` | Short canonical format name, such as `apple2-nib`, `apple2-woz`, `c64-g64`, `amiga-adf`, `atari-atx`, `hxc-hfe`, `supercard-pro`, `fat-floppy` or `dc42` |
| `platforms` | Matching platforms, such as `["apple2"]`, `["dos", "win31", "win9x"]`, `["classic-mac"]`, `["c64"]` or `["amiga"]`. The top-level folder name is included when there is one |
| `capabilities` | `optical_slot`, `raw_block` and `file_share` (always true) |

The older `format` field is unchanged: for `.iso`, `.img`, `.toast`, `.bin`, `.cue` and `.dmg` it is the probed file-system description (or `unknown`). For newly recognized extensions it holds the canonical format name.

Filters: `GET /api/v1/library?media_kind=floppy_nibble&platform=apple2`. The `platform` filter matches the older `platform` value or any entry in `platforms`.

`GET /api/v1/formats` lists every supported format with its extension, name, description, media kind, platforms and capabilities. It accepts the same `media_kind` and `platform` filters.

## Shared extensions

Some extensions are used by more than one machine. LanDisc tells them apart by file size and header (it reads at most the first 512 bytes):

| Extension | Rule |
|---|---|
| `.nib` | Starts with `MNIB-1541-RAW`: Commodore nibtools (`c64-nib`). 232960 bytes: Apple II raw GCR nibble (`apple2-nib`). Headerless nibtools dumps (about 30 to 84 tracks of 32512 bytes) are also `c64-nib` |
| `.dsk` | Starts with `MV - CPC` or `EXTENDED CPC DSK`: Amstrad CPC / ZX Spectrum +3 (`cpc-dsk`). 143360 or 143488 bytes: Apple II (`apple2-dsk`). D88 header: NEC PC-98 (`pc98-dsk`). Otherwise a PC FAT floppy (`fat-floppy`) |
| `.img` | A readable ISO 9660, UDF or HFS file system: optical (`optical-img`). FAT boot sector or a standard floppy size: PC floppy (`fat-floppy`). Larger than 4 MiB: raw hard-disk image (`disk-img`) |
| `.image` | Disk Copy 4.2 header: `dc42`. Raw floppy size: raw Classic Mac floppy |

Other header checks: `.woz` (`WOZ1`/`WOZ2`), `.2mg` (`2IMG`), `.a2r` (`A2R2`/`A2R3`), `.hfe` (`HXCPICFE`/`HXCHFEV3`), `.scp` (`SCP`), `.imd` (`IMD `), `.td0` (`TD`/`td`), `.g64` (`GCR-1541`), `.atx` (`AT8X`), `.ipf` (`CAPS`), `.chd` (`MComprHD`) and `.dc42` (Disk Copy 4.2 header with `01 00` at offset 82).

## Companion files

- `.cue`: indexed as one image. The `.bin`/`.iso` files it names are not listed separately. A `.bin` without a cue sheet is listed on its own.
- `.mds` (Alcohol 120%): indexed as one image. An `.mdf` with the same base name in the same folder is not listed separately. A standalone `.mdf` is listed.
- `.b6t` / `.b5t` (BlindWrite 5/6): indexed as one image. A `.b6i` or `.b5i` with the same base name in the same folder is not listed separately. A standalone `.b6i` or `.b5i` is listed.
- `.ccd` (CloneCD): indexed as one image. `.img` and `.sub` files with the same base name are not listed separately. `.sub` files are never listed on their own.

## Format matrix

| Extension | Format | Media kind | Platforms | Raw block | Description |
|---|---|---|---|---|---|
| `.iso` | `iso9660` | `optical` | dos, win31, win9x, windows, linux | no | ISO 9660 / UDF / HFS optical image |
| `.bin` | `bin-optical` | `optical` | dos, win31, win9x, windows, linux | no | Raw optical track (2048/2352-byte sectors), usually with a .cue sheet |
| `.cue` | `cue-sheet` | `optical` | dos, win31, win9x, windows, linux | no | CUE sheet describing a BIN/ISO optical image |
| `.chd` | `chd` | `optical` | dos, win31, win9x, windows, linux | no | MAME Compressed Hunks of Data (CD/DVD/hard disk) |
| `.mdf` | `mdf` | `optical` | dos, win31, win9x, windows, linux | no | Alcohol 120% media image |
| `.mds` | `mds` | `optical` | dos, win31, win9x, windows, linux | no | Alcohol 120% descriptor |
| `.b6i` | `b6i` | `optical` | dos, win31, win9x, windows, linux | no | BlindWrite 6 media image |
| `.b6t` | `b6t` | `optical` | dos, win31, win9x, windows, linux | no | BlindWrite 6 descriptor |
| `.b5i` | `b5i` | `optical` | dos, win31, win9x, windows, linux | no | BlindWrite 5 media image |
| `.b5t` | `b5t` | `optical` | dos, win31, win9x, windows, linux | no | BlindWrite 5 descriptor |
| `.nrg` | `nrg` | `optical` | dos, win31, win9x, windows, linux | no | Nero Burning ROM image |
| `.ccd` | `ccd` | `optical` | dos, win31, win9x, windows, linux | no | CloneCD descriptor |
| `.cdi` | `cdi` | `optical` | dos, win31, win9x, windows, linux | no | DiscJuggler image |
| `.toast` | `toast` | `optical` | classic-mac, dos, win9x | no | Roxio Toast optical image |
| `.cdr` | `cdr` | `optical` | classic-mac, dos, win9x | no | Classic Mac / DiscJuggler / raw optical image |
| `.dmg` | `dmg` | `optical` | classic-mac, macos | no | Apple UDIF disk image |
| `.cso` | `cso` | `optical` | dos, win31, win9x, windows, linux | no | Compressed ISO (CISO) |
| `.isz` | `isz` | `optical` | dos, win31, win9x, windows, linux | no | Compressed ISO (UltraISO) |
| `.img` | `fat-floppy` | `floppy` | dos, win31, win9x | yes | Raw sector image (PC floppy, or optical/hard disk) |
| `.ima` | `fat-floppy` | `floppy` | dos, win31, win9x | yes | Raw PC floppy image |
| `.vfd` | `fat-floppy` | `floppy` | dos, win31, win9x | yes | Virtual floppy disk (raw PC floppy) |
| `.flp` | `fat-floppy` | `floppy` | dos, win31, win9x | yes | Raw PC floppy image |
| `.dsk` | `fat-floppy` | `floppy` | dos, win31, win9x | yes | Raw PC floppy image |
| `.imd` | `imd` | `floppy` | dos, win31, win9x | no | ImageDisk image |
| `.td0` | `td0` | `floppy` | dos, win31, win9x | no | TeleDisk image |
| `.fdi` | `fdi` | `floppy` | dos, zx-spectrum, amstrad-cpc, msx | no | Formatted Disk Image |
| `.86f` | `86f` | `floppy` | dos, win31, win9x | no | 86Box floppy image |
| `.xdf` | `xdf` | `floppy` | dos, win31, win9x | yes | IBM XDF / Superformatted floppy image |
| `.dmf` | `dmf` | `floppy` | dos, win31, win9x | yes | Microsoft Distribution Media Format floppy |
| `.nib` | `apple2-nib` | `floppy_nibble` | apple2 | no | Apple II raw GCR nibble image (232960 bytes) |
| `.nb2` | `apple2-nb2` | `floppy_nibble` | apple2 | no | Apple II nibble image with timing bits |
| `.woz` | `apple2-woz` | `floppy_nibble` | apple2 | no | Apple II WOZ bitstream image |
| `.do` | `apple2-do` | `floppy` | apple2 | yes | Apple II DOS 3.3 order sector image |
| `.po` | `apple2-po` | `floppy` | apple2 | yes | Apple II ProDOS order sector image |
| `.2mg` | `apple2-2mg` | `floppy` | apple2 | no | Apple II 2IMG sector image |
| `.d13` | `apple2-d13` | `floppy` | apple2 | no | Apple II 13-sector DOS 3.2 image |
| `.hdv` | `apple2-hdv` | `disk` | apple2 | yes | Apple II ProDOS hard-disk image |
| `.edd` | `apple2-edd` | `floppy_nibble` | apple2 | no | Apple II Essential Data Duplicator nibble image |
| `.a2r` | `apple2-a2r` | `floppy_flux` | apple2 | no | Applesauce A2R flux image |
| `.dc42` | `dc42` | `floppy` | classic-mac | no | Disk Copy 4.2 image |
| `.image` | `mac-diskcopy` | `floppy` | classic-mac | no | Disk Copy 4.2 or raw Mac floppy image |
| `.smi` | `mac-smi` | `disk` | classic-mac | no | Self Mounting Image (Classic Mac) |
| `.ndif` | `mac-ndif` | `disk` | classic-mac | no | NDIF disk image (Classic Mac) |
| `.hfv` | `mac-hfv` | `disk` | classic-mac | no | HFS volume file (Basilisk II / SheepShaver) |
| `.hfs` | `mac-hfs` | `disk` | classic-mac | no | Raw HFS volume image |
| `.d64` | `c64-d64` | `floppy` | c64 | no | Commodore 1541 disk image |
| `.g64` | `c64-g64` | `floppy_nibble` | c64 | no | Commodore 1541 GCR bitstream image |
| `.d71` | `c128-d71` | `floppy` | c128, c64 | no | Commodore 1571 disk image |
| `.g71` | `c128-g71` | `floppy_nibble` | c128, c64 | no | Commodore 1571 GCR bitstream image |
| `.d81` | `c65-d81` | `floppy` | c64 | yes | Commodore 1581 disk image |
| `.d80` | `cbm-d80` | `floppy` | commodore-pet | no | Commodore 8050 disk image |
| `.d82` | `cbm-d82` | `floppy` | commodore-pet | no | Commodore 8250 disk image |
| `.nbz` | `c64-nbz` | `floppy_nibble` | c64 | no | Compressed Commodore nibtools nibble image |
| `.adf` | `amiga-adf` | `floppy` | amiga | yes | AmigaDOS floppy image |
| `.adz` | `amiga-adz` | `floppy` | amiga | no | Gzip-compressed AmigaDOS floppy image |
| `.dms` | `amiga-dms` | `floppy` | amiga | no | DiskMasher compressed Amiga image |
| `.ipf` | `ipf` | `floppy_nibble` | amiga | no | SPS/CAPS IPF preserved image |
| `.hdf` | `amiga-hdf` | `disk` | amiga | yes | Amiga hard-disk image |
| `.atr` | `atari-atr` | `floppy` | atari8 | no | Atari 8-bit disk image |
| `.atx` | `atari-atx` | `floppy` | atari8 | no | Atari 8-bit VAPI protected image |
| `.xfd` | `atari-xfd` | `floppy` | atari8 | no | Atari 8-bit raw sector image |
| `.dcm` | `atari-dcm` | `floppy` | atari8 | no | Atari 8-bit DiskComm compressed image |
| `.pro` | `atari-pro` | `floppy` | atari8 | no | Atari 8-bit APE ProSystem protected image |
| `.st` | `atarist-st` | `floppy` | atarist | yes | Atari ST raw floppy image |
| `.stx` | `atarist-stx` | `floppy` | atarist | no | Atari ST Pasti protected image |
| `.msa` | `atarist-msa` | `floppy` | atarist | no | Atari ST Magic Shadow Archiver image |
| `.dim` | `atarist-dim` | `floppy` | atarist | no | Atari ST FastCopy PRO image |
| `.ssd` | `acorn-ssd` | `floppy` | bbc, acorn | no | BBC Micro / Acorn single-sided DFS image |
| `.dsd` | `acorn-dsd` | `floppy` | bbc, acorn | no | BBC Micro / Acorn double-sided DFS image |
| `.adl` | `acorn-adl` | `floppy` | acorn, archimedes | no | Acorn ADFS large floppy image |
| `.trd` | `zx-trd` | `floppy` | zx-spectrum | no | ZX Spectrum TR-DOS image |
| `.scl` | `zx-scl` | `floppy` | zx-spectrum | no | ZX Spectrum SCL file image |
| `.d88` | `pc98-d88` | `floppy` | pc98, pc88, x1 | no | NEC PC-88/PC-98 D88 image |
| `.nfd` | `x68k-nfd` | `floppy` | x68000 | no | Sharp X68000 NFD image |
| `.hdm` | `pc98-hdm` | `floppy` | pc98 | yes | NEC PC-98 raw floppy image |
| `.jv1` | `trs80-jv1` | `floppy` | trs80 | no | TRS-80 JV1 image |
| `.jv3` | `trs80-jv3` | `floppy` | trs80 | no | TRS-80 JV3 image |
| `.dmk` | `dmk` | `floppy` | trs80, coco, msx | no | TRS-80 / CoCo DMK image |
| `.hfe` | `hxc-hfe` | `floppy_flux` | gotek, flashfloppy, dos, amiga, atarist | no | HxC / FlashFloppy HFE bitstream image |
| `.scp` | `supercard-pro` | `floppy_flux` | dos, amiga, atarist, c64, apple2 | no | SuperCard Pro flux image |
| `.mfm` | `kryoflux-mfm` | `floppy_flux` | dos, amiga, atarist | no | KryoFlux MFM stream or HxC MFM image |
| `.dfi` | `discferret-dfi` | `floppy_flux` | dos, amiga, c64 | no | DiscFerret flux image |
| `.ufi` | `ufi` | `floppy_flux` | dos, amiga, atarist | no | UFI flux image |
| `.nib` | `c64-nib` | `floppy_nibble` | c64 | no | Commodore nibtools nibble image |
| `.dsk` | `apple2-dsk` | `floppy` | apple2 | yes | Apple II 5.25-inch sector image (140K) |
| `.dsk` | `cpc-dsk` | `floppy` | amstrad-cpc, zx-spectrum | no | Amstrad CPC / ZX Spectrum +3 DSK image |
| `.dsk` | `pc98-dsk` | `floppy` | pc98 | no | NEC PC-98 D88 image |
| `.img` | `optical-img` | `optical` | dos, win31, win9x, windows, linux | no | Optical image (ISO 9660 / UDF / HFS) |
| `.img` | `clonecd-img` | `optical` | dos, win31, win9x, windows, linux | no | CloneCD data track |
| `.img` | `disk-img` | `disk` | dos, win31, win9x, windows, linux | yes | Raw hard-disk image |
| `.image` | `mac-raw-floppy` | `floppy` | classic-mac | yes | Raw Classic Mac floppy image |
