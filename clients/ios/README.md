# LanDisc for iPhone and iPad

A native SwiftUI controller for LanDisc (iOS 16 and later). It finds your LanDisc server on the LAN, shows every slot, and swaps, ejects, or steps through multi-disc sets with one tap.

## What's inside

| Path | What it is |
|---|---|
| `LanDiscKit/` | Swift package with the models, the async/await `LanDiscAPIClient`, the in-memory `DemoLanDiscClient`, multi-disc and app matching helpers, a bundled app catalog, and XCTest unit tests |
| `LanDisc/` | The SwiftUI app, generated from `LanDisc/project.yml` with [XcodeGen](https://github.com/yonaskolb/XcodeGen) |
| `LanDisc/Resources/Info.plist` | Includes `NSLocalNetworkUsageDescription`, `NSBonjourServices` (`_landisc._tcp`, `_http._tcp`), and `NSAllowsLocalNetworking` so LAN discovery and plain HTTP on your LAN work |
| `LanDisc/Resources/PrivacyInfo.xcprivacy` | Privacy manifest: no tracking and no collected data (App Privacy: Data Not Collected). Declares `UserDefaults` use with reason `CA92.1` for the saved server list |

## Features

- **Demo Mode:** Tap **Try Demo Server** on the Connect screen to use a simulated LanDisc server that runs entirely on the device, with no network calls. It starts with `disc1` loaded with *Myst (USA)*, `disc2` empty, and `install` holding *Windows 98 SE*, plus a sample library (the five *Riven* discs, *Duke Nukem 3D*, *Marathon 2*, *The Oregon Trail II*, and a floppy image that shows the non-optical guard) and sample app catalog entries. A small **Demo Mode** banner stays visible, and **Use Real Server** leaves the demo. This lets anyone, including an App Store reviewer, try every screen without a LanDisc server on their network.
- **Connect:** Bonjour discovery with `NWBrowser`, manual host/URL entry (defaults to `http` port 8080), optional password (HTTP Basic, checked by the server), and a saved server list in `UserDefaults`. Passwords are stored in the Keychain.
- **Discs:** One card per slot (`disc1`…`discN`, `install`) with the loaded image, volume label, format badge, and **Swap**, **Next Disc**, and **Eject** buttons. Next Disc follows names like `Riven CD2` or `Monkey4 CD1` and wraps back to disc 1.
- **Library:** Search by title, label, or path. Filter by CD/DVD, floppy, Mac, or platform folder. Tap an image to open **Load into Slot…**. Pull to refresh, or rescan from the menu.
- **Apps:** One-tap mount for retro apps and games that need their disc. Uses `GET /api/v1/apps/catalog` and `POST /api/v1/apps/launch` when the server has them. On v0.2.1 it falls back to the built-in list, matches your library by volume label or title, and offers a library search when nothing matches.
- **Boot & Clients:** Server status (version, uptime, services, cache), retro clients the server has seen (MAC, detected hardware, recommended installer with a **Load installer** button for the install slot), and the hardware catalog.

## API used

- `GET /api/v1/status`
- `GET /api/v1/library`, `POST /api/v1/library/rescan`
- `GET /api/v1/slots`
- `POST /api/v1/slots/<slot>/load` with `{"image": "<library path>"}`
- `POST /api/v1/slots/<slot>/eject`
- `GET /api/v1/boot/clients`, `GET /api/v1/boot/hardware`
- `GET /api/v1/apps/catalog`, `POST /api/v1/apps/launch` (optional, with fallback)

## Build in Xcode

1. Install XcodeGen if you don't have it: `brew install xcodegen`
2. Generate the project:

   ```sh
   cd clients/ios/LanDisc
   xcodegen generate
   open LanDisc.xcodeproj
   ```

3. Pick an iPhone or iPad simulator and press Run.

The generated `LanDisc.xcodeproj` is not committed. Regenerate it after changing `project.yml`.

Run the package tests on a Mac:

```sh
cd clients/ios/LanDiscKit
swift test
```

Or build for the simulator from the command line:

```sh
cd clients/ios/LanDisc
xcodegen generate
xcodebuild -project LanDisc.xcodeproj -scheme LanDisc -destination 'generic/platform=iOS Simulator' build CODE_SIGNING_ALLOWED=NO
```

## Put it on your iPhone

**Sideload with Xcode (free Apple ID works):**

1. Open `LanDisc.xcodeproj` and select the **LanDisc** target, then **Signing & Capabilities**.
2. Choose your Team. The bundle ID is `com.crazypindustries.landisc`.
3. Connect your iPhone, pick it as the run destination, and press Run.
4. On the phone, trust the developer under **Settings › General › VPN & Device Management**.
5. The first time the app looks for servers, tap **Allow** for Local Network access. If you said no, turn it back on under **Settings › Privacy & Security › Local Network**.

With a free Apple ID the app stops opening after 7 days. Run it again from Xcode to refresh it.

**TestFlight:**

1. You need a paid Apple Developer Program membership.
2. In Xcode, set your Team and a unique bundle ID, then choose **Product › Archive**.
3. In the Organizer, choose **Distribute App › App Store Connect › Upload**.
4. In App Store Connect, add testers under TestFlight. Internal testers get the build after processing.

Do not commit signing certificates, provisioning profiles, or `xcuserdata`.
