# LanDisc SafeDisc compatibility shim (EXPERIMENTAL)

First milestone of LanDisc's own MIT-licensed compatibility component for
SafeDisc games on Windows 10 and 11, where `secdrv.sys` no longer loads.

**This version only observes.** It records the requests a program sends to
the SafeDisc driver, including device opens and calls resolved through
`GetProcAddress`. It does not answer them, so it does not make a game
start. It never changes a game, its files, or its disc check.

It is not connected to the tray client or the default downloads.

Design: [docs/safedisc-compat.md](../../docs/safedisc-compat.md)
Sources: [PROVENANCE.md](PROVENANCE.md)

## Files

| File | Purpose |
|---|---|
| `src/sdc_protocol.c` | Classifies a request: IOCTL `0xCA002813`, TYPE 0x96, 0x97, 0x98 |
| `src/sdc_policy.c` | Decides observe or passive (SafeDiscShim present) |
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
```

The log is written next to the DLL as `landisc-sdc-observe-<pid>.log`.

## Remove

Delete this folder and its log files. Nothing else is installed.
