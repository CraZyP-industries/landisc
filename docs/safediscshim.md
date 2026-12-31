# Optional SafeDiscShim for Windows 10 and 11

[SafeDiscShim](https://github.com/RibShark/SafeDiscShim) by RibShark is a separate compatibility tool. It takes the place of the old SafeDisc driver, secdrv.sys, which Windows 10 and 11 no longer load. It does not install a kernel driver.

The game still checks for its original disc. SafeDiscShim does not remove that check. **Plain ISO images served by LanDisc do not pass the SafeDisc disc check yet.**

LanDisc uses **v0.9.0**, a pre-release. **A test with Tiberian Sun on Windows 11 reached the title screen once, but the game also crashed; see [Windows 11 game test](#windows-11-game-test).** **On Windows 10 the same game reached the title screen with the disc present, including after a reload, and did not crash; see [Windows 10 game test](#windows-10-game-test).** Antivirus programs may flag it because of the way it loads into games. Later tests reached the main menu and gameplay on both Windows 10 and Windows 11 with the cnc-ddraw display shim; see [Title screen and gameplay](#title-screen-and-gameplay).

On the Windows 11 test machine, the installer was downloaded from the server's `/clients/` page. Its SHA-256 matched the pinned value above, and SafeDiscShim 0.9.0 installed. Windows listed it under installed apps, and `drvmgt.dll` was present in the 32-bit system folder. The Tiberian Sun game test is below.

## Windows 11 game test

The unmodified Command & Conquer: Tiberian Sun 1.0 GDI disc was served by LanDisc 0.5.0 as a raw BIN/CUE image over iSCSI to a Windows 11 Enterprise Evaluation VM (26H2, build 26300), with SafeDiscShim 0.9.0 installed. The game installed with the default options from that disc alone.

| Run | Result |
|---|---|
| Disc inserted | The intro played and the game reached the title screen. When the test tried to advance from the title screen, the game closed. Windows recorded an access violation (0xc0000005) in `game.ICD`, with `drvmgt.dll` as the faulting module, at offset 0x00067c3e. |
| Disc ejected through the API | The game refused to start with "Cannot locate the CD-ROM" and "Please insert the correct CD-ROM, select OK and restart application". |
| Disc reloaded through the API | The drive showed the disc again, but the game crashed at startup before reaching the title screen. One retry crashed the same way. Both recorded the same access violation in `drvmgt.dll` at the same offset. |

Other game processes also recorded the same crash: the splash process `clokspl.exe` during the ejected and reloaded launches, and `game.exe` after the ejected-disc dialog was dismissed. No dialog from SafeDiscShim appeared during these runs.

SafeDiscShim wrote `*_SafeDiscShim.log` files in the game's installation folder. They show SafeDiscShim 0.9.0 hooking device I/O and file calls, opening SecDrv, detecting SafeDisc ioctl version 1.03.000, and loading into the game. The shim logs contained only trace and information messages, with no warnings or errors. The crashes were recorded in the Windows Application event log.

During these game runs, the LanDisc server log recorded only the slot eject and reload and the previously seen unsupported SCSI opcode 0xac. It recorded no sector read errors; this logging level may not record every medium error returned to the client. No fixes were attempted, and gameplay was not tested. The disc check still refused to start the game without the disc, but this combination is not reliable enough to start and play the game consistently.

## Troubleshooting: crash in `drvmgt.dll` on Windows 11

On Windows 11 (build 26300), Tiberian Sun 1.0 with SafeDiscShim 0.9.0 may crash with an access violation (0xc0000005) in SafeDiscShim's `drvmgt.dll` at offset 0x00067c3e. This matches [SafeDiscShim issue #60](https://github.com/RibShark/SafeDiscShim/issues/60).

In a later test on the same Windows 11 VM, turning off Smart App Control, which had been in evaluation mode, and restarting Windows prevented this crash. With the disc inserted, the game reached the intro and title screen and stayed open without crashing. With the disc ejected, it asked for the disc and exited normally after the message was dismissed. Enabling DirectPlay alone did not help, and enabling it together with turning Smart App Control off made no further difference. Those tests did not get past the title screen. A later test did; see [Title screen and gameplay](#title-screen-and-gameplay).

Smart App Control protects Windows against untrusted apps. Turning it off reduces that protection; prefer testing this on a VM with a snapshot, and read [Microsoft's Smart App Control information](https://support.microsoft.com/en-us/windows/smart-app-control-frequently-asked-questions-285ea03d-fa88-4d56-882e-6698afdb7003) before changing the setting under **Windows Security > App & browser control > Smart App Control settings**.

## Windows 10 game test

The unmodified Command & Conquer: Tiberian Sun 1.0 GDI disc was served by LanDisc 0.5.0 as a raw BIN/CUE image over iSCSI to a Windows 10 Enterprise Evaluation VM (22H2, build 19045), with SafeDiscShim 0.9.0 installed. The installer came from the server's `/clients/` page, and its SHA-256 matched the pinned value. The game installed with the default options from that disc.

The game was started from its shortcut target, `SUN.EXE`, without elevation. An earlier start through an elevated PowerShell session crashed immediately: `game.exe` recorded an access violation (0xc0000005) in `game.exe` itself, at offset 0x00006b37. That crash was not seen on the unelevated starts.

| Run | Result |
|---|---|
| Disc inserted | The intro played and the game reached the title screen. It stayed there. Clicks on the GDI and Nod logos, and Enter, Space and Esc, did not advance past the title screen. The game did not crash. |
| Disc ejected through the API | The test slot was ejected. The same disc was still visible on another slot that this test did not eject, and the game reached the title screen again. After that other drive was disconnected from this Windows session only, with no Tiberian Sun disc visible, the game refused to start with "Cannot locate the CD-ROM" and "Please insert the correct CD-ROM, select OK and restart application". |
| Disc reloaded through the API | The drive showed the disc again, and the game reached the title screen. It did not crash at startup. |

No dialog from SafeDiscShim appeared. The shim log for `clokspl.exe` shows SafeDiscShim 0.9.0 hooking device I/O and file calls. The `game.exe` and `game.ICD` shim logs from the last launch were empty. Those runs did not test gameplay past the title screen. A later test did; see [Title screen and gameplay](#title-screen-and-gameplay). Unlike the Windows 11 runs, these Windows 10 runs did not record the `drvmgt.dll` crash.


## Title screen and gameplay

A later test used the same unmodified Tiberian Sun 1.0 install and the same GDI disc served by LanDisc. The official 2.03 patch was not applied, and no crack or no-CD patch was used.

The title screen was not ignoring input. The main menu was already open underneath the radar title image, but that image stayed painted over the menu. The menu buttons existed as normal Windows controls: New Campaign, Load Mission, Multiplayer Game, Intro / Sneak Peek, Options and Exit Game. Sending a click to New Campaign opened the campaign selection dialog even while the screen still showed the title image. From there the GDI campaign started, the briefings played, and the mission rendered normally. The in-game options menu also rendered.

The visible menu needs a DirectDraw compatibility shim. [cnc-ddraw](https://github.com/FunkyFr3sh/cnc-ddraw) 7.1.0.0, placed as `ddraw.dll` in the game folder, made the main menu visible and clickable with the mouse. This is a display compatibility shim, not a copy-protection bypass. An older shim, CnCNet ts-ddraw 1.1.4.15, crashed `game.ICD` in `msvcrt.dll` with an access violation (0xc0000005).

Other attempts did not fix the hidden menu:

- Esc, Enter, Space, a mouse click, and waiting did not reveal the menu.
- Starting `SUN.EXE` (the game's launcher) and starting `game.exe` both reached the same title screen. Both were started without elevation.
- Windows XP SP3 compatibility mode caused a UAC prompt for `SUN.EXE`. The prompt was not accepted.
- 16-bit colour with 640x480 failed with "Error - Unable to set the video mode."
- VMware Tools was not installed. It was not needed once cnc-ddraw was in place.

On Windows 11, Smart App Control was turned off first, because that is what stopped the earlier `drvmgt.dll` crash. With cnc-ddraw, a mouse click on New Campaign opened the visible campaign list, and the GDI campaign reached mission gameplay. Multiplayer Game opened the multiplayer choices, and Skirmish opened the skirmish setup screen (GDI, Grand Canyon). Starting that skirmish reached gameplay. The disc stayed mounted as TS1 and its files could be read during play. Earlier launches without the disc had already refused to start with "Cannot locate the CD-ROM".

On Windows 10, the same cnc-ddraw files and an unelevated `SUN.EXE` launch made the main menu visible. New Campaign opened the visible campaign list, and the GDI campaign reached mission gameplay. The Tiberian Sun disc stayed mounted and readable during play. Windows 10 does not have Smart App Control.

## Downloads

The LanDisc server has a downloads page at /clients/. It offers the unchanged installer together with its source code, dependency sources, full license and author credit. Windows computers on the LAN download these files from their LanDisc server.

The Docker build downloads the pinned files and checks every SHA-256 hash:

| File | URL | SHA-256 |
| --- | --- | --- |
| SafeDiscShim 0.9.0 installer | https://github.com/RibShark/SafeDiscShim/releases/download/v0.9.0/SafeDiscShim_Setup_0.9.0.exe | b4c355ec63047a09c20c286c083fcad1031d47a2c17eac0de12b96d377ec369f |
| Corresponding source | https://github.com/RibShark/SafeDiscShim/archive/refs/tags/v0.9.0.tar.gz | bb21022d9080a6bac81e7a31b1dda60c7c01403df9ea2af9e752f2f72c4aa220 |

The installer and archives are not stored in LanDisc's Git repository. The image keeps them in /usr/share/landisc/safediscshim.

If a download is unavailable or its hash doesn't match, the Docker build stops with an error explaining what failed. Retry later, or build without the optional tool:

~~~bash
docker build --build-arg INCLUDE_SAFEDISCSHIM=false .
~~~

For a standalone server, fetch the same bundle into the server's data directory:

~~~bash
landiscd fetch-safediscshim --config landisc.yaml
~~~

This saves the files in <data_dir>/safediscshim. To use another directory, pass --dir and set LANDISC_SAFEDISCSHIM_DIR to that directory when running the server. A standalone server without these files still runs, and /clients/ reports that SafeDiscShim is unavailable. The server refuses to serve the installer if any file in the bundle is missing or has changed.

## Tray client

On Windows 10 and 11, LanDiscTray reads the operating system version with RtlGetVersion. At startup it looks for the same SafeDisc file names that the server detects: SECDRV.SYS, CLCD16.DLL, CLCD32.DLL, 00000001.TMP and DRVMGT.DLL. It checks CD drives, running programs and installed program folders, with a limit on scanning time. While it runs, it also checks newly started programs and, every 30 seconds, mounted discs.

If it finds such a game and SafeDiscShim isn't already installed, it explains the tool and asks whether to continue. The default answer is No. Only after Yes does it download the installer. It checks the downloaded data and the saved file against the pinned SHA-256, then opens the normal SafeDiscShim installer, where Windows asks for administrator permission. The tray client downloads over the same plain HTTP connection it uses for the rest of LanDisc; this download doesn't support HTTPS server addresses.

Choosing No stops automatic prompts. To check again, use **Check for SafeDisc Games...** in the tray menu. This menu item is hidden when SafeDiscShim is installed or the Windows version is older. To reset the saved choice, set Declined=0 under [SafeDisc] in landisc.ini while LanDiscTray is closed.

To uninstall SafeDiscShim, use Windows' installed apps settings.

## License

SafeDiscShim is licensed under GPL-3.0-or-later with an additional permission. See [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md). If you redistribute the LanDisc image or these files, keep the source archives, license and notice with the installer.
