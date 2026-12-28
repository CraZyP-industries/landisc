// swift-tools-version:5.9
// LanDiscKit: pure-Swift models and async/await API client for the LanDisc server.
import PackageDescription

let package = Package(
    name: "LanDiscKit",
    platforms: [
        .iOS(.v16),
        .macOS(.v13),
    ],
    products: [
        .library(name: "LanDiscKit", targets: ["LanDiscKit"]),
    ],
    targets: [
        .target(
            name: "LanDiscKit",
            resources: [.copy("bundled-apps.json")]
        ),
        .testTarget(name: "LanDiscKitTests", dependencies: ["LanDiscKit"]),
    ]
)
