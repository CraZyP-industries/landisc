# LanDisc SafeDisc compatibility shim (EXPERIMENTAL)

First milestone of LanDisc's own MIT-licensed compatibility component for
SafeDisc games on Windows 10 and 11, where `secdrv.sys` no longer loads.

**This version only observes.** It records the requests a program sends to
the SafeDisc driver, including device opens and calls resolved through
`GetProcAddress`. It does not answer them, so it does not make a game
start. It never changes a game, its files, or its disc check.

It is not connected to the tray client or the default downloads.

On Windows XP SP3, the unmodified Tiberian Sun (SafeDisc 1.11) used IOCTL
`0xEF002407`, with 1,300-byte input and 1,552-byte output buffers. No
`0xCA002813` request (types 0x96, 0x97 and 0x98) was recorded from that game.
The observer did not change the game's outcome in the tests. See
[the game observations](../../docs/safedisc-compat.md#tiberian-sun-on-windows-xp-sp3).
Observer logs can grow to several megabytes because every recorded open and
close of the driver is written too.

Version 0.0.3 can optionally save the **complete** input and output buffers
of each recorded secdrv request (`--capture-full`). It is off by default, and
the files go to a private local folder. See
[full-buffer capture](../../docs/safedisc-compat.md#full-buffer-capture).

Design: [docs/safedisc-compat.md](../../docs/safedisc-compat.md)
Sources: [PROVENANCE.md](PROVENANCE.md)

## Files

| File | Purpose |
|---|---|
| `src/sdc_protocol.c` | Classifies a request: IOCTL `0xCA002813`, TYPE 0x96, 0x97, 0x98 |
| `src/sdc_policy.c` | Decides observe or passive (SafeDiscShim present) |
| `src/sdc_capture.c` | Optional full-buffer capture: on/off switch, hex encoding, folder check |
| `src/sdc_observer.c` | DLL loaded into the game; logs requests, never changes results |
| `src/sdc_launch.c` | Launcher that asks for consent, then starts one game with the DLL |
| `tools/sdc_probe.c` | Our own test program that sends the same kind of requests |
| `tests/test_sdc.c` | Unit tests for the portable code |
| `tools/sdc_blackbox.c`, `sdc_observe2.c`, `sdc_observe3.c` | Black-box observation tools for a test VM whose Windows has secdrv.sys |

## Build

```bash
make test    # unit tests on Linux
make win32   # 32-bit (SafeDisc games are 32-bit)
make win64   # 64-bit
make obs-tools  # 32-bit observation tools and Windows unit test
make all
```

Needs `i686-w64-mingw32-gcc` and `x86_64-w64-mingw32-gcc`.

## Use (testing only)

```bat
landisc-sdc-launch.exe --status
landisc-sdc-launch.exe sdc-probe.exe
landisc-sdc-launch.exe --yes sdc-probe.exe
landisc-sdc-launch.exe --yes --observe-anyway --capture-full C:\caps game.exe
```

`--observe-anyway` is the explicit observe-only override: it loads the
observer even when SafeDiscShim is installed, for example to record what a
game sends and what SafeDiscShim answers on Windows 10 or 11. It only
records and never changes a result.

`--capture-full [dir]` also writes the full buffers to `dir`, or to
`landisc-sdc-private-captures` next to the launcher. Keep those files
private; never commit them.

`--follow-children` also loads the observer into programs started by the
launched program, for example `game.exe` and `game.ICD` started by Tiberian
Sun's `SUN.EXE`. Off by default. It only loads the observer.

When SafeDiscShim is loaded in the same process, the observer calls
SafeDiscShim's hook instead of the system function whenever it finds that
hook in an import slot or a `GetProcAddress` result, so SafeDiscShim still
answers the game.

The log is written next to the DLL as `landisc-sdc-observe-<pid>.log`.

## Remove

Delete this folder and its log files. Nothing else is installed.
