# Protected discs

Some CD software checks that its original disc is in the drive. This is common with older games, but it also affects newer software that asks for its disc, and computers that no longer have a CD or DVD drive. LanDisc does not crack, patch or bypass these checks. Instead, the iSCSI CD/DVD drive and the NetDrive server try to behave like a real drive, so a full raw image of a disc you own acts like that disc.

## Which images keep the disc details

| Image | Raw sectors | Unreadable spots | Subchannel | Notes |
|---|---|---|---|---|
| BIN/CUE with MODE1/2352 or MODE2/2352 | Yes | Yes | Only if a matching `.sub` file is next to it | Best choice for protected CDs |
| CloneCD `.ccd` + `.img` (+ `.sub`) | Yes | Yes | Yes, from `.sub` | The `.ccd` file is loaded as the image |
| Alcohol 120% `.mds` + `.mdf` | Yes | Yes, when the stored sectors include sync and EDC | Yes, when the `.mdf` stores subchannel | Images that store only 2048-byte user data can be loaded, but their missing headers and EDC are rebuilt, so stored read errors are lost |
| BlindWrite 5/6 `.b6t` + `.b6i` (and `.b5t` + `.b5i`) | Yes | Yes, when the stored sectors include sync and EDC | Yes, when the `.b6i` stores linear 96-byte PW or 16-byte Q subchannel | The `.b6t`/`.b5t` file is loaded as the image; 2048-byte cooked blocks rebuild headers and EDC |
| Plain `.iso`, or MODE1/2048 cues | No | No | No | Only the 2048-byte user data is stored, so damaged spots and raw sector data are lost |

A plain ISO can never keep the deliberately unreadable spots that some protection schemes look for. Use a raw image made from the original disc.

## What the iSCSI drive does with a raw image

- **READ(10) and READ(12).** If a sector is stored with a bad error detection code (EDC), a real drive cannot read it. LanDisc returns CHECK CONDITION with MEDIUM ERROR, UNRECOVERED READ ERROR, L-EC UNCORRECTABLE ERROR (03/11/05), and puts that sector's LBA in the sense data. Good sectors are served as before.
- **READ CD (0xBE) and READ CD MSF (0xB9).** These return the stored raw sector, with the parts the client asks for: sync, header, sub-header, user data, EDC/ECC, C2 error bytes and subchannel. For plain ISOs, LanDisc builds a Mode 1 sector from the 2048-byte data. These reads use the same EDC checks and error recovery settings as READ(10) and READ(12).
- **Subchannel.** If the image has subchannel data, its contents are kept as stored, including altered Q frames and bad Q checksums. LanDisc converts only the layout to the format that [MMC-3](https://www.cs.rit.edu/usr/local/pub/wrc/doc/hardware/scsi/scsi3/cmdsets/mmc3r10g.pdf) defines for READ CD (section 5.17, tables 152, 155 and 156). A Q read returns the 12 stored Q bytes and four final bytes. Raw P-W and R-W reads return 96 bytes with one bit per channel in each byte. Without stored subchannel data, LanDisc makes normal Q data from the track layout.
- **READ SUB-CHANNEL** reports the last sector read on that connection. It also returns recorded media catalog numbers and ISRCs from the subchannel, CUE sheet or CloneCD control file. The first such request scans the stored subchannel data once; this reads the whole MDF file when its sectors include subchannel data.
- **READ TOC (formats 0, 1 and 2)** follows the track layout in the image, including audio tracks on mixed-mode discs. For a CloneCD image with a complete TOC whose logical sector 0 is the start of the disc, format 2 returns the recorded TOC entries, including extra session entries (see the [CloneCD format](https://problemkaputt.de/psxspx-cdrom-disk-images-ccd-img-sub-clonecd.htm)).
- **C2 error bytes** come from a `.c2` file next to the image if there is one. Without it, bad sectors are reported with all C2 bits set. The drive only says it supports C2 pointers when a `.c2` file is present.

## What the NetDrive server does with a raw image

When a client reads a slot that holds a raw image, NetDrive uses the same EDC checks as iSCSI. This applies to BIN/CUE, bare BIN, CloneCD, Alcohol 120% MDS/MDF and BlindWrite B6T/B6I (B5T/B5I) images. If any part of the requested range falls in a bad 2048-byte CD sector, the whole read fails: the NetDrive response has result code 1 and an optional text message (`read error: unreadable sector N`, where N is the CD sector), and carries no sector data. Retries of that request get the same error.

Optional protocol v3 read-ahead stops before the first bad sector. The client receives the error when it reads that sector itself. Plain ISOs, floppy and disk images, and library images opened directly by file name are unchanged.

Error reproduction is on by default for NetDrive, as for iSCSI, and the settings under [Turning error reproduction off](#turning-error-reproduction-off) apply to both. This NetDrive behavior is covered by unit tests with synthetic images; it has not been tested with a live DOS, Windows or Mac client.

## Making images

[`landisc-rip`](disc-rip.md) copies a disc in a local drive to BIN/CUE with raw sectors and subchannel data, and stores sectors it cannot read with a bad EDC, so the iSCSI drive and the NetDrive server reproduce the read error.

## Read error recovery page

The default for page **01h** is 00h. For an unreadable Mode 1 or Mode 2 sector, the drive transfers any good sectors before it, does not transfer the bad sector, and returns CHECK CONDITION 03/11/05 with the bad sector's LBA. Audio sectors have no EDC and are returned unchanged. Mode 2 Form 2 sectors use their optional EDC; if that EDC is zero, there is no stored EDC to check.

[MMC-3, section 6.3.4](https://www.cs.rit.edu/usr/local/pub/wrc/doc/hardware/scsi/scsi3/cmdsets/mmc3r10g.pdf) defines this page for commands that read data. MMC-4 also lists READ CD explicitly as a command that uses this page. Actual drives can differ in which settings they support.

**MODE SENSE(6)/(10)** reports the current, changeable and default values. **MODE SELECT(6)/(10)** changes page 01h for the current drive. Settings stay in place when the disc changes and reset when the server restarts.

| Page 01h byte 2 | Result for a bad data sector |
|---|---|
| 00h (default) | Return the preceding good sectors and MEDIUM ERROR |
| 20h (TB) | Also return the bad sector, then MEDIUM ERROR |
| 10h or 30h (RC) | Return all requested sectors, then MEDIUM ERROR for the first bad sector |

Disabling layered correction with **DCR** (bit 0) does not suppress the error. **PER** and **DTE** control reporting of recovered errors; LanDisc serves stored sectors and has no recovered-error information to report. The read retry count can be changed, but LanDisc does not need physical retries.

## Turning error reproduction off

Error reproduction is on by default for raw images, over both iSCSI and NetDrive. Plain ISOs are never affected. The existing `iscsi` settings control both servers, including when only NetDrive is enabled.

- Globally: set `iscsi.reproduce_read_errors: false` in `landisc.yaml`.
- For some images: list them in `iscsi.read_errors_off`, by library path or file name.
- For one image: put a file named `<image>.landisc` next to it containing `reproduce_read_errors: false`.

## What has been tested

- Unit tests with small synthetic BIN/CUE, CloneCD and Alcohol images.
- Earlier test, over iSCSI: a raw BIN/CUE of the Command & Conquer: Tiberian Sun GDI disc (SafeDisc 1). With READ(10), exactly the 801 sectors stored with a bad EDC (LBAs 831 to 10016) returned medium errors, and every other sector matched the image. In this earlier test, READ CD returned the stored raw sectors unchanged.
- On Windows XP, the disc showed up as CD-ROM drive E: with the label TS1, and its files could be listed.

### Full sector checks with READ CD errors

Over iSCSI, all 346,815 sectors of the same Tiberian Sun disc were checked in both the BIN/CUE image and a CCD/IMG/SUB set assembled from the same raw sector data and its recorded subchannel. For each format and for both READ(10) and READ CD (flags F8h), exactly the 801 sectors with a bad EDC returned 03/11/05 with the correct LBA. The other 346,014 sectors matched the source image byte for byte. There were no unexpected errors, including in the multi-sector reads. With TB (20h) and with RC (10h), all 801 bad sectors returned their stored raw bytes together with the medium error. Six sampled CloneCD sectors also returned the stored subchannel.

### Windows XP game test with READ CD errors

The installed, unmodified Command & Conquer: Tiberian Sun (SafeDisc 1.11) was started with `GAME.EXE` on Windows XP SP3 in QEMU. LanDisc served the raw BIN/CUE image over iSCSI with the default error recovery settings. The game did not send MODE SELECT.

- **Disc inserted:** before this change, the game showed "Please insert the correct CD-ROM". After the change, the game continued after READ CD returned 03/11/05 for a bad sector and displayed the Tiberian Sun title screen.
- **Disc ejected:** the game showed "Cannot locate the CD-ROM" and asked to insert the correct CD-ROM.
- **Disc remounted:** the game again reached the Tiberian Sun title screen.
- **Disc inserted, repeated launch:** the game again continued after a bad-sector error and reached the title screen.

The disc check therefore passed in all three launches with the disc inserted under the default display settings. The centre of the title screen was a black rectangle where the menu should appear. Windows listed the game as running. Later disc reads, during the remounted launch and while changing display settings, were normal READ(10) reads and succeeded; there were no unexpected read errors.

DxDiag reported Windows' generic VGA driver and said that DirectDraw and Direct3D acceleration were not available. Switching the Windows desktop from 32-bit to 16-bit colour and launching the game once more reached the same title screen, but the centre was still missing its menu. No game files were changed. The black rectangle remains an unresolved, suspected virtual machine graphics problem. Gameplay was not tested.

### Retest with the subchannel changes

Command & Conquer: Tiberian Sun (SafeDisc 1.11) was run again on Windows XP SP3 with the subchannel changes from #32. With the disc inserted, 2 of 2 launches reached the title screen. With the disc ejected, the game refused to start. A scan found exactly the same 801 bad sectors. Gameplay was not tested.

### Windows 11 game test with SafeDiscShim

The same Tiberian Sun disc was tested on Windows 11 with SafeDiscShim 0.9.0. The first launch with the disc inserted reached the title screen and then crashed in `drvmgt.dll`. With the disc ejected, the game asked for the correct CD-ROM. After reloading the disc, the game crashed at startup, and one retry also crashed. See [Windows 11 game test](safediscshim.md#windows-11-game-test) for details.

Not tested yet: gameplay from the LanDisc drive on Windows, Windows 10, DVDs, later SafeDisc versions, SecuROM and other schemes. The CloneCD test used a CCD/IMG/SUB set assembled from a raw disc dump, not a dump made by CloneCD itself. Only synthetic Alcohol images have been tested.

## Protection schemes

Only the SafeDisc 1.11 disc check in Command & Conquer: Tiberian Sun has been tested with a game, on Windows XP and, with the crashes described above, on Windows 11. "Should work" below is an inference from the stored data and the drive standard, not a test result. Use a raw image of an original disc you own. Other editions of the same game may use different protection.

| Scheme | Status | Suggested game and source of its protection |
|---|---|---|
| SafeDisc 1.11 | Tested, including a retest with the subchannel changes | Command & Conquer: Tiberian Sun, GDI disc, on Windows XP (see above) |
| LaserLock | Should work, untested | Airline Tycoon ([Redump](http://redump.org/disc/91729/)) |
| Older SecuROM (up to 4.6) | Should work, untested, with stored subchannel data | Diablo II, disc 2, SecuROM 3.17 ([Redump](http://redump.org/disc/52863/)) |
| Later SecuROM (4.7 and later) | Not supported; later versions may also need online activation | Silent Hill 3, disc 1 rerelease, SecuROM 4.85 ([Redump](http://redump.org/disc/82225/)) |
| SafeDisc 2 and later | Not supported in full; unreadable sectors are reproduced | Max Payne, SafeDisc 2.30 ([Redump](http://redump.org/disc/9819/)) |
| TAGES | Not supported | Moto Racer 3 ([Redump](http://redump.org/disc/31578/)) |
| StarForce | Not supported | Tom Clancy's Splinter Cell: Chaos Theory ([Redump](http://redump.org/disc/17751/)) |
| LibCrypt (PlayStation) | Should serve the same Q data, untested; LanDisc iSCSI is not a PlayStation drive | MediEvil, European PlayStation disc ([Redump](http://redump.org/disc/592/)) |
| ProtectCD | Not supported; early versions are partly reproduced | Gothic ([Redump forum report](http://forum.redump.org/post/6632/)) |
| CD-Cops | Not supported | Agent Hugo ([PCGamingWiki list](https://www.pcgamingwiki.com/wiki/CD-Cops)) |

### What a faithful drive would reproduce

**Documented** facts below come from the linked public sources. **Inference** describes what follows for LanDisc.

- **LaserLock.** Documented: a hidden directory contains damaged data that causes read errors ([Wikipedia](https://en.wikipedia.org/wiki/LaserLock)). Redump records these ranges for Airline Tycoon. Inference: a raw image that stores those sectors with bad EDCs already gets the same medium errors as SafeDisc 1. False or missing errors in the image would change the result.
- **Older SecuROM.** Documented: early versions use data in the P/Q subchannel ([Redump forum](http://forum.redump.org/post/54310/)); SecuROM 4.6 used non-standard SubQ data ([2007 Wikipedia article](https://wikipedia2007.classicistranieri.com/200704/en/s/e/c/SecuROM_2414.html)). Inference: CloneCD or BIN/CUE with the original `.sub` data should be enough for versions that only read these bytes. Without it, LanDisc generates normal Q data and the mark is missing.
- **Later SecuROM.** Documented: SecuROM 4.7 measures data density using timing, and later versions also use data position measurement. Some versions also detect virtual drives or require online activation ([2007 Wikipedia article](https://wikipedia2007.classicistranieri.com/200704/en/s/e/c/SecuROM_2414.html), [Wikipedia](https://en.wikipedia.org/wiki/SecuROM)). Inference: returning stored sectors and subchannels does not reproduce these measurements.
- **SafeDisc 2 and later.** Documented: SafeDisc 2 added weak sectors; SafeDisc 2.50 added detection of recordable-disc ATIP data; later versions use a driver that newer Windows versions block ([Wikipedia](https://en.wikipedia.org/wiki/SafeDisc), [weak sectors](https://www.alexander-noe.com/weaksectors/index-eng.html)). Inference: LanDisc returns each stored sector and its recorded error the same way every time. It does not model weak sectors.
- **TAGES.** Documented: TAGES uses twin sectors, where two physical sectors carry the same address and the result depends on the direction of the seek ([Wikipedia](https://en.wikipedia.org/wiki/Tag%C3%A8s), [CD/DVD copy protection](https://en.wikipedia.org/wiki/CD/DVD_copy_protection)). Redump notes that the Moto Racer 3 twin sectors were not inserted into its image. Inference: LanDisc stores and returns one sector per address.
- **StarForce.** Documented: Redump describes StarForce and later SecuROM as physical protections that measure distances between sectors, and says their dumps need Alcohol MDS data ([Redump](http://www.wiki.redump.org/index.php?title=IBM_PC:_SecuROM_/_StarForce_protection), [StarForce](http://www.wiki.redump.org/index.php?title=StarForce)). Inference: the physical measurements are missing.
- **Other schemes.** Documented: LibCrypt stores altered Q data with bad checksums ([psx-spx](https://www.problemkaputt.de/psxspx-cdrom-protection-libcrypt.htm)). ProtectCD before version 5 uses unusual tracks and errors; versions 5 and 6 use data position measurement ([Redump](http://www.wiki.redump.org/index.php?title=VOB_ProtectCD_/_DVD)). CD-Cops uses data position measurement ([Redump](http://wiki.redump.org/index.php?title=CD-Cops_/_DVD-Cops)). Some discs use unusual tables of contents or dummy files ([Wikipedia](https://en.wikipedia.org/wiki/CD/DVD_copy_protection)). Inference: stored Q fixes help LibCrypt, and sector errors and recorded CloneCD TOCs help with some early ProtectCD, TOC and dummy-file checks. A program that only checks for a file or disc label needs only a normal image of that disc.

### Later work

- **Physical timing and density.** This needs a recording of the original disc's sector positions or density, a way to store those measurements, and a model of drive speed, seeking and rotation. Network delay on iSCSI would also make client-side timing hard to reproduce.
- **MDS/MDF measurements.** LanDisc reads sectors, track layout, sessions, pregaps and subchannels from MDS/MDF. The extra data blocks at the offset in MDS header field 0x54 (called DPM data, or read errors, in public descriptions of the format) are not read. Reading the extra measurement data would require a documented parser for those fields, validation with images of owned discs, and the timing model above.
- **Twin sectors and weak sectors.** These need an image format that records extra sectors or varying readings, plus drive state that depends on previous reads.
- **Other disc metadata.** Later work could return recorded TOC entries from other layouts, preserve CUE pregap directives, and report the actual tracks in READ DISC INFORMATION and READ TRACK INFORMATION.

## Alcohol 120% MDS/MDF details

The `.mds` descriptor is loaded as the image, and the sector data comes from the `.mdf` file it names (or the `.mdf` with the same base name). The layout follows the public descriptions in [PSXSPX, MDS/MDF (Alcohol 120%)](https://problemkaputt.de/psxspx-cdrom-disk-images-mds-mdf-alcohol-120.htm) and the libmirage MDS parser ([cdemu](https://github.com/cdemu/cdemu/tree/master/libmirage/images/image-mds)).

- **Tracks and sessions.** Track numbers, start sectors, control flags, modes and session numbers come from the descriptor. The lead-out comes from the A2 entry of the last session. READ TOC formats 0, 1 and 2 use this layout.
- **Pregaps.** The pregap length in each track's extra block is reported as INDEX 00. Pregap sectors are normally not stored in the MDF, so they are not readable. If the gap between two tracks in the MDF is large enough to hold the pregap, the stored pregap sectors are used.
- **Sector sizes.** 2352-byte sectors are used as stored. 2448-byte sectors carry 96 bytes of interleaved subchannel. Sectors stored as 2048 (Mode 1 or Mode 2 Form 1 user data), 2336 (Mode 2 without sync) or 2324/2328 (Mode 2 Form 2) bytes are rebuilt into 2352-byte sectors with generated sync, headers and, where missing, EDC. DVD MDS images with 2048-byte sectors are read the same way.
- **Unreadable spots.** These are found from the stored EDC, as for other raw images. This works only when the MDF stores full 2352-byte sectors.
- **Not supported yet.** DPM or read-error blocks, DVD disc structures and BCA data, MDF data split across several files, and CD-TEXT.
