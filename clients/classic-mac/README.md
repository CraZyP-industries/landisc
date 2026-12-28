# LanDisc Classic (Classic Mac OS controller)

Native Toolbox controller for **System 7.0 through Mac OS 9.2.2** on 68k and PowerPC Macs.

## Transport Modes

LanDisc Classic automatically picks the best available transport at runtime:

1. **HTTP API over Open Transport** (System 7.5.3 - Mac OS 9.2.2, 68k and PowerPC): detected via `Gestalt(gestaltOpenTpt)`, resolves both IPv4 addresses and hostnames via `OTInetStringToAddress`, and talks directly to LanDisc's REST API over HTTP/1.0.
2. **HTTP API over MacTCP** (System 7.0 - 7.5.1, 68k and PowerPC): detected via `OpenDriver("\p.IPP")` when Open Transport is absent. Connects to IPv4 addresses directly over TCP.
3. **`_LANDISC` Share Fallback** (zero-config, any System 7.0 - 9.2.2 Mac): if no server is configured, no TCP/IP stack is installed, or the user selects `Use _LANDISC share only`, LanDisc Classic reads and writes `STATUS.TXT`, `LIBRARY.TXT`, `COMMAND.TXT`, and `RESULT.TXT` on the mounted `_LANDISC` AFP/SMB volume via the standard File Manager.

Settings (host, port, optional password, and Auto vs `_LANDISC`-only mode) are saved in `System Folder:Preferences:LanDisc Prefs`.

## Features

- Menu bar:
  - **Apple**: About
  - **File**: Server... (Cmd-K), Choose _LANDISC Share... (Cmd-O), Quit (Cmd-Q)
  - **Control**: Load (Cmd-L), Next Disc (Cmd-N), Eject (Cmd-E), Refresh (Cmd-R), Extensions Check...
  - **Apps**: App Launcher..., Detect Game Folder... (Cmd-D)
- Main window with **Slots** and **Library** lists, status bar showing the active transport (`HTTP (Open Transport)`, `HTTP (MacTCP)`, or `_LANDISC`), and **Load**, **Next Disc**, **Eject**, **Refresh**, **App Launcher...**, **Extensions...**, and **Server...** buttons.
- Double-click a library image, or press Return, to load it into the selected slot.
- **Next Disc** finds the next disc of a multi-disc set (names like `CD1`, `Disc 2`, `(Disk 3)`, `CD1of4`) and wraps from the last disc back to the first.
- **App Launcher** loads the selected disc (via `POST /api/v1/apps/launch` in HTTP mode or `LOAD` in share mode) and lets you pick a Classic Mac application to launch.
- **Detect Game Folder** (HTTP mode) scans a chosen Mac game folder and sends its contents to `POST /api/v1/apps/detect` to check if the game requires a disc and highlight the suggested image in the Library list.
- **Startup Classic Mac Extensions Check** scans `System Folder:Extensions:` for all 7 optical extensions. When any are missing, the dialog lists them and offers **Download Missing...** (HTTP mode) to pull them directly from `GET /clients/<filename>`.

Extensions checked:

| Extension | Why |
|---|---|
| Foreign File Access | Reads PC and other non-Mac discs |
| ISO 9660 File Access | Reads ISO 9660 CD-ROMs |
| High Sierra File Access | Reads older High Sierra CD-ROMs |
| Audio CD Access | Plays audio CD tracks |
| Apple CD/DVD Driver | Talks to the CD/DVD drive |
| UDF Volume Access | Reads UDF DVD images |
| Joliet Volume Access | Reads long Joliet names (2.1b5 recommended) |

## Use on System 7.0 - 9.2.2

1. Open **LanDisc Classic**.
2. For **HTTP mode** (Open Transport or MacTCP): choose **File -> Server...**, enter your LanDisc server host/IP and HTTP port (default `8080`), and click **Save & Test**.
3. For **`_LANDISC` share mode** (zero-config AppleTalk/AFP or SMB): mount `_LANDISC` via Chooser -> AppleShare and click **Refresh**.
4. Select a slot, select a library image, and click **Load**.
5. After a swap, refresh the disc's folder in the Finder (close and reopen it) so the new contents show.

## Build with Retro68

Install [Retro68](https://github.com/autc04/Retro68) with Apple Universal Interfaces (`OpenTransport.h`, `OpenTransportProviders.h`, `MacTCP.h`), then build each architecture with its toolchain file.

68k:

```sh
mkdir -p build-68k && cd build-68k
cmake .. -DCMAKE_TOOLCHAIN_FILE=/path/to/Retro68-build/toolchain/m68k-apple-macos/cmake/retro68.toolchain.cmake
cmake --build .
```

PowerPC:

```sh
mkdir -p build-ppc && cd build-ppc
cmake .. -DCMAKE_TOOLCHAIN_FILE=/path/to/Retro68-build/toolchain/powerpc-apple-macos/cmake/retroppc.toolchain.cmake
cmake --build .
```

Each build produces `LanDiscClassic.bin` (MacBinary), `LanDiscClassic.dsk`, and `LanDiscClassic.APPL`. Copy the MacBinary file to the Classic Mac and decode it with StuffIt Expander.

## Source layout

- `landisc.c` - Main Toolbox UI, menus, dialogs, `_LANDISC` share fallback, and startup Extensions Check.
- `landisc.r` - Rez resources (menus, main window, dialogs, alerts, `SIZE` resource).
- `net_transport.h` / `net_transport.c` - Runtime TCP/IP stack auto-detection and IPv4 parser.
- `net_ot.c` - Open Transport TCP backend (System 7.5.3 - Mac OS 9.2.2).
- `net_mactcp.c` - MacTCP `.IPP` driver backend (System 7.0 - 7.5.1).
- `http_client.h` / `http_client.c` - HTTP/1.0 client, file streaming downloader, Preferences I/O, and lightweight JSON helpers.
