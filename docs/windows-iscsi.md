# Windows 2000/XP: LanDisc iSCSI CD-ROM

Status: **pending live test**. The target passes the Linux open-iscsi check (see [clients.md](clients.md#linux-open-iscsi)), but it has not yet been tried with the Microsoft iSCSI Initiator on Windows 2000 or XP.

## Rule for Windows

Whenever Windows is running, use the native Windows path (this iSCSI CD-ROM, or later a native Windows driver) instead of the DOS `LANDRV.SYS` driver. `LANDRV.SYS` is for plain MS-DOS, or as a fallback when no native path works.

## Setup

1. On the LanDisc server, set `iscsi.enabled: true` and publish TCP port 3260.
2. Load a disc into a slot, for example `disc1`.
3. Install Microsoft iSCSI Initiator 2.08 on Windows 2000 or XP, if it is not already installed.
4. Open **iSCSI Initiator** from Control Panel or the Start menu.
5. On the **Discovery** tab, add a target portal: the LanDisc server address, port 3260.
6. On the **Targets** tab, select `iqn.2026-12.productions.crazyp.landisc:disc1` and click **Log On**. Leave CHAP off.
7. Open **My Computer**. A new CD drive should appear with the disc's label.

Each slot is its own target (`disc1` to `discN`), so you can log on to several slots and get several CD drives.

## Swapping discs

Swap or eject the slot on the server (web UI, Telnet, or the control share). The LUN reports a media change. If Explorer still shows the old disc, press F5 or reopen the drive.

## Checks for the live test

- The drive shows up as a CD-ROM in Device Manager and My Computer.
- Files open, and copies match the image by SHA-256.
- A hot-swap shows the new disc after a refresh.
- An eject shows an empty drive, and a reload shows the new disc.
