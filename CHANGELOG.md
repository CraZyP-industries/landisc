# Changelog

## v0.1.0

First release of LanDisc, a Docker-first multi-ISO network CD-ROM server.

- Slot engine with hot-swap over the web UI, REST API, Telnet, and the `_LANDISC` control share.
- Readers for ISO 9660, Joliet, Rock Ridge, BIN/CUE, UDF, classic HFS, HFS+, GPT and Apple Partition Map volumes, and compressed UDIF `.dmg` images (UDZO zlib and UDBZ bzip2).
- Mac views with AppleDouble sidecars for resource forks and Finder Type/Creator codes, plus an optional Netatalk AFP sidecar.
- Samba shares for DOS, Windows, and macOS clients.
- Optional userspace iSCSI CD-ROM target, one LUN per slot, with unit attention on swap and an `iscsi.eject_delay` offline gap.
