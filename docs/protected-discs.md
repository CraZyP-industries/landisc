# Protected discs

Some CD software checks that its original disc is in the drive. This is common with older games, but it also affects newer software that asks for its disc, and computers that no longer have a CD or DVD drive. LanDisc does not crack, patch or bypass these checks. Instead, the iSCSI CD/DVD drive tries to behave like a real drive, so a full raw image of a disc you own acts like that disc.

## Which images keep the disc details

| Image | Raw sectors | Unreadable spots | Subchannel | Notes |
|---|---|---|---|---|
| BIN/CUE with MODE1/2352 or MODE2/2352 | Yes | Yes | Only if a matching `.sub` file is next to it | Best choice for protected CDs |
| CloneCD `.ccd` + `.img` (+ `.sub`) | Yes | Yes | Yes, from `.sub` | The `.ccd` file is loaded as the image |
| Alcohol 120% `.mds` + `.mdf` | Yes, when the `.mdf` stores 2352-byte sectors | Yes | Yes, when the `.mdf` stores 2448-byte sectors | Cooked 2048-byte MDS images are not raw |
| Plain `.iso`, or MODE1/2048 cues | No | No | No | Only the 2048-byte user data is stored, so damaged spots and raw sector data are lost |

A plain ISO can never keep the deliberately unreadable spots that some protection schemes look for. Use a raw image made from the original disc.

## What the iSCSI drive does with a raw image

- **READ(10) and READ(12).** If a sector is stored with a bad error detection code (EDC), a real drive cannot read it. LanDisc returns CHECK CONDITION with MEDIUM ERROR, UNRECOVERED READ ERROR, L-EC UNCORRECTABLE ERROR (03/11/05), and puts that sector's LBA in the sense data. Good sectors are served as before.
- **READ CD (0xBE) and READ CD MSF (0xB9).** These return the stored raw sector, with the parts the client asks for: sync, header, sub-header, user data, EDC/ECC, C2 error bytes and subchannel. For plain ISOs, LanDisc builds a Mode 1 sector from the 2048-byte data. These reads use the same EDC checks and error recovery settings as READ(10) and READ(12).
- **Subchannel.** If the image has subchannel data, it is returned as stored. Otherwise LanDisc makes normal Q subchannel data from the track layout.
- **READ SUB-CHANNEL and READ TOC (formats 0, 1 and 2)** follow the track layout in the image, including audio tracks on mixed-mode discs.
- **C2 error bytes** come from a `.c2` file next to the image if there is one. Without it, bad sectors are reported with all C2 bits set. The drive only says it supports C2 pointers when a `.c2` file is present.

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

Error reproduction is on by default for raw images. Plain ISOs are never affected.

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

Not tested yet: gameplay from the LanDisc drive on Windows, Windows 10/11, DVDs, later SafeDisc versions, SecuROM and other schemes. The CloneCD test used a CCD/IMG/SUB set assembled from a raw disc dump, not a dump made by CloneCD itself. Only synthetic Alcohol images have been tested.
