# LanDisc's own SafeDisc compatibility shim (design, experimental)

Status: **experimental first milestone**. The code in
[`clients/safedisc-compat/`](../clients/safedisc-compat/) can watch and record
the requests a program sends to the SafeDisc driver. It cannot answer them
yet, so it does not make any game start. It is not connected to the tray
client or the default downloads.

## Why

SafeDisc games talk to Macrovision's `secdrv.sys` driver. Microsoft stopped
supporting that driver on Windows 10 and later because of security flaws
(CVE-2007-5587, CVE-2018-7249). Without it, SafeDisc games that people own
will not start. A small user-mode part that answers the game in place of the
driver avoids installing the insecure driver.

This is a compatibility tool only. The game's own disc check stays fully in
place. Nothing here patches, unpacks or decrypts game files, removes or fakes
a disc check, or adds a no-disc mode. Even with a working shim, a SafeDisc
game still needs its original disc, or a faithful image served as a real
CD/DVD drive.

LanDisc also ships SafeDiscShim separately. This component is written from
scratch under LanDisc's MIT license. See
[PROVENANCE.md](../clients/safedisc-compat/PROVENANCE.md) for every source used.

## The driver interface, as far as public writing describes it

| Item | What is documented | Source (see PROVENANCE.md) |
|---|---|---|
| Driver | `secdrv.sys`, service name `Secdrv`, `%SystemRoot%\system32\DRIVERS\secdrv.sys` | 7 |
| IOCTL | `0xCA002813`, METHOD_NEITHER | 3, 4, 5 |
| IOCTL decode | device type 0xCA00, FILE_ANY_ACCESS, function 0xA04, method 3 | 6 |
| Request TYPE | 32-bit field at input offset 0x4 | 5 (and 3: `InputBuffer[1]` must be a fixed value) |
| TYPE 0x96 | allocate a driver context; copies part of it to the user buffer at offset 0x10 | 5 |
| TYPE 0x97 | use a context found by tag; transforms the user input | 5 |
| TYPE 0x98 | free a context found by tag | 5 |
| Context storage | array of 0x64 entries, 0x30 bytes each | 5 |
| One reply path | first 4 DWORDs of input copied to output | 3 |

Not documented anywhere we used: the device path, the rest of the buffer
layout, the tag location, reply contents and status codes, the 0x97
transform, and whether other IOCTLs exist. Because of that, **this version
never builds a reply**. Guessing replies and presenting them as correct
would be worse than recording what real games ask for.

## How it gets loaded

Design goals: the user's consent, and as few system-wide changes as possible.

Current (observer) design:

1. The user runs `landisc-sdc-launch.exe <game.exe>`.
2. The launcher checks the game is a Windows program and matches the
   launcher's bitness.
3. It checks whether SafeDiscShim is installed (see coexistence below).
4. It shows what it will do and asks "Continue? [y/N]". `--yes` skips the
   question for scripts.
5. It starts the game suspended, loads `landisc-sdc-observer.dll` into it
   with `CreateRemoteThread` + `LoadLibraryW`, then resumes the game.
6. The DLL hooks the game's import table entries for `DeviceIoControl` and
   `NtDeviceIoControlFile`, calls the real function, and logs the request.
   It never changes the result.

No driver, service, registry write, AppInit_DLLs entry, Image File Execution
Options "Debugger" value, or file outside the component's own folder is
used. The effect lasts only for that one launch.

Later options to weigh, once replies are known:

- Keep the launcher. Simple, no system changes, but the user must start
  games through it.
- Per-game shortcut created by the tray client, with consent.
- Avoid loading a DLL into another process at all, for example by using a
  documented compatibility mechanism. Needs research.

## 32-bit and 64-bit Windows

- SafeDisc games are 32-bit programs. On 64-bit Windows they run under
  WOW64, so they need the **32-bit** observer DLL and launcher.
- A 64-bit build is provided for completeness and for 64-bit test programs.
- The launcher refuses to load its DLL into a program of the other bitness
  and says which build to use.
- Loading a DLL with `CreateRemoteThread` + `LoadLibraryW` needs the
  launcher and the target to have the same bitness, which the check above
  enforces.
- 32-bit and 64-bit builds were both run under Wine 10.0 on Linux. Neither
  has been run on real Windows yet.

## Uninstall

Delete the folder that holds `landisc-sdc-launch.exe`,
`landisc-sdc-observer.dll` and any `landisc-sdc-observe-*.log` files. Nothing
else is installed. Make sure no game started through the launcher is still
running.

## Antivirus and code signing

- Loading a DLL into another process and patching import tables are
  techniques that antivirus programs also see in malware. SafeDiscShim's
  README says antivirus programs may flag it by mistake for similar reasons.
  Expect the same here.
- The builds are not code-signed. Unsigned MinGW builds are more likely to
  be flagged. Signing with a CraZyP Industries code-signing certificate, and
  submitting false positives to vendors, should come before any release.
- The log files record request buffers. They stay in the component's folder
  and are never uploaded.

## Staying out of the way of SafeDiscShim

- Before starting, the launcher looks for an uninstall entry whose name
  contains "SafeDiscShim" (HKLM 32-bit and 64-bit views, and HKCU).
- If it finds one, it starts the game normally without the observer and says
  so. `--observe-anyway` loads the observer anyway, but it still only
  records.
- The DLL also checks for a loaded module whose name contains
  "safediscshim". If it finds one, it stops logging.
- Because the observer never changes a result, even if both were loaded the
  observer would not change what SafeDiscShim returns. It could still sit in
  the same import table chain, so the default is to stay out.
- `landisc-sdc-launch.exe --status` reports whether SafeDiscShim is installed.

## Limits of the observer

- Only import table calls are seen. A program that gets
  `DeviceIoControl` or `NtDeviceIoControlFile` through `GetProcAddress`, or
  calls it from a module loaded later through a delay-load, can be missed.
  Our test program's direct `NtDeviceIoControlFile` call was not logged for
  this reason.
- Modules loaded after start are scanned once, from a worker thread.
- The log records the device handle only indirectly; it does not yet record
  the device name. Adding that means also watching `CreateFile`/`NtCreateFile`.

## Test plan

Done in this milestone (Wine 10.0 on Linux, 32-bit and 64-bit):

1. Unit tests for request classification and the coexistence policy
   (`make test`): 37 checks, all passing.
2. Build with MinGW-w64 for i686 and x86_64 with `-Wall -Wextra -Werror`.
3. `sdc-probe.exe` alone: opening `\\.\SecDrv` fails with error 2 (not
   found), as expected without the driver.
4. Launcher with `--yes` starts `sdc-probe.exe` with the observer loaded.
   The log shows the four `DeviceIoControl` requests (TYPE 0x96, 0x97, 0x98
   and an undocumented 0x99), each failed with error 6, unchanged.
5. Answering "n" at the consent question starts nothing (exit 3).
6. 32-bit launcher with a 64-bit program refuses with a clear message.
7. With a test uninstall entry named "SafeDiscShim 0.9.0", `--status`
   reports it, and the launcher starts the program without the observer.
   `--observe-anyway` loads it again.

Still to do:

8. Run steps 3 to 7 on real Windows 10 and 11, 32-bit and 64-bit.
9. On an older Windows where `secdrv.sys` still loads (for example Windows 7
   before KB3086255, or XP), owned by Paul, run `sdc-probe.exe` and record
   real replies. Only the documented request types, no exploit inputs.
10. With a SafeDisc game Paul owns and its original disc, start the game
    through the launcher on Windows 10/11 and on the older Windows, and
    compare the logs: which IOCTLs, TYPES, buffer sizes and device names the
    game uses.
11. Install SafeDiscShim on a test PC and confirm the launcher stays out of
    the way.
12. Scan the signed and unsigned builds with common antivirus products.

## What is verified, assumed, and needs a real game

**Verified**

- The code builds for 32-bit and 64-bit with MinGW-w64, and unit tests pass.
- Under Wine, the launcher loads the observer after consent, the observer
  logs `DeviceIoControl` requests with IOCTL `0xCA002813` and classifies
  TYPE 0x96, 0x97, 0x98 and unknown types, and results are unchanged.
- Consent refusal, bitness mismatch and SafeDiscShim detection behave as
  designed under Wine.

**Assumed**

- The device path is `\\.\SecDrv`.
- TYPE is a 32-bit little-endian field at offset 0x4.
- SafeDisc games send their driver requests through `DeviceIoControl` or
  `NtDeviceIoControlFile` imports in the main program or a loaded module.
- The SafeDiscShim installer writes an uninstall entry with its name.

**Needs a real SafeDisc game Paul owns**

- Whether games use the documented IOCTL and TYPES only.
- The real request and reply contents.
- Whether the game's requests can be seen with import table hooks.
- Later, whether replies built from those observations let the game reach
  its own disc check, which must still require the original disc.
