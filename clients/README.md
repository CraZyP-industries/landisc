# LanDisc Retro Client Controllers

Native lightweight client controllers for MS-DOS, Windows 3.1, Windows 95/98/ME/2000/XP, Classic Mac OS, modern macOS, and iOS.

| Controller | Directory | Binary | Transport | Toolchain |
|---|---|---|---|---|
| **MS-DOS TUI & Launcher** | `clients/dos/` | `LANDISC.EXE` (~33 KB MZ) | `_LANDISC` control share (no TCP/IP needed) | Open Watcom v2 (`wcl -bt=dos`) |
| **Windows 3.1 Win16 App** | `clients/win16/` | `LANDISC16.EXE` (~33 KB NE) | `_LANDISC` control share (no Winsock needed) | Open Watcom v2 (`wcl -bt=windows` + `wrc`) |
| **Windows 95/98/2000/XP Tray App** | `clients/win32/` | `LanDiscTray.exe` (PE32 4.00) | HTTP REST API (`/api/v1/`) over Winsock | MinGW-w64 (`i686-w64-mingw32-gcc`) |
| **Classic Mac OS Controller** | `clients/classic-mac/` | `LanDiscClassic` (68k / PowerPC APPL) | `_LANDISC` control share over AFP or SMB (no Open Transport or MacTCP needed) | Retro68 (CMake/GCC), MPW or CodeWarrior |
| **macOS Menu Bar Controller** | `clients/macos/` | `LanDisc.app` (macOS 13+) | HTTP REST API (`/api/v1/`) | Swift 5.9+ / Xcode 15+ (SwiftPM or XcodeGen) |
| **iOS Controller** | `clients/ios/` | `LanDisc.app` (iOS 16+) | HTTP REST API (`/api/v1/`) | XcodeGen + Xcode 15+ |

---

## 1. MS-DOS TUI & CLI Launcher (`clients/dos/`)

Designed for the **640 KB DOS conventional RAM** ceiling: small memory model (`-ms`), BIOS INT 10h screen output (no `ANSI.SYS` required), and zero TCP/IP stack required when using the mapped `_LANDISC` share.

### Usage
```bat
REM Interactive keyboard TUI (auto-detects _LANDISC on Z:..D: or LANDISC_DIR)
LANDISC
LANDISC /D:Z:\

REM CLI launcher mode: mount ISO then launch game
LANDISC LOAD disc1 DOOM.ISO /RUN C:\DOOM\DOOM.EXE

REM Other CLI commands
LANDISC EJECT disc1
LANDISC STATUS
LANDISC LIST
LANDISC CHECK
```

### Interactive Keys
- **Up / Down / PgUp / PgDn**: Select library image
- **Tab**: Cycle active slot (`disc1..discN`, `install`)
- **Enter**: Load selected image into active slot
- **E**: Eject active slot
- **R**: Refresh `STATUS.TXT` and `LIBRARY.TXT`
- **D**: Open **Driver & 640 KB Memory Check** (checks INT 2Fh `AX=1500h` for `MSCDEX`/`SHSUCDX` and shows sample lean `NETDRIVE.SYS` + `SHSUCDX` `CONFIG.SYS`/`AUTOEXEC.BAT` lines)
- **Q / Esc**: Quit

### Build (Open Watcom v2)
```bash
export WATCOM=/path/to/watcom
export PATH="$WATCOM/binl64:$PATH"
export INCLUDE="$WATCOM/h"
make -C clients/dos
```

---

## 2. Windows 3.1 Win16 App (`clients/win16/`)

Native 16-bit Windows (`NE`) GUI application for Windows 3.1 and Windows for Workgroups 3.11. Talks to LanDisc via the mapped `_LANDISC` control share (so Winsock is not required) and saves the share path in `LANDISC.INI`.

### Features
- **GUI Window**: Slot list, disc library list, **Load**, **Eject**, **Refresh**, **App Launcher...**, **Drivers**, and **Folder...** buttons.
- **Program Manager CLI Launcher Mode**:
  ```bat
  LANDISC16.EXE /LOAD disc1 MYST.ISO /RUN C:\MYST\MYST.EXE
  ```
  Mounts the disc, waits for LanDisc confirmation, launches the app via `WinExec`, and exits cleanly.
- **Startup CD-ROM Driver Check**: Checks `GetDriveType` (`DRIVE_CDROM`) and INT 2Fh `AX=1500h` (`MSCDEX`/`SHSUCDX`) and shows a guided setup dialog if no CD-ROM drive is active.

### Build (Open Watcom v2)
```bash
export WATCOM=/path/to/watcom
export PATH="$WATCOM/binl64:$PATH"
export INCLUDE="$WATCOM/h:$WATCOM/h/win"
make -C clients/win16
```

---

## 3. Windows 95 / 98 / ME / 2000 / XP Win32 Tray App (`clients/win32/`)

Compiled strictly for **Windows 95 (WINVER=0x0400, PE subsystem 4.00)** using only Win95-era ANSI Win32 APIs and Winsock 1.1/2.0 (zero Vista+ or IE/WinINet dependencies).

### Features
- **System Tray Icon (`Shell_NotifyIconA`)**: Right-click quick-swap submenus for every slot (`disc1..discN`, `install`), plus **Open Library & Rules...**, **Process Auto-Mount Watcher**, **Driver & UDF Check...**, and **Refresh**.
- **HTTP REST API**: Talks to `/api/v1/slots`, `/api/v1/library`, `/api/v1/slots/<slot>/load`, `/api/v1/slots/<slot>/eject`, and optionally `/api/v1/apps/match` + `/api/v1/apps/launch` (automatically falling back to local `landisc.ini` rules if `/api/v1/apps/*` returns 404).
- **Background Process Watcher**: Dynamically loads ToolHelp32 (`CreateToolhelp32Snapshot`) from `kernel32.dll`, polls running processes, and auto-mounts the mapped ISO into `disc1` whenever a configured game/app starts.
- **CLI Launcher Mode**:
  ```bat
  LanDiscTray.exe --mount disc1 simcity.iso --run "C:\SC2000\SC2000.EXE"
  ```
- **Startup Driver & UDF Check**: Detects Windows 95/98/ME/2000/XP (`GetVersionExA`), checks `DRIVE_CDROM` drives, checks for **DAEMON Tools 3.47** + **Adaptec/Roxio UDF Reader** (Win9x) or **Microsoft iSCSI Initiator** (Win2000/XP), and offers a one-click button to open `<ServerURL>/clients/`.

On Windows 10 and 11, the tray client can also offer the optional SafeDiscShim tool when it finds a SafeDisc game. See [SafeDiscShim](../docs/safediscshim.md).

### Build (MinGW-w64 i686)
```bash
make -C clients/win32
make -C clients/win32 test   # portable tests for the SafeDiscShim checks
```

---

## 4. Classic Mac OS Controller (clients/classic-mac/)

Native Toolbox application for System 7.5.5 through Mac OS 9.2.2 (68k and PowerPC). It reads and writes the mounted _LANDISC control share with the File Manager, so no Open Transport or MacTCP is needed.

- Slot list, library list, **Load**, **Next Disc**, **Eject**, **Refresh**, **App Launcher**, and **Choose Share**.
- Startup **Classic Mac Extensions Check** scans System Folder:Extensions: for Foreign File Access, ISO 9660 File Access, High Sierra File Access, Audio CD Access, Apple CD/DVD Driver, UDF Volume Access, and Joliet Volume Access, and shows which are present or missing.

See [classic-mac/README.md](classic-mac/README.md) for Retro68 build steps.

---

## 5. macOS Menu Bar Controller (clients/macos/)

SwiftUI MenuBarExtra app for macOS 13 and later. It reuses clients/ios/LanDiscKit.

- Popover with server status and every slot, with **Swap**, **Next Disc**, **Eject**, and **Mount on this Mac** (hdiutil attach of the raw image, or open the slot share).
- Library window with search and filters (CD / DVD, Floppy, Apple II / Nibble / Flux, Mac), an Apps one-tap mount tab, and Bonjour plus manual server connect with Keychain passwords.

See [macos/README.md](macos/README.md).

---

## 6. iOS Controller (clients/ios/)

Native SwiftUI app for iOS 16 and later, with Discs, Library, Apps, and Boot & Clients tabs, Keychain auth, and Bonjour discovery. See [ios/README.md](ios/README.md).
