# Changelog

## v0.2.1

- Pass `VERSION` build arg in the GHCR Docker publish workflow so published images report their release version instead of `0.1.0-mvp`.
- Default `compose.yml` to prebuilt multi-arch GHCR images (`0.2`) while keeping `--build` for local builds, and polish `README.md` with quick-start and client setup tables.

## v0.2.0

- Dedicated `install` slot alongside `disc1`–`disc4`.
- Hardware-aware `/boot/landisc.ipxe` and `/boot/ipxe-load`, with `sanboot` and `--keep`, plus the HTML 3.2 `/boot/mac` picker.
- 3-layer hardware recommender with a 51-entry embedded `hardware-db.yaml`, auto-seen MAC clients in `clients.json`, and optional SearXNG/OpenAI-compatible LLM live lookup, including the RetroNAS `/etc/retronas/ai-lookup.env` fallback.
- Modern Web UI **Boot & Clients** tab for pinning client installers and browsing the hardware catalog.
- Co-located RetroNAS view paths (`<data_dir>/views/` and `views-mac/`) and BeigeBoot discovery metadata plus lazy SHA-256 (`?hash=1`).

## v0.1.0

First release of LanDisc, a Docker-first multi-ISO network CD-ROM server.

- Slot engine with hot-swap over the web UI, REST API, Telnet, and the `_LANDISC` control share.
- Readers for ISO 9660, Joliet, Rock Ridge, BIN/CUE, UDF, classic HFS, HFS+, GPT and Apple Partition Map volumes, and compressed UDIF `.dmg` images (UDZO zlib and UDBZ bzip2).
- Mac views with AppleDouble sidecars for resource forks and Finder Type/Creator codes, plus an optional Netatalk AFP sidecar.
- Samba shares for DOS, Windows, and macOS clients.
- Optional userspace iSCSI CD-ROM target, one LUN per slot, with unit attention on swap and an `iscsi.eject_delay` offline gap.
