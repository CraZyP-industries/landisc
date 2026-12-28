import Foundation

/// The LanDisc operations the controller apps use. `LanDiscAPIClient` talks to a
/// real server over HTTP; `DemoLanDiscClient` simulates one in memory.
public protocol LanDiscClient: Sendable {
    func status() async throws -> ServerStatus
    func library(query: String?, platform: String?) async throws -> [LibraryImage]
    func rescanLibrary() async throws
    func slots() async throws -> [Slot]
    func slot(_ name: String) async throws -> Slot
    @discardableResult
    func load(slot: String, image: String) async throws -> Slot
    @discardableResult
    func eject(slot: String) async throws -> Slot
    func bootClients() async throws -> [BootClient]
    func bootHardware() async throws -> [HardwareProfile]
    func appCatalog(bundled: [AppEntry]) async throws -> AppCatalog
    func launchApp(id: String, slot: String, client: String?) async throws -> AppLaunchResult?
}

extension LanDiscClient {
    public func library() async throws -> [LibraryImage] {
        try await library(query: nil, platform: nil)
    }

    public func appCatalog() async throws -> AppCatalog {
        try await appCatalog(bundled: BundledAppCatalog.entries)
    }
}

extension LanDiscAPIClient: LanDiscClient {}
