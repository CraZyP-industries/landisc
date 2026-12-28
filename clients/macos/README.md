# LanDisc for macOS (menu bar controller)

SwiftUI `MenuBarExtra` controller for **macOS 13 Ventura and later**, on Apple Silicon and Intel.

It reuses `LanDiscKit` from the iOS client (`clients/ios/LanDiscKit`) as a local Swift package, so the API client, models, multi-disc sets and app matching are shared.

## Features

- Menu bar icon with a popover that shows the connected server status and every slot (`disc1..discN`, `install`).
- Per slot: **Swap...** (pick a CD/DVD image), **Next Disc**, **Eject**, and **Mount on this Mac**.
  - **Attach disc image** downloads the slot's image from the server's raw image URL (`/images/<path>`, which supports HTTP Range requests) and attaches it with `hdiutil attach`. Raw image downloads must be enabled on the server.
  - **Open slot share in Finder** opens `smb://<server>/<slot>`.
- **Library** window with search and filters: All, CD / DVD, Floppy, Apple II / Nibble / Flux, and Mac. Non-optical images cannot be loaded into a slot.
- **Apps** tab with one-tap **Mount** for catalog titles. It uses the server apps API when available and otherwise matches the library itself.
- **Servers** window: Bonjour discovery (`_landisc._tcp` and `_http._tcp`), saved servers, and manual connect. Optional passwords are stored in the Keychain.
- Runs as a menu bar app only (no Dock icon).

## Build

With Swift Package Manager (builds the executable):

```sh
cd clients/macos
swift build -c release
```

As an app bundle with XcodeGen:

```sh
brew install xcodegen
cd clients/macos
xcodegen generate
xcodebuild -project LanDiscMenu.xcodeproj -scheme LanDiscMenu -configuration Release build CODE_SIGNING_ALLOWED=NO
```

The app is written to Xcode's build folder as `LanDisc.app`. The generated `LanDiscMenu.xcodeproj` is not committed.

Kit tests:

```sh
cd clients/ios/LanDiscKit
swift test
```
