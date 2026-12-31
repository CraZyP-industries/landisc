# Third-party notices

LanDisc's own code is licensed under the [MIT License](LICENSE). Separate third-party software remains under its own license.

## SafeDiscShim 0.9.0 (optional, pre-release)

- Copyright © 2024 RibShark
- Project: https://github.com/RibShark/SafeDiscShim
- Release: https://github.com/RibShark/SafeDiscShim/releases/tag/v0.9.0
- License: GNU GPL version 3 or later, with an additional permission under section 7 for combining it with Macrovision SafeDisc. The full text is in [SafeDiscShim-LICENSE.md](internal/safediscshim/SafeDiscShim-LICENSE.md).

LanDisc distributes the unmodified SafeDiscShim installer as a separate program. No SafeDiscShim code is included in LanDisc's MIT-licensed source code. The installer is downloaded during the Docker build, or manually for a standalone server, and is not committed to Git.

SafeDiscShim lets SafeDisc games start on Windows versions that no longer load the old secdrv.sys driver. Games still check for their original disc. It is a pre-release; see [SafeDiscShim](docs/safediscshim.md#windows-11-game-test) for the Windows 11 game test results. Antivirus programs may flag it. Plain ISO images served by LanDisc do not pass the SafeDisc disc check yet. SafeDiscShim is provided without warranty.

Whenever the installer is distributed, the same directory and the server's /clients/ page also provide:

- SafeDiscShim-0.9.0-source.tar.gz: SafeDiscShim v0.9.0 source, commit 759b10399e81f971faf11d87e805463ff5e413cf, including its build and installer scripts.
- Source archives for its dependencies: MinHook 1.3.4 (BSD-2-Clause), spdlog 1.15.3 (MIT), fmt 11.2.0 (MIT), and phnt at revision 48759c9b5916a359df706789f71053e49b528a18. Each dependency archive retains its own license files.
- SafeDiscShim-LICENSE.md: the complete upstream license, including its additional permission.
- NOTICE.txt: author credit, source version and checksums.

See [docs/safediscshim.md](docs/safediscshim.md) for download and setup details.

## CHD decompression libraries

The MAME CHD reader uses the following pure Go libraries and their dependencies. Each retains its own license.

| Library | Use | License |
|---|---|---|
| [github.com/klauspost/compress](https://github.com/klauspost/compress) | Zstandard | BSD-3-Clause (bundled xxhash: MIT; bundled Snappy reference: BSD) |
| [github.com/ulikunitz/xz](https://github.com/ulikunitz/xz) | LZMA | BSD-3-Clause |
| [github.com/mewkiz/flac](https://github.com/mewkiz/flac) | FLAC | Unlicense |
| [github.com/icza/bitio](https://github.com/icza/bitio) | FLAC dependency | Apache-2.0 |
| [github.com/mewkiz/pkg](https://github.com/mewkiz/pkg) | FLAC dependency | Unlicense |
| [github.com/mewpkg/term](https://github.com/mewpkg/term) | FLAC dependency | Unlicense |
