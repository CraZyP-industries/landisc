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

## RetroNAS PXE chainload

Add a chainload entry from RetroNAS `pxe-rebuild-menu.sh` to the LanDisc iPXE menu:

```ipxe
:landisc
chain http://${next-server}:8080/boot/landisc.ipxe?arch=${arch}&platform=${platform}&manufacturer=${manufacturer}&product=${product}&mac=${mac}&return=tftp://${next-server}/pxe/ipxe/menu.ipxe || goto start
```

The menu shows the detected machine, highlights a recommended installer when the library has matching media, lists loaded slots, and can load a library image into the `install` slot. Normal boot uses `sanboot --drive 0x81`. The keep option uses `sanboot --keep` and then boots the local disk, for installers that need the virtual CD attached.

`GET /boot/ipxe-load?slot=install&image=<urlencoded>&keep=0|1&return=<urlencoded>` loads the image and returns an iPXE script that runs `sanboot` against `iscsi:${next-server}:3260::0:iqn.2026-12.productions.crazyp.landisc:install`.

## Mac OS 9 NetBoot and /boot/mac

Classic Macs that can open a web page can use `http://<host>:8080/boot/mac`. The page is HTML 3.2 and groups installers by era: 68k, PowerPC OS 8/9, PowerPC OS X, and Intel. A recommendation is shown when the catalog or MAC matches. Each Load button puts that image in the `install` slot.

For a co-located RetroNAS host, point Samba and Netatalk at the stable view links instead of publishing LanDisc's own SMB or AFP ports:

- `<data_dir>/views/disc1` through `disc4`, `<data_dir>/views/install`, and `<data_dir>/views/_LANDISC`
- `<data_dir>/views-mac/<slot>` for the Mac AppleDouble views

## BeigeBoot

BeigeBoot can map LanDisc shares by IP. Use drive letters `D:` through `G:` for `disc1` through `disc4`, and `L:` for the control share. Set the host with `SET LANDISC_HOST=<ip>` and connect to `\\%LANDISC_HOST%\disc1` and the other slot shares, including `\\%LANDISC_HOST%\install`.

`GET /api/v1/status` reports `install_slot`, `iscsi_iqn_prefix`, `iscsi_port`, and `shares`. `GET /api/v1/slots/<name>?hash=1` adds a SHA-256 of the loaded image, cached by image size and modification time, for readiness checks.

## Optional hardware lookup

Live lookup is off by default. Enable it only if you want unknown machines identified through SearXNG and an OpenAI-compatible chat endpoint:

```yaml
boot:
  install_slot: install
  hardware_db_path: ""
  lookup:
    enabled: false
    searxng_url: ""
    llm_url: ""
    llm_api_key: ""
    llm_model: ""
    timeout: 8s
```

Environment overrides are `LANDISC_BOOT_SEARXNG_URL`, `LANDISC_BOOT_LLM_URL`, `LANDISC_BOOT_LLM_API_KEY`, and `LANDISC_BOOT_LLM_MODEL`. When `RETRONAS_AI_LOOKUP_ENABLED=1`, unset values fall back to `RETRONAS_SEARXNG_URL`, `RETRONAS_LLM_URL`, `RETRONAS_LLM_API_KEY`, and `RETRONAS_LLM_MODEL`. RetroNAS can keep those shared values in `/etc/retronas/ai-lookup.env`. Do not commit keys.

Seen clients are stored in `<data_dir>/clients.json`, keyed by MAC address. Pin a client with `PUT /api/v1/boot/clients/<mac>`.
