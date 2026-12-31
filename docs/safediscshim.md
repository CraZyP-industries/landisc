# Optional SafeDiscShim for Windows 10 and 11

[SafeDiscShim](https://github.com/RibShark/SafeDiscShim) by RibShark is a separate compatibility tool. It takes the place of the old SafeDisc driver, secdrv.sys, which Windows 10 and 11 no longer load. It does not install a kernel driver.

The game still checks for its original disc. SafeDiscShim does not remove that check. **Plain ISO images served by LanDisc do not pass the SafeDisc disc check yet.**

LanDisc uses **v0.9.0**, a pre-release. **LanDisc has not tested SafeDiscShim with a real game.** Antivirus programs may flag it because of the way it loads into games.

On the Windows 11 test machine, the installer was downloaded from the server's `/clients/` page. Its SHA-256 matched the pinned value above, and SafeDiscShim 0.9.0 installed. Windows listed it under installed apps, and `drvmgt.dll` was present in the 32-bit system folder. The Tiberian Sun setup program then stopped at its serial number prompt, so the game was not installed and was not run. Whether a SafeDisc game starts with the shim on Windows 11 is still untested.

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
