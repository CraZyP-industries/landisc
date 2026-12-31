# Windows 2000/XP/11: LanDisc iSCSI CD-ROM

Status: **live tested on Windows XP SP3 and Windows 2000 Professional SP4** with Microsoft iSCSI Initiator 2.08 (build 3825). Both showed each LanDisc slot as a CD-ROM drive, read every file with matching SHA-256, followed a hot-swap, showed an empty drive after an eject, and read the disc again after a reload. **Windows 11** was also tested with its built-in initiator; see [Windows 11](#windows-11) below.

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

On a fresh Windows 2000 Professional SP4 install, the unchanged Microsoft iSCSI Initiator 2.08 installer succeeded. It was the original packed program, started from its own extracted folder. `iscsiins.log` ends with `iscsi installation succeeded`. After a reboot, and again after a second reboot, the guest showed LanDisc's drive `E:` labelled `LANDISC_A` and read all 41 files with matching SHA-256. The initiator service was running after those reboots, and the persistent logon came back by itself.

The earlier failure was on a different Windows 2000 SP4 test machine. There the extracted installer was started as `update\update.exe`. `iscsiins.log` shows:

```
Cannot parse command line update\update.exe to find launch path
...
CompileMOFFile(\x01\x01\iscsihba.mof) failed 0x1
```

Setup then rolled back. `/quiet` failed with "The parameter is incorrect", and one quiet run crashed with exit code `0xC0000005`.

A copy of the clean install was used to try that again. After the initiator was uninstalled, starting the extracted `update\update.exe` by its relative name logged the same `Cannot parse command line update\update.exe to find launch path` line and stopped at `BeginInstallation`. It did not write the `CompileMOFFile` line. After a reboot, starting the same extracted installer by its full path, `d:\init\update\update.exe`, succeeded (`d:\init\update\update.exe launched from directory d:\init`, then `iscsi installation succeeded`).

**Likely cause, not proven:** starting the extracted `update.exe` with a relative path, so it cannot find its own folder. The clean install shows this is not a general Windows 2000 SP4 problem, and it is not caused by the `All Users.WINNT` profile folder, which the clean install also has. The line `Setup has detected that this update is already installed` in `iscsi200.log` also appears on installs that succeed, so it does not mean the install failed.

**What to do:** run the original Initiator 2.08 setup program, or start the extracted `update\update.exe` by its full path. If that still fails, the hand install below still works. It skips the WMI provider. That provider is only used for management through WMI. `iscsicli` and the CD-ROM drive worked without it.

Not tested: double-clicking the original setup program on the machine that failed, Update Rollup 1, initiator 2.07, and whether a relative path always produces the bad `CompileMOFFile` path.

The hand install, used on the first Windows 2000 test machine:

1. Copy `iscsiprt.sys` and `msiscsi.sys` to `%windir%\system32\drivers`, `iscsilog.dll` and the initiator programs and DLLs (`iscsicli.exe`, `iscsiexe.exe`, `iscsicpl.cpl`, `iscsidip.dll`, `iscsidsc.dll`, `iscsipp.dll`, `iscsium.dll`, `iscsiwip.dll`, `iscsiwmi.dll`, `iscsixip.dll`) to `%windir%\system32`, and the `.inf`, `.cat`, `.mof` and `.sys` files plus `iscsilog.dll` to `%windir%\iSCSI`.
2. Add the root device `Root\iSCSIPrt` and install `%windir%\iSCSI\iscsi.inf` on it (SetupAPI `DIF_REGISTERDEVICE`, then `UpdateDriverForPlugAndPlayDevices`).
3. Create the `MSiSCSI` service (`%windir%\system32\iscsiexe.exe`, automatic start, depends on `Tcpip`) and start it.

## Swapping discs

Swap or eject the slot on the server (web UI, Telnet, or the control share). The LUN reports a media change. If Explorer still shows the old disc, press F5 or reopen the drive.

## Live test results

Both guests ran in QEMU with user networking, with `iscsi.advertise: "10.0.2.2:13260"`. A small check program in each guest listed the CD-ROM drives and wrote the SHA-256 of every file on them.

| Check | Windows XP SP3 | Windows 2000 SP4 |
|---|---|---|
| Initiator 2.08 install | Installed normally | First test machine: vendor installer failed and rolled back; installed by hand. Fresh install: unchanged vendor installer succeeded (see above) |
| Discovery of the portal | Found `disc1`, `disc2`, `install` | Found `disc1`, `disc2`, `install` |
| Log on to `disc1` | New CD-ROM drive `E:`, label `LANDISC_A` | New CD-ROM drive `E:`, label `LANDISC_A` |
| Read disc A | 41 of 41 files match | 41 of 41 files match |
| Hot-swap to disc B | `E:` label `LANDISC_B`, 26 of 26 files match | `E:` label `LANDISC_B`, 26 of 26 files match |
| Eject | `E:` still a CD-ROM drive, no volume (error 21, device not ready) | Same |
| Reload disc A | `E:` label `LANDISC_A`, 41 of 41 files match | `E:` label `LANDISC_A`, 41 of 41 files match |

Neither guest had trouble noticing swaps, ejects or reloads, so the UNIT ATTENTION handling, including REQUEST SENSE reporting it, needed no change. Both test discs were CD sized, so the `0x41` DVD-ROM medium type in MODE SENSE was not exercised on Windows.

## Windows 11

Status: **live tested on Windows 11 Enterprise Evaluation** (version 26H2, build 26300) in a VMware Fusion VM, with LanDisc 0.5.0 in Docker on the same Intel Mac. The VM used NAT, so it reached the host through the host's NAT address, and the server's published iSCSI port was not 3260.

Windows 11 includes the Microsoft iSCSI Initiator, so nothing extra was installed. The `MSiSCSI` service was stopped and set to Manual before the test, and was running afterwards.

1. On the LanDisc server, set `iscsi.enabled: true` and publish the iSCSI port.
2. Because the VM reaches the server through NAT and a forwarded port, set `iscsi.advertise` to the address and port the VM should use: the host's NAT address and the published port. Without it, SendTargets returned the address the target sees inside Docker, on port 3260. The persistent logon was saved with that address, and no session was established.
3. Load a disc into a slot, for example `disc1`.
4. Start the initiator and add the portal, from an elevated command prompt or PowerShell:

```
iscsicli AddTargetPortal <server address> <published port>
iscsicli ListTargets
```

`ListTargets` showed `disc1` to `disc8` and `install`.

5. Log on to the slot and make the logon persistent, so it returns after a reboot:

```
iscsicli PersistentLoginTarget iqn.2026-12.productions.crazyp.landisc:disc1 T * * * * * * * * * * * * * * * 0
```

6. Open **This PC**. A new CD drive appears with the disc's label.

The same portal can be added in the **iSCSI Initiator** control panel, on the **Discovery** tab, and the target logged on from the **Targets** tab.

### Windows 11 results

The disc was the raw BIN/CUE image of the Command & Conquer: Tiberian Sun GDI disc, loaded in `disc1`.

| Check | Result |
|---|---|
| Built-in initiator | `iscsicli` version 10.0, build 26300. MSiSCSI running |
| Discovery | Found `disc1` to `disc8` and `install` |
| Before `iscsi.advertise` | Persistent logon saved with the Docker-internal address and port 3260; 0 sessions; no LanDisc drive |
| After `iscsi.advertise` | Session connected to the advertised address and published port |
| Log on to `disc1` | New CD-ROM drive `F:`, label `TS1`, "LanDisc Virtual CD-ROM" |
| Read the disc | 436 of 436 files matched the server's SHA-256; no read errors |
| Reboot | `F:` labelled `TS1` came back on its own through the persistent logon; 436 of 436 files matched again |

The server log repeats `iscsi unsupported scsi opcode` for opcode `0xac` (GET PERFORMANCE) while Windows uses the drive. The drive still mounted, read every file correctly and returned after the reboot, so this looks harmless, but Windows' reaction to the unsupported command was not examined further. Later versions answer GET PERFORMANCE, so this message no longer appears.

This test used a VM on the same machine as the server, over a virtual NAT network. It does not measure performance over a real network.

## Windows 10

Status: **live tested on Windows 10 Enterprise Evaluation** (version 22H2, build 19045) in a VMware Fusion VM, with LanDisc 0.5.0 in Docker on the same Intel Mac. The VM used NAT, so it reached the host through the host's NAT address, and the server's published iSCSI port was not 3260.

Windows 10 includes the Microsoft iSCSI Initiator, so nothing extra was installed. The `MSiSCSI` service was stopped and set to Manual before the test. It was started and set to Automatic for the test.

The setup steps are the same as for [Windows 11](#windows-11): set `iscsi.enabled`, publish the iSCSI port, set `iscsi.advertise` to the address and port the VM should use, add the portal, and log on to a slot. `iscsi.advertise` was already set to the host's NAT address and the published port from the Windows 11 test, and it was left unchanged.

### Windows 10 results

The disc was the raw BIN/CUE image of the Command & Conquer: Tiberian Sun GDI disc. Another test was using `disc1` and ejecting and reloading it, so the same image was loaded into the empty slot `disc2` for this test. Windows logged on to both slots.

| Check | Result |
|---|---|
| Built-in initiator | `iscsicli` version 10.0, build 19045. MSiSCSI running |
| Discovery | Found `disc1` to `disc8` and `install` |
| Persistent logon | Saved with the advertised address and published port. The saved logon did not open a session by itself at first; an explicit `iscsicli LoginTarget` connected |
| Log on | New CD-ROM drives `F:` (`disc1`) and `G:` (`disc2`), both label `TS1`, "LanDisc Virtual CD-ROM" |
| Read the disc | On `G:`, 436 of 436 files matched the server's SHA-256; no read errors |
| Reboot | Both persistent sessions reconnected by themselves. `F:` and `G:` were labelled `TS1` again. On `G:`, 436 of 436 files matched again; no read errors |

This test used a VM on the same machine as the server, over a virtual NAT network. It does not measure performance over a real network.
