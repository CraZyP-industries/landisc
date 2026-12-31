# Ripping discs with landisc-rip

`landisc-rip` is a small command-line tool that copies a physical disc in a local drive to an image LanDisc serves. Use it only for discs you own, and follow the copyright rules that apply to you.

```sh
go build -o landisc-rip ./cmd/landisc-rip

# Linux
./landisc-rip -device /dev/sr0 -o mygame

# Windows (run from an elevated prompt if the drive denies access)
landisc-rip -device D: -o mygame
```

| Option | Default | Meaning |
|---|---|---|
| `-device` | required | Optical drive: `/dev/sr0` or `/dev/cdrom` on Linux, `D:` or `\\.\D:` on Windows |
| `-o` | required | Output name. The extension is ignored; the tool picks `.bin`/`.cue` or `.iso` |
| `-retries` | 5 | Extra attempts for each sector that fails to read |
| `-subchannel` | true | Save subchannel data to `<name>.sub` when the drive can return raw P-W subchannel |

## Output

- **CDs** are written as BIN/CUE with raw 2352-byte sectors, which keeps sync, headers, EDC/ECC and audio sectors. The track layout comes from READ TOC/PMA/ATIP format 2 (full TOC), with the formatted TOC as a fallback. The CUE lists data tracks as `MODE1/2352` or `MODE2/2352` and audio tracks as `AUDIO`, so mixed-mode and audio CDs keep their tracks. When the drive returns raw subchannel data, it is saved deinterleaved in `<name>.sub`, next to `<name>.cue`, where LanDisc finds it.
- **Data DVDs** without encryption are written as a plain `<name>.iso` of 2048-byte sectors.

## Unreadable sectors

Sectors are read in blocks of 20 (16 for DVDs). When a block fails, each sector is read alone, with up to `-retries` extra attempts. A data sector that still cannot be read is stored so that LanDisc reports it as unreadable: if the drive returned nothing usable, a blank sector with the right header is written, and then the stored EDC is inverted. A sector the drive returned with a bad EDC or broken sync is kept as it is. This is the format described in [protected-discs.md](protected-discs.md), so deliberately unreadable sectors of protected discs stay unreadable in the image. At the end the tool prints how many sectors were unreadable.

Limits: an unreadable audio sector has no EDC, so it is stored as silence and cannot be marked unreadable. An unreadable DVD sector is stored as zeros. If a drive returns wrong data without an error, the tool cannot tell.

## Encrypted video discs

`landisc-rip` never decrypts anything and refuses discs with CSS or AACS encryption:

- A DVD whose copyright information (READ DVD STRUCTURE format 01h) reports CSS, or CPRM, is refused with exit status 3.
- Blu-ray discs are refused, because commercial Blu-ray video uses AACS and the tool does not tell video discs from data discs.

If a drive does not report the copyright information, the tool cannot detect CSS. Do not use it to copy encrypted discs.

## Platforms

- **Linux:** SCSI commands go through `SG_IO`. The user needs permission to open the drive, for example membership in the `cdrom` group.
- **Windows:** SCSI commands go through SPTI (`IOCTL_SCSI_PASS_THROUGH_DIRECT`).
- **macOS:** not supported yet. Raw SCSI access to optical drives on macOS needs the IOKit SCSITaskUserClient interface, which the tool does not use. Rip the disc on Linux or Windows, or with another tool that writes BIN/CUE with raw 2352-byte sectors (and a `.sub` file if available).

## Testing

The TOC parsing, CUE and subchannel writing, unreadable-sector marking, encryption refusal and the rip loop are unit-tested with a simulated drive. The tool has **not** been tested with a real optical drive, because none is available in the development environment.
