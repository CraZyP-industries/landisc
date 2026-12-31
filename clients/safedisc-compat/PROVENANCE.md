# Provenance log: LanDisc SafeDisc compatibility shim

This log lists every source used to design and write
`clients/safedisc-compat/`, and what came from each one. It exists so the
work can be checked for independent authorship.

## Rule followed

No source code of SafeDiscShim, SafeDiscLoader, SafeDiscLoader2, Wine's
secdrv replacement, or any other secdrv replacement was opened or read.
SafeDiscShim was not disassembled. Search engines sometimes returned links
straight to those source files (for example a raw
`secdrv_ioctl.cpp`) and to DeepWiki pages generated from SafeDiscLoader2.
Those links were not opened. Only SafeDiscShim's README was read.

No exploit or proof-of-concept code was opened. Only written descriptions
were read.

No Microsoft or Macrovision binaries were downloaded, inspected or added.

## Sources used

| # | Source | What came from it |
|---|---|---|
| 1 | SafeDiscShim README, https://github.com/RibShark/SafeDiscShim/blob/main/README.md | SafeDiscShim is a compatibility tool that loads alongside SafeDisc games and answers the requests that would have gone to secdrv.sys, with no driver. Games still need their original disc. Antivirus programs may flag it by mistake. Beta builds write logs next to the executable. Used for the coexistence and antivirus sections only. |
| 2 | TechSpot, "A solution for SafeDisc-protected classic PC games: introducing SafeDiscShim" (Feb 7, 2024), https://www.techspot.com/news/101790-innovative-solution-safedisc-protected-classic-pc-games-introducing.html | secdrv.sys is not supported on Windows 10 and later. SafeDisc checks discs through the driver. Some older SafeDisc v1 games may need `drvmgt.dll` removed; noted as a compatibility caveat, not something LanDisc does. |
| 3 | Bugtraq, "[CORRECTED] Microsoft Windows XP SP2/2003 - Macrovision SecDrv.sys privilege escalation (0day)", Oct 18, 2007, https://seclists.org/bugtraq/2007/Oct/282 | The driver handles IOCTL `0xCA002813`, which is METHOD_NEITHER. The driver copies the first 4 DWORDs of the input buffer to the output buffer in one path, and `InputBuffer[1]` must hold a fixed value to reach that path. |
| 4 | CVE-2007-5587 summary, https://cvefeed.io/vuln/detail/CVE-2007-5587 | Confirms the METHOD_NEITHER flaw in secdrv.sys before 4.3.86.0, and that the driver shipped with Windows XP and Server 2003. |
| 5 | NotSecDrv README (written research notes for CVE-2018-7249), https://github.com/alonhr/NotSecDrv/blob/master/README.md | Offset 0x4 of the input buffer holds a "TYPE". The handler accepts TYPE 0x96 (allocate a context, copy part of it to the user buffer at offset 0x10), 0x97 (use a context found by a tag, transform the input), and 0x98 (free a context by tag). Contexts are kept in an array of 0x64 entries, each 0x30 bytes. The author says the notes come from reverse engineering and might be inaccurate. Only the README was read, not the PoC code. |
| 6 | Microsoft Learn, "Decoding I/O Control Codes" (search result only), https://learn.microsoft.com/en-us/windows-hardware/drivers/kernel/defining-i-o-control-codes | The CTL_CODE bit layout used to decode `0xCA002813`: device type 0xCA00, FILE_ANY_ACCESS, function 0xA04, METHOD_NEITHER. |
| 7 | Revert Service, "Secdrv Service Defaults in Windows XP", https://revertservice.com/xp/secdrv/ | The service name is `Secdrv`, a kernel driver at `%SystemRoot%\system32\DRIVERS\secdrv.sys`, start type manual. |
| 8 | file.net, "Is secdrv.sys safe?", https://www.file.net/process/secdrv.sys.html | Background: secdrv.sys is the Macrovision SafeDisc driver, and Microsoft excluded it in September 2015. |
| 9 | Microsoft Windows API documentation (general knowledge of documented APIs) | `DeviceIoControl`, `NtDeviceIoControlFile`, `CreateRemoteThread` + `LoadLibraryW` loading, import tables, registry uninstall keys. |

## Own observations

| # | Source | What came from it |
|---|---|---|
| 10 | Black-box runs of our own test programs (`tools/sdc_blackbox.c`, `sdc_observe2.c`, `sdc_observe3.c`, `sdc_probe.c`) against the secdrv.sys that ships with Windows XP SP3, on a test VM, Dec 30, 2026 | Device name `\\.\SecDrv` -> `\Device\Secdrv`. 64-byte buffers. Success and error 31 behaviour. The 0x96 reply block. The 0x97 change controlled by the DWORD at offset 12. Input buffer also receives the reply. Details in `docs/safedisc-compat.md`. User mode only; no disassembly. |
| 11 | Observer 0.0.2 recording the unmodified Tiberian Sun (SafeDisc 1.11) on Windows XP SP3, twice with the disc inserted and once ejected, Dec 30, 2026 | The game used IOCTL `0xEF002407`; no `0xCA002813` request was recorded. Buffer sizes, sequence and the first 64 bytes are in `docs/safedisc-compat.md`. Only runtime logs; no disassembly. |

| 12 | Full-buffer capture runs of our own test program `captest.exe` (kept outside the repo) under Wine 10.0 on Linux, and the Tiberian Sun runs on the Windows 11 test VM, Dec 31, 2026 | Checked that full capture is off by default, writes complete 1,300-byte and 1,552-byte buffers when turned on, and does not change results. Game results are in `docs/safedisc-compat.md`. Only runtime logs and Windows error reports; no disassembly. |
| 13 | SafeDiscShim 0.9.0 runtime log files written next to the game executables (`game.exe_SafeDiscShim.log`, `game.ICD_SafeDiscShim.log`, `clokspl.exe_SafeDiscShim.log`) during the Windows 11 runs, Dec 31, 2026 | Used only to compare request counts and outcomes with and without the observer. Runtime output only; SafeDiscShim's source and binaries were not read or disassembled. |

## Not used, on purpose

- A 2022 technical paper on reverse engineering SafeDisc 1.06-1.11 (linked from GBAtemp) was downloaded to see whether it describes the driver interface. Its stated goal is removing the protection and dumping decrypted code, so it was not used as a source for anything here.

## What no source gave us

- The user-mode device path a game opens. The test program tries `\\.\SecDrv`, built from the service name in source 7. That is an assumption.
- The full layout of the input buffer: field offsets other than TYPE at 0x4, sizes, and any magic or check values.
- Where the "tag" sits in the buffer.
- The reply format for each TYPE, including status codes and output contents.
- The transform used by TYPE 0x97.
- Whether games send other IOCTL codes to secdrv.
- Whether games call `DeviceIoControl`, `NtDeviceIoControlFile`, or both, and from which module.
- Differences between SafeDisc versions 1 to 4.

The later Tiberian Sun observations, row 11, answer several of these earlier
unknowns for that one game. See `docs/safedisc-compat.md`.
