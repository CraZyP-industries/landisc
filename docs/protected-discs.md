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
- **READ CD (0xBE) and READ CD MSF (0xB9).** These return the stored raw sector, with the parts the client asks for: sync, header, sub-header, user data, EDC/ECC, C2 error bytes and subchannel. For plain ISOs, LanDisc builds a Mode 1 sector from the 2048-byte data.
- **Subchannel.** If the image has subchannel data, it is returned as stored. Otherwise LanDisc makes normal Q subchannel data from the track layout.
- **READ SUB-CHANNEL and READ TOC (formats 0, 1 and 2)** follow the track layout in the image, including audio tracks on mixed-mode discs.
- **C2 error bytes** come from a `.c2` file next to the image if there is one. Without it, bad sectors are reported with all C2 bits set. The drive only says it supports C2 pointers when a `.c2` file is present.

## Turning error reproduction off

Error reproduction is on by default for raw images. Plain ISOs are never affected.

- Globally: set `iscsi.reproduce_read_errors: false` in `landisc.yaml`.
- For some images: list them in `iscsi.read_errors_off`, by library path or file name.
- For one image: put a file named `<image>.landisc` next to it containing `reproduce_read_errors: false`.

## What has been tested

- Unit tests with small synthetic BIN/CUE, CloneCD and Alcohol images.
- Over iSCSI, a raw BIN/CUE of the Command & Conquer: Tiberian Sun GDI disc (SafeDisc 1). Exactly the 801 sectors stored with a bad EDC (LBAs 831 to 10016) returned medium errors, and every other sector matched the image. READ CD returned the stored raw sectors unchanged.
- On Windows XP, the disc showed up as CD-ROM drive E: with the label TS1, and its files could be listed.

Not tested yet: the game running from the LanDisc drive on Windows, Windows 10/11, DVDs, later SafeDisc versions, SecuROM and other schemes, and real CloneCD or Alcohol images (only synthetic ones).
