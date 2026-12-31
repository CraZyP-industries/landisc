# CD Audio & Rainbow Books

LanDisc supports bit-exact digital audio extraction (DAE), drive-side CD audio playback emulation, SMB/AFP `.wav`/`.cda` track exposure, and a generic HTTP CD-audio streaming protocol for client software, emulators, and future analog CD-IN hardware bridges.

## Supported Disc Types (Red Book, Mixed Mode, Blue Book, White Book, HTOA)

- **Red Book (CD-DA):** Bit-exact 2352-byte 44.1 kHz 16-bit signed little-endian stereo PCM via `READ CD` (`0xBE`) and `READ CD MSF` (`0xB9`), including pregaps (Index 0), inter-track gaps, pre-emphasis & 4-channel control flags, CD+G / CD+EG R-W subchannel, and CD-TEXT when stored.
- **Mixed Mode & HTOA:** Data track 1 + audio tracks 2..N. Hidden Track One Audio (HTOA in Track 1 Index 0) is readable via `READ CD` and exported as `Track00_HTOA.wav` in SMB/AFP slot views.
- **Blue Book (CD Extra / Enhanced CD):** Multisession discs (audio session 1, data session 2) expose data files alongside `TrackNN.wav` and `TrackNN.cda` over SMB/AFP.
- **White Book (VCD / SVCD):** Mode 2 Form 2 (2324-byte) MPEG tracks are served raw over iSCSI and can be wrapped in standard RIFF CDXA containers (`WriteRIFFCDXA`) for `.DAT` playback over SMB/AFP.

## SMB / AFP Exposure

When a Red Book audio CD, Mixed Mode disc, or Blue Book CD Extra is loaded into a slot:

- Each audio track is exposed in the slot's PC/Mac share as **`TrackNN.wav`** (44.1 kHz, 16-bit signed LE stereo PCM) and **`TrackNN.cda`** (standard 44-byte Windows RIFF CDDA shortcut).
- If Track 1 has an audio pregap (`INDEX 00` before `INDEX 01`), it is exposed as **`Track00_HTOA.wav`**.

## iSCSI MMC Drive-Side Audio Emulation

- **Playback commands:** `PLAY AUDIO (10)` (`0x45`), `PLAY AUDIO MSF` (`0x47`), `PLAY AUDIO (12)` (`0xA5`), `PLAY AUDIO TRACK INDEX` (`0x48`), `PAUSE/RESUME` (`0x4B`), `STOP PLAY/SCAN` (`0x4E`), and `SCAN` (`0xBA`).
- **Position & status:** `READ SUB-CHANNEL` (`0x42`) reports MMC status codes (`0x11` playing, `0x12` paused, `0x13` completed, `0x15` stopped) and advances the play position at exactly **75 sectors/second** so games that time music or events to subchannel position stay synchronized.
- **Volume & channel mapping (Mode Page `0x0E`):** Both `MODE SENSE` and `MODE SELECT` support Page `0x0E` (CD Audio Control Page), storing port selection (`port0`, `port1`) and 0–255 left/right volume levels.
- **Data-read protection:** `READ(10)`/`READ(12)` on an audio sector returns `ILLEGAL REQUEST / ILLEGAL MODE FOR THIS TRACK` (`05/64/00`).

## Generic Drive-Side CD-Audio Streaming Protocol

Because iSCSI carries SCSI commands and data without an analog audio cable, LanDisc exposes a generic HTTP audio protocol synchronized with the iSCSI drive's playback state:

- **`GET /api/v1/slots/{name}/audio/state`** — Returns JSON with `status` (`playing`/`paused`/`completed`/`stopped`), `status_code`, `start_lba`, `end_lba`, `position_lba`, `position_ms`, `sample_rate` (44100), `channels` (2), `bits_per_sample` (16), `volume_left`, `volume_right`, `port0`, `port1`, and `generation`.
- **`POST /api/v1/slots/{name}/audio/control`** — JSON body `{"action": "play"|"pause"|"resume"|"stop"|"volume", "start_lba": ..., "end_lba": ..., "volume_left": ..., "volume_right": ...}`.
- **`GET /api/v1/slots/{name}/audio/stream?start=<lba>&end=<lba>&format=pcm|wav`** — Streams bit-exact 44.1 kHz 16-bit signed LE stereo PCM (`audio/L16; rate=44100; channels=2`, or `audio/wav` when `format=wav`). If `start`/`end` are omitted while playing, streams from the current play position to `end_lba`.

### Consumer Paths

1. **Client software playback (Windows 9x / NT / modern Windows & macOS):** A lightweight host helper watches `/api/v1/slots/{name}/audio/state`, fetches `/audio/stream` for the active range, applies `volume_left`/`volume_right`, and plays it through the local OS audio device (or Windows' CD Audio mixer line where present). Plain MS-DOS without a background audio driver cannot play networked PCM audio locally; DOS games should use either the hardware CD-IN bridge below or ripped audio.
2. **Emulator / VM CD-audio source (design):** Emulators such as 86Box, PCem, DOSBox-X, and QEMU can subscribe to `/api/v1/slots/{name}/audio/state` and pull raw 44.1 kHz stereo PCM from `/audio/stream` into their virtual CD-ROM mixer channel with sub-sector position accuracy.
3. **Hardware analog CD-IN bridge (design):** A small network board (e.g., Raspberry Pi Zero 2 W or ESP32 + I2S DAC such as PCM5102A) polls `/api/v1/slots/{name}/audio/state` over LAN, streams `/audio/stream?format=pcm` to the I2S DAC, scales output by `volume_left`/`volume_right`, and wires its line-level stereo output directly into a retro PC sound card's 4-pin MPC-2 `CD-IN` header. Real MS-DOS and Win9x games then receive true analog Red Book CD music mixed in hardware by the Sound Blaster / Gravis Ultrasound with zero DOS TSR overhead.
