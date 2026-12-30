# Windows 2000/XP: LanDisc iSCSI CD-ROM

Status: **live tested on Windows XP SP3 and Windows 2000 Professional SP4** with Microsoft iSCSI Initiator 2.08 (build 3825). Both showed each LanDisc slot as a CD-ROM drive, read every file with matching SHA-256, followed a hot-swap, showed an empty drive after an eject, and read the disc again after a reload.

## Rule for Windows

Whenever Windows is running, use the native Windows path (this iSCSI CD-ROM, or later a native Windows driver) instead of the DOS `LANDRV.SYS` driver. `LANDRV.SYS` is for plain MS-DOS, or as a fallback when no native path works.

## Setup

1. On the LanDisc server, set `iscsi.enabled: true` and publish TCP port 3260.
2. Load a disc into a slot, for example `disc1`.
3. Install Microsoft iSCSI Initiator 2.08 on Windows 2000 or XP, if it is not already installed. See [Windows 2000 installer note](#windows-2000-installer-note) below.
4. Open **iSCSI Initiator** from Control Panel or the Start menu.
5. On the **Discovery** tab, add a target portal: the LanDisc server address, port 3260.
6. On the **Targets** tab, select `iqn.2026-12.productions.crazyp.landisc:disc1` and click **Log On**. Leave CHAP off.
7. Open **My Computer**. A new CD drive should appear with the disc's label.

The same steps work from a command prompt:

```
iscsicli AddTargetPortal <server> 3260
iscsicli ListTargets
iscsicli LoginTarget iqn.2026-12.productions.crazyp.landisc:disc1 T * * * * * * * * * * * * * * * 0
```

Each slot is its own target (`disc1` to `discN`), so you can log on to several slots and get several CD drives.

### Address announced to the initiator

By default, SendTargets answers with the address the target sees on its side of the connection. That is wrong when the server sits behind NAT or port forwarding, for example a VM using QEMU user networking, where the connection arrives from `127.0.0.1`. Set `iscsi.advertise` to the address (or `host:port`) the client should connect to:

```yaml
iscsi:
  enabled: true
  listen: "0.0.0.0:3260"
  advertise: "192.168.1.10:3260"
```

### Windows 2000 installer note

On the Windows 2000 SP4 test VM, the Initiator 2.08 installer (`update\update.exe`) copied its files and then failed while setting up its WMI provider: `iscsiins.log` shows `CompileMOFFile(\x01\x01\iscsihba.mof) failed 0x1`. Setup then rolled everything back. `/quiet` failed earlier with "The parameter is incorrect", and the first quiet run crashed with exit code `0xC0000005`.

The test VM was set up by hand instead, which worked:

1. Copy `iscsiprt.sys` and `msiscsi.sys` to `%windir%\system32\drivers`, `iscsilog.dll` and the initiator programs and DLLs (`iscsicli.exe`, `iscsiexe.exe`, `iscsicpl.cpl`, `iscsidip.dll`, `iscsidsc.dll`, `iscsipp.dll`, `iscsium.dll`, `iscsiwip.dll`, `iscsiwmi.dll`, `iscsixip.dll`) to `%windir%\system32`, and the `.inf`, `.cat`, `.mof` and `.sys` files plus `iscsilog.dll` to `%windir%\iSCSI`.
2. Add the root device `Root\iSCSIPrt` and install `%windir%\iSCSI\iscsi.inf` on it (SetupAPI `DIF_REGISTERDEVICE`, then `UpdateDriverForPlugAndPlayDevices`).
3. Create the `MSiSCSI` service (`%windir%\system32\iscsiexe.exe`, automatic start, depends on `Tcpip`) and start it.

The WMI provider is only used for management through WMI. `iscsicli` and the drive worked without it.

## Swapping discs

Swap or eject the slot on the server (web UI, Telnet, or the control share). The LUN reports a media change. If Explorer still shows the old disc, press F5 or reopen the drive.

## Live test results

Both guests ran in QEMU with user networking, with `iscsi.advertise: "10.0.2.2:13260"`. A small check program in each guest listed the CD-ROM drives and wrote the SHA-256 of every file on them.

| Check | Windows XP SP3 | Windows 2000 SP4 |
|---|---|---|
| Initiator 2.08 install | Installed normally | Vendor installer failed and rolled back; installed by hand (see above) |
| Discovery of the portal | Found `disc1`, `disc2`, `install` | Found `disc1`, `disc2`, `install` |
| Log on to `disc1` | New CD-ROM drive `E:`, label `LANDISC_A` | New CD-ROM drive `E:`, label `LANDISC_A` |
| Read disc A | 41 of 41 files match | 41 of 41 files match |
| Hot-swap to disc B | `E:` label `LANDISC_B`, 26 of 26 files match | `E:` label `LANDISC_B`, 26 of 26 files match |
| Eject | `E:` still a CD-ROM drive, no volume (error 21, device not ready) | Same |
| Reload disc A | `E:` label `LANDISC_A`, 41 of 41 files match | `E:` label `LANDISC_A`, 41 of 41 files match |

Neither guest had trouble noticing swaps, ejects or reloads, so the UNIT ATTENTION handling, including REQUEST SENSE reporting it, needed no change. Both test discs were CD sized, so the `0x41` DVD-ROM medium type in MODE SENSE was not exercised on Windows.
