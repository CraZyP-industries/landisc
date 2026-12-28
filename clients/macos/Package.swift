// swift-tools-version:5.9
// LanDisc menu bar controller for macOS 13+. Reuses LanDiscKit from the iOS client.
import PackageDescription

let package = Package(
    name: "LanDiscMenu",
    platforms: [
        .macOS(.v13),
    ],
    dependencies: [
        .package(path: "../ios/LanDiscKit"),
    ],
    targets: [
        .executableTarget(
            name: "LanDiscMenu",
            dependencies: [.product(name: "LanDiscKit", package: "LanDiscKit")],
            path: "Sources/LanDiscMenu"
        ),
    ]
)
