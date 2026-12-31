# LanDisc's own SafeDisc compatibility shim (design, experimental)

Status: **experimental**. The code in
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

## Observed on Windows XP SP3 with its own secdrv.sys

These results come from black-box observation only: our own user-mode test
programs sent ordinary requests to the driver that ships with XP SP3, on a
test VM, and recorded what came back. No driver or game code was
disassembled. The observation programs are
`clients/safedisc-compat/tools/sdc_blackbox.c`, `sdc_observe2.c` and
`sdc_observe3.c`.

### Verified on that VM

- `secdrv.sys` is present in `C:\WINDOWS\system32\drivers`. The `Secdrv`
  service is a demand-start kernel driver. It was stopped after boot and
  started with `StartService`.
- While the driver is stopped, opening `\\.\SecDrv` fails with error 2
  (file not found). After it starts, the open succeeds.
- `QueryDosDevice("SecDrv")` returns `\Device\Secdrv`. `\\.\SecDrv`,
  `\\.\SECDRV`, `\\.\secdrv` and `\\.\Global\SecDrv` all open.
- Successful requests return TRUE from `DeviceIoControl`, with 64 bytes
  returned. Failed requests return FALSE with error 31
  (`ERROR_GEN_FAILURE`), and the output buffer is left unchanged.
- Both the input and output buffers must be 64 bytes. For 0x96, input
  lengths of 8, 16 and 32, and output lengths of 16, 32 and 256, all failed
  with error 31.
- The driver writes its reply into the input buffer as well as the output
  buffer. After a successful call the two are identical.
- `NtDeviceIoControlFile` with IOCTL `0xCA002813` and type 0x96 succeeds
  with status 0 and information 64.
- **0x96**: succeeds and writes 24 bytes at offset 0x10:
  `01 00 f6 bb 42 8b 96 63 f2 43 56 2b c2 1b 36 13 b2 13 xx xx 10 00 00 00`.
  The first 16 bytes and the last 4 bytes were the same on every call. The
  two bytes `xx xx` (offsets 0x22-0x23) changed between calls, for example
  `00 00`, `3f 00`, `45 00`, `6c 00`, `70 00`. Bytes 0x00-0x0F are returned
  as sent.
- **0x96 input checks**: setting the DWORD at offset 12 to `0xFFFFFFFF`
  failed with error 31. Other values tried at offsets 0, 8 and 12
  succeeded.
- **0x97** with the DWORD at offset 12 equal to 0: succeeds and returns the
  buffer unchanged. This held with a zero context, with the context from
  0x96, with single bits flipped anywhere in the 0x10-0x27 area, after
  0x98, from another handle, and from another process. Data bytes from
  offset 0x28 on were returned unchanged.
- **0x97** with the DWORD at offset 12 set to 1, 16, 24 or 40: succeeds,
  and that many bytes starting at offset 0x10 are changed. The number of
  changed bytes matched the value at offset 12. Bytes outside that range
  were unchanged.
- The change made by 0x97 is not a fixed XOR stream: XORing input with
  output gave a different byte sequence for each length.
- **0x97** with the DWORD at offset 0 set to 16, 24, 40 or 64 failed with
  error 31. With 0 or 1 it succeeded.
- **0x98**: succeeds and returns the buffer unchanged, including with a
  zero context and when repeated.
- Types 0x95 and 0x99 fail with error 31.
- The observer did not change any of these results: the probe printed the
  same outcomes with and without it.

### Assumed or not yet known

- What the two changing bytes at offsets 0x22-0x23 mean. They may be a
  tag, a counter, or leftover data. Not determined.
- The rule behind the 0x97 change. The public research notes call it "some
  sort of a modified xor encryption routine", but our observations do not
  show the rule, and we have not tried to work it out from more samples.
- What a real SafeDisc game sends: which types, which values at offsets 0,
  8 and 12, and which lengths. Our requests were our own.
- Whether a game checks the 0x96 block, the 0x97 result, or both.
- Whether later Windows versions or other secdrv versions behave the same.

### Why there was no responder before the game test

The replies are only partly clear. The 0x96 reply block and the success
and failure rules are recorded above, but the 0x97 transform is not
understood, and we do not yet know what a real game sends or checks. A
responder built now would have to guess the 0x97 result. So no responder
was included. The game test results are in the next section.

## Tiberian Sun on Windows XP SP3

The unmodified Tiberian Sun (SafeDisc 1.11) was started through observer
0.0.2 on Windows XP SP3. Windows used Microsoft's iSCSI initiator and
LanDisc's CD-ROM drive with the protected-disc changes from PR #31. The
observer passed requests to the original Windows XP `secdrv.sys`. No game
files were changed.

| Run | Disc | Driver requests recorded | Result |
|---|---|---|---|
| Baseline, no observer | Inserted | Not recorded | Title screen |
| Observed 1 | Inserted | 2,195 | Title screen |
| Observed 2 | Inserted | 2,195 | Title screen |
| Observed 3 | Ejected | 2,186 | "Cannot locate the CD-ROM"; asked for the correct CD-ROM |

Both observed runs with the disc inserted showed the same title screen as the
baseline, including the same black rectangle in the centre. With the disc
ejected, the game refused, as it had in the earlier test without the observer.
This applies to this game and these launches. Gameplay was not tested. An
initial observed launch with the disc inserted also reached the title screen,
but its log was lost during transfer; the two inserted runs in the table are
the ones whose logs were kept.

### Requests and sequence

- In every recorded run the game first opened the `SECDRV.SYS` file in its
  own folder, then opened the device `\\.\Secdrv` with `CreateFileA`. The nested
  native calls showed `\??\Secdrv`.
- All recorded driver requests used **`0xEF002407`**: device type 0xEF00,
  FILE_ANY_ACCESS, function 0x901, METHOD_NEITHER.
- No request used **`0xCA002813`**, so none of the earlier **0x96, 0x97 or
  0x98** requests was recorded. A compatible replacement for this game needs
  to handle `0xEF002407`.
- Every request had a 1,300-byte input buffer and a 1,552-byte output buffer.
  Every request succeeded and returned 1,552 bytes, including with the disc
  ejected. The first 64 bytes of the input buffer were unchanged after each
  call.
- The game often opened and closed the device without sending a driver
  request. Counts below use the native calls because the observer records both
  `DeviceIoControl` and the nested `NtDeviceIoControlFile` call, and the first
  request occurred before the outer call was hooked.

| Sequence | Disc inserted, run 1 | Disc inserted, run 2 | Disc ejected |
|---|---:|---:|---:|
| Initial request, input word at 0x0C = 0x3E | 1 | 1 | 1 |
| Repeated requests, input word at 0x0C = 0x3C | 2,176 | 2,176 | 2,176 |
| Further requests near CD-ROM access, input word at 0x0C = 0x3D | 18 | 18 | 9 |
| Native opens of the Secdrv device | 4,390 | 4,390 | 4,372 |

The first three 0x3D requests came just before CD-ROM access in all runs. The
rest were interleaved with it. The other recorded IOCTLs were not on the
driver's tracked handles and included SCSI pass-through (`0x0004D014`).

After starting, the game continued in a separate process, `GAME.ICD`. The
observer only follows the process started by the launcher, so it would not
record calls made only by that separate process.

### Recorded buffer layout

Observer 0.0.2 records only the first 64 bytes of each buffer. It labelled
`0xEF002407` as `not-secdrv` but still saved those bytes because it knew the
handle belonged to Secdrv. The classifier now gives this IOCTL its own name.
The fields below are 32-bit little-endian words. Their meaning is unknown.

| Offset | Input | Output |
|---|---|---|
| 0x00 | 1 | 4 |
| 0x04 | 3 | 3 |
| 0x08 | 0 | 86 (0x56) |
| 0x0C | 0x3E, 0x3C or 0x3D | Usually the input word at 0x10 |
| 0x10-0x1B | Varies | Equals input bytes 0x14-0x1F |
| 0x1C-0x1F | Varies between runs | Zero |
| 0x20-0x3F | Zero | Zero |

In every recorded request, output bytes 0x10-0x1B equalled input bytes
0x14-0x1F. The output word at 0x0C equalled the input word at 0x10 in 1,980
of 2,195 requests in run 1, 1,971 of 2,195 in run 2, and 1,993 of 2,186 in the
ejected run. In the other requests that word differed.

### Still unknown

The meaning of these fields and the reason for so many requests are unknown.
The rest of each buffer beyond the first 64 bytes was not recorded: 1,236
input bytes and 1,488 output bytes per request. It is also unknown which parts
of a reply the game checks and whether the unrecorded reply depends on the
disc. The beginning of the replies looked similar with and without the disc,
but this does not show that the full replies are equivalent. No complete reply
rule was found, and there is **no responder**. The earlier observations of
`0xCA002813` describe a different interface.

### Next step, after January 6, 2027

First record the full input and output buffers for `0xEF002407`, without
changing them, and repeat the tests with the disc inserted and ejected. If
black-box observation then shows how to produce the replies, consider an
optional responder that is off by default. It must preserve the game's disc
check and never make a missing disc pass.

## Full-buffer capture

Observer 0.0.3 can optionally save the complete buffers of each recorded
secdrv request. It is **off by default**.

- Turn it on with `landisc-sdc-launch.exe --capture-full [dir] <game.exe>`,
  or by setting `LANDISC_SDC_FULL_CAPTURE=1` for a program started by the
  launcher. Any other value leaves it off. Without `--capture-full`, the
  launcher clears `LANDISC_SDC_FULL_CAPTURE`, so a setting inherited from a
  parent process cannot turn it on.
- The files go to a private local folder: `dir` if given, otherwise
  `LANDISC_SDC_CAPTURE_DIR`, otherwise a `landisc-sdc-private-captures`
  folder next to the DLL. The folder must be an absolute local path; UNC
  and relative paths are refused and the default is used instead.
- For each process, `landisc-sdc-full-<pid>.log` holds one record per
  request: a header line (record number, matching line number in the normal
  log, process id, API, handle, IOCTL, lengths, result, error, bytes
  returned, tick counts and local time), then `in_before`, `in_after` and
  `out_after` as full hex. `landisc-sdc-full-<pid>.index` holds one short
  line per request, so the last request before a crash can be found.
- Buffers longer than 65,536 bytes are cut there and marked `[truncated]`.
  Buffers are copied only from committed, readable pages, so a bad pointer
  cannot crash the game; a short copy is marked `[partial]`.
- Only requests that the normal log records with buffer contents are
  captured: secdrv IOCTLs, or any IOCTL on a tracked Secdrv handle.
- Capture only reads copies of the buffers after the real call returns. It
  never changes a result.

When kernel32's `DeviceIoControl` is hooked, one game call is recorded
twice: once as `DeviceIoControl` and once as the `NtDeviceIoControlFile`
call inside it. Count one of the two.

Capture files can contain disc-check data. Keep them private and never
commit them.

## Tiberian Sun on Windows 11 with SafeDiscShim (full buffers)

Observer 0.0.3 recorded the unmodified Tiberian Sun 1.0 in the Windows 11
test VM (build 26300), with SafeDiscShim 0.9.0 installed and the protected
GDI disc served by LanDisc. The launcher was run with `--observe-anyway`
(the observe-only override), `--follow-children` and `--capture-full`.
There is no real `secdrv.sys` on Windows 11, so every reply came from
SafeDiscShim. Capture files are private and are not in the repository.

### Following child processes

`SUN.EXE` starts `game.exe`, which starts `game.ICD`. The driver requests
are made by `game.exe` and `game.ICD`, not by `SUN.EXE`, so the observer
now has an optional `--follow-children` mode. It hooks `CreateProcessA/W`,
starts each child suspended, loads the observer into it, and resumes it
unless the caller asked for a suspended child. SafeDiscShim starts
`game.ICD` suspended, and that was respected.

In the first run with child following, `game.ICD` could not open
`\??\Secdrv` (2,240 failed opens) and crashed inside `game.ICD` itself,
not in `drvmgt.dll`. The observer had replaced import slots and
`GetProcAddress` results with its wrappers and then called the system
function, which skipped SafeDiscShim. The observer now checks whether an
import slot or a `GetProcAddress` result points to another hook, and if so
calls that hook. After this change, `game.ICD` opened the device through
SafeDiscShim and made its requests.

### Runs

| Run | Disc | Process | `0xEF002407` requests | Input word at 0x0C = 0x3C | = 0x3D | Outcome |
|---|---|---|---:|---:|---:|---|
| Disc in | Loaded | `game.exe` | 2,194 | 2,176 | 18 | See below |
| Disc in | Loaded | `game.ICD` | 2,258 | 2,241 | 17 | "One or more DLL files were missing or damaged. Please reinstall." |
| Disc ejected | Ejected | `game.exe` | 2,185 | 2,176 | 9 | "Cannot locate the CD-ROM": insert the correct CD-ROM |

On this VM, on Dec 31, 2026, a launch without the observer and with the disc
loaded also stopped at the same "DLL files were missing or damaged" dialog,
and `clokspl.exe` crashed in `drvmgt.dll` at offset 0x67c3e. The earlier
run that reached the title screen did not happen again. So the disc-in
outcome above is the VM's current behaviour, not an effect of the observer.
No crash was recorded during the two captured runs with the chaining fix.
SafeDiscShim's own runtime logs show the same command counts as the launch
without the observer: `game.exe` 2,176 + 18, `game.ICD` 2,241 + 17.

Unlike Windows XP, no request with input word 0x0C = 0x3E was recorded.
`game.exe` counts match the XP pattern: 2,176 repeated 0x3C requests, and
18 (disc in) or 9 (ejected) 0x3D requests, all at the end.

### Full buffer contents

Every request had a 1,300-byte input and a 1,552-byte output, succeeded,
and returned 1,552 bytes. The input buffer was never changed by the call.
All buffers were captured completely.

Input, all runs, both processes:

- Only byte 0x0C differs between requests: 0x3C or 0x3D.
- DWORD 0x00 = 1, DWORD 0x04 = 3, DWORD 0x08 = 0.
- Bytes 0x10-0x1F are a fixed 16-byte value, the same in every run.
- All other input bytes, 0x20-0x513, are zero.
- For each command, the input was byte-for-byte identical with the disc
  loaded and ejected.

Output (SafeDiscShim's reply), all runs, both processes:

- DWORD 0x00 = 4, DWORD 0x04 = 3, DWORD 0x08 = 0x56.
- Bytes 0x0C-0x0D change from request to request. Bytes 0x0E-0x0F are fixed.
- Bytes 0x10-0x1B equal input bytes 0x14-0x1F, as on XP.
- DWORD at 0x40C = 4.
- DWORD at 0x410 = 0x400 after a 0x3C request, and 0x2C8 after a 0x3D
  request, in every run.
- All other output bytes are zero.
- Apart from bytes 0x0C-0x0D, every reply was identical with the disc
  loaded and ejected. The values in bytes 0x0C-0x0D differed between runs
  regardless of the disc, so they do not show the disc state by themselves.

So, for this game on Windows 11, SafeDiscShim's replies to `0xEF002407` do
not carry the disc state in their contents. The disc state shows in the
game's behaviour: with the disc ejected, `game.exe` makes 9 rather than 18
0x3D requests, does not start `game.ICD`, and shows the CD-ROM message.
Whether the game reads the disc state from somewhere else, for example its
own disc reads, was not determined. This is an observation of SafeDiscShim's
replies, not of the real XP driver, whose full replies were never captured.

### Next step

Compare these SafeDiscShim replies with full replies from the real XP
`secdrv.sys`, captured the same way, to see whether the real driver puts
disc state in the reply. Any later responder must keep the game's own disc
check and never let a missing disc pass. No responder was built.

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
  so. `--observe-anyway` is the explicit **observe-only override**: it loads
  the observer anyway, but it still only records and never changes a
  result. It is meant for tests that record what a game sends and what
  SafeDiscShim answers, on a Windows where SafeDiscShim is installed.
- The DLL also checks for a loaded module whose name contains
  "safediscshim". If it finds one, it stops logging.
- Because the observer never changes a result, even if both were loaded the
  observer would not change what SafeDiscShim returns. It could still sit in
  the same import table chain, so the default is to stay out.
- `landisc-sdc-launch.exe --status` reports whether SafeDiscShim is installed.

## Limits of the observer

- Version 0.0.2 also logs opens of the secdrv device (`CreateFileA/W`,
  `NtCreateFile`, `NtOpenFile`) and wraps `DeviceIoControl`,
  `NtDeviceIoControlFile`, `CreateFileA/W`, `NtCreateFile` and `NtOpenFile`
  when a program looks them up with `GetProcAddress`.
- Calls made through a delay-load, or resolved by walking export tables
  without `GetProcAddress`, can still be missed.
- Once the worker has hooked kernel32, each `DeviceIoControl` call is also
  logged as the `NtDeviceIoControlFile` call kernel32 makes inside it.
- The driver changes the input buffer, so the log records the input both
  before and after the call.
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

Done on Windows XP SP3 (32-bit), in a test VM:

7a. Unit tests: 37 checks, all passing, as a Windows executable.
7b. Probe, launcher and observer run. Nothing that worked in Wine failed on XP.
7c. With the driver running, the probe opened `\\.\SecDrv` and got the
    real replies. The observer logged the open, the `DeviceIoControl`
    requests, the `GetProcAddress` lookup and the direct
    `NtDeviceIoControlFile` call, and changed no result.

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

- On Windows XP SP3, see "Observed on Windows XP SP3" above.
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
