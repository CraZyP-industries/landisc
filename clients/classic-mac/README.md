# LanDisc Classic (Classic Mac OS controller)

Native Toolbox controller for **System 7.5.5 through Mac OS 9.2.2** on 68k and PowerPC Macs.

It talks to the mounted `_LANDISC` control share (`STATUS.TXT`, `LIBRARY.TXT`, `COMMAND.TXT`, `RESULT.TXT`) with the standard File Manager (`PBHGetVInfo`, `PBGetCatInfo`, `FSOpen`, `FSRead`, `FSWrite`). It does **not** need Open Transport or MacTCP.

## Features

- Menu bar: **Apple** (About), **File** (Choose _LANDISC Share, Quit), **Control** (Load, Next Disc, Eject, Refresh, Extensions Check), **Apps** (App Launcher).
- Main window with a **Slots** list and a **Library** list, plus **Load**, **Next Disc**, **Eject**, **Refresh**, **App Launcher...**, **Extensions Check...** and **Choose Share...** buttons.
- Double-click a library image, or press Return, to load it into the selected slot.
- **Next Disc** finds the next disc of a multi-disc set (names like `CD1`, `Disc 2`, `(Disk 3)`, `CD1of4`) and wraps from the last disc back to the first.
- **App Launcher** loads the selected library image into the selected slot, then lets you pick an application to launch. **Load Only** mounts the disc without launching.
- **Choose Share** lists mounted volumes that contain `STATUS.TXT` and `COMMAND.TXT`. At startup LanDisc Classic picks a volume named `_LANDISC` if there is one.
- **Startup Classic Mac Extensions Check** scans `System Folder:Extensions:` with `FindFolder(kOnSystemDisk, kExtensionFolderType, ...)` and `PBGetCatInfo`. If any optical extension is missing, a dialog lists each one as present or missing and explains how to install it from `<server>/clients/`. You can open the same dialog any time from the Control menu.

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

If you only open LanDisc slot shares in the Finder, the server has already unpacked each disc, so these extensions only matter when the Mac reads a real or virtual CD/DVD.

## Use on System 7.5.5 - 9.2.2

1. Mount the `_LANDISC` share:
   - **Mac OS 8.1 - 9.2.2:** Chooser, AppleShare, Server IP Address, then pick `_LANDISC`.
   - **System 7.5 - 7.6:** AFP over AppleTalk, or AFP over TCP with AppleShare Client 3.7 or later. An SMB client such as DAVE also works.
2. Open **LanDisc Classic**.
3. Select a slot, select a library image, and click **Load**.
4. After a swap, refresh the disc's folder in the Finder (close and reopen it) so the new contents show.

The share must be writable, because commands are written to `COMMAND.TXT`.

## Build with Retro68

Install [Retro68](https://github.com/autc04/Retro68), then build each architecture with its toolchain file.

68k:

```sh
mkdir -p build-68k && cd build-68k
cmake .. -DCMAKE_TOOLCHAIN_FILE=/path/to/Retro68-build/toolchain/m68k-apple-macos/cmake/retro68.toolchain.cmake
cmake --build .
```

PowerPC:

```sh
mkdir -p build-ppc && cd build-ppc
cmake .. -DCMAKE_TOOLCHAIN_FILE=/path/to/Retro68-build/toolchain/powerpc-apple-macos/cmake/retro68.toolchain.cmake
cmake --build .
```

Each build produces `LanDiscClassic.bin` (MacBinary) and `LanDiscClassic.dsk` / `.ad` style outputs, depending on the Retro68 version. Copy the MacBinary file to the Classic Mac and decode it with StuffIt Expander.

MPW or CodeWarrior: add `landisc.c` to a 68k or PPC application project, compile `landisc.r` with Rez, and link with the InterfaceLib / MacOS libraries.

## Verification status

Retro68 is not installed on the build box, so this source has **not** been cross-compiled to a 68k or PowerPC application yet. `landisc.c` was syntax-checked with `gcc -fsyntax-only -Wall -Wextra` against stub Toolbox headers that declare the Toolbox calls it uses. The `.r` resource file has not been compiled with Rez.
