# LanDisc client notes

LanDisc serves extracted slot views. After a swap, refresh the client view.

## MS-DOS

Use the `_LANDISC` control share or Telnet on port 2323. `LANDISC.BAT` can load and eject slots. HTTP `/do?slot=disc1&image=dos/doom.iso&action=load` also works from a DOS HTTP client.

## Windows 9x

Map `\\LANDISC\disc1` over SMB1. If the name does not resolve, connect by IP and use LMHOSTS. Refresh Explorer with F5 after a swap.

## Windows XP and later

SMB2/3 guest access may need the insecure guest policy. For a real CD-ROM drive, enable the optional iSCSI target and connect with the Microsoft iSCSI Initiator to `iqn.2026-12.productions.crazyp.landisc:disc1`. Each slot is a CD-ROM LUN. A swap reports a medium change. When `iscsi.eject_delay` is greater than zero, the LUN reports medium not present for that time, then reports the new disc as ready.

## Classic Mac OS

Start the optional Netatalk sidecar (`docker compose --profile afp up -d`) and mount the `landisc mac` volume over AFP on TCP 548. Mac views include AppleDouble `._*` sidecars with resource forks and Finder Type/Creator codes. `.dmg` images are supported, including compressed UDZO and UDBZ files.

## Modern macOS

Connect with Finder to the SMB share or the AFP sidecar. Resource forks are stored as AppleDouble sidecars.

## iSCSI

The target is off by default. Set `iscsi.enabled: true`. It listens on TCP 3260 unless changed. It is meant for a private LAN. CHAP is not required by default.

Targets:

- `iqn.2026-12.productions.crazyp.landisc:disc1` through `discN`

The backing file is `slots/<slot>/raw/disc.iso`, the data track as 2048-byte sectors. Audio tracks are not delivered as raw 2352-byte sectors.
