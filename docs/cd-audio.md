# CD audio tracks

Mixed-mode discs (a data track followed by audio tracks) and audio CDs work over the iSCSI CD-ROM drive when they are stored as raw images: BIN/CUE with `AUDIO` tracks (one file or one file per track), CloneCD `.ccd`/`.img`, or Alcohol 120% `.mds`/`.mdf` with 2352-byte sectors.

## What the iSCSI drive does

- **Table of contents.** READ TOC/PMA/ATIP formats 0, 1 and 2 list every track with its control bits, so audio tracks are reported as audio (control 0h) and data tracks as data (control 4h). Audio-only CDs can be loaded into a slot; their PC and Mac views are empty.
- **READ CD and READ CD MSF** return the stored 2352-byte CD-DA sectors of audio tracks, with subchannel data when the image has it.
- **READ(10) and READ(12)** of a sector in an audio track return CHECK CONDITION, ILLEGAL REQUEST, ILLEGAL MODE FOR THIS TRACK (05/64/00), as a real drive does.
- **PLAY AUDIO (10) (45h), PLAY AUDIO MSF (47h), PLAY AUDIO (12) (A5h) and PLAY AUDIO TRACK INDEX (48h)** start playback. **PAUSE/RESUME (4Bh)** pauses and resumes it, and **STOP PLAY/SCAN (4Eh)** or START STOP UNIT stops it.
- **READ SUB-CHANNEL** reports the audio status: 11h playing, 12h paused, 13h play completed, 15h no audio status. While audio plays or is paused, the current-position format reports the play position.

## No sound over iSCSI

Playback is **status emulation**. iSCSI carries SCSI commands and data, not sound, so LanDisc cannot play CD audio on the client's speakers. Instead the drive moves the play position forward in real time (75 sectors per second) and reports the matching status, the way virtual drives do. Games that start a track and wait for it to finish, or that check the play position, keep running instead of hanging, but nothing is heard.

Games that play their music as CD audio through the drive's analog output (or through digital audio extraction in the player) will be silent. The usual fix is to rip the audio tracks to files, for example OGG or WAV files next to the game, and use a CD audio replacement layer or a game patch that plays those files. Which replacement works depends on the game and the operating system.

Swapping or ejecting the disc stops emulated playback.

## MS-DOS driver LANDRV.SYS

`LANDRV.SYS` serves the data of a slot through MSCDEX. It does not support CD audio:

- IOCTL Input subcommands 4 (audio channel info), 10 (audio disc info), 11 (audio track info), 12 (Q channel info), 13 (sub-channel info) and 15 (audio status info) return "unknown command".
- The Play Audio (131) and Resume Audio (136) device commands are not implemented, and neither is the IOCTL Output audio channel control (3).
- MSCDEX audio disc info is not available, so MSCDEX reports a disc with one data track.

Audio status emulation was not added to the driver: the DOS driver reads a cooked 2048-byte view of the data track over the NetDrive protocol, which carries no track layout or audio sectors, so the driver would need a new server request to learn the tracks. DOS games that need CD audio are better served by the iSCSI drive where the client supports it, or by ripped audio files.

## Testing

The unit tests use small synthetic mixed-mode and audio images in BIN/CUE (single and multi-file), CloneCD and Alcohol 120% formats. They check the TOC control bits, READ CD of audio sectors, the READ(10) refusal, and play, pause, resume, completion and stop with a simulated clock. Playback has not been tested with a real game or operating system.
