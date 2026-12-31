# LanDisc Native Windows NT 4.0 / 2000 / XP CD-ROM Driver

Clean-room MIT virtual CD-ROM driver (`landisc.sys`), user-mode iSCSI bridge service (`landiscdrv.exe`), and CLI control tool (`landiscctl.exe`) for **Windows NT 4.0, Windows 2000, and Windows XP (32-bit x86)**.

Gives NT 4.0 / 2000 / XP a real CD-ROM drive backed by a LanDisc server slot over TCP port 3260 without requiring Microsoft's iSCSI Initiator. Preserves raw 2352-byte reads, subchannel data, full TOC, bad-EDC read errors (`03/11/05` -> `STATUS_DEVICE_DATA_ERROR`), and direct SCSI Pass-Through (`IOCTL_SCSI_PASS_THROUGH*`).

See [`docs/windows-nt-driver.md`](../../../docs/windows-nt-driver.md) for the architecture design and [`PROVENANCE.md`](PROVENANCE.md) for clean-room sources.

## Build (Linux with MinGW-w64)

```bash
# Install free toolchain on Debian/Ubuntu:
sudo apt-get install -y gcc-mingw-w64-i686 python3

# Cross-compile landisc.sys, landiscdrv.exe, and landiscctl.exe:
make -C drivers/winnt/landisc

# Run Linux C99 unit & iSCSI loopback protocol tests:
make -C drivers/winnt/landisc test
```

## Installation & Usage on Windows NT 4.0 / 2000 / XP

Copy `landisc.sys`, `landiscdrv.exe`, and `landiscctl.exe` into the same folder (e.g. `C:\LanDisc\`) and run from an Administrator command prompt:

```cmd
cd C:\LanDisc
landiscctl install
landiscctl slots 192.168.1.10
landiscctl attach 192.168.1.10 disc1 E:
landiscctl status
landiscctl refresh E:
landiscctl detach E:
landiscctl uninstall
```

For debugging without installing the service, load `landisc.sys` and run `landiscdrv --console` in a separate console window.
