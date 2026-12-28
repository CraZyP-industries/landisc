import Foundation
import SwiftUI
import LanDiscKit

/// App-wide state: the connected server, slots, library, apps, and boot clients.
@MainActor
final class AppModel: ObservableObject {
    @Published var savedServers: [SavedServer] = ServerStore.load()
    @Published var currentServer: SavedServer?
    @Published var client: (any LanDiscClient)?
    /// True while the app is connected to the in-memory demo server.
    @Published var isDemoMode = false

    @Published var status: ServerStatus?
    @Published var slots: [Slot] = []
    @Published var library: [LibraryImage] = []
    @Published var bootClients: [BootClient] = []
    @Published var hardware: [HardwareProfile] = []
    @Published var appCatalog = AppCatalog(entries: [], source: .libraryFallback)

    @Published var isRefreshing = false
    @Published var banner: Banner?

    struct Banner: Identifiable, Equatable {
        enum Kind { case success, error, info }
        let id = UUID()
        var kind: Kind
        var text: String
    }

    var isConnected: Bool { client != nil }

    var installSlotName: String { status?.installSlot ?? "install" }

    init() {
        // Launching with "-demo" opens Demo Mode directly (handy for screenshots and UI checks).
        if ProcessInfo.processInfo.arguments.contains("-demo") {
            Task { await startDemo() }
            return
        }
        if let id = ServerStore.lastServerID, let s = savedServers.first(where: { $0.id == id }) {
            connect(to: s, password: Keychain.password(for: s.id), announce: false)
        }
    }

    // MARK: Servers

    /// Connects to a saved or new server. Returns an error message on failure.
    @discardableResult
    func connect(urlString: String, name: String?, password: String?) async -> String? {
        guard let url = ServerAddress.normalize(urlString) else {
            return LanDiscError.invalidURL(urlString).localizedDescription
        }
        let api = LanDiscAPIClient(baseURL: url, password: password)
        do {
            let st = try await api.status()
            var list = savedServers
            let existing = list.first { $0.urlString == url.absoluteString }
            var server = existing ?? SavedServer(name: name ?? url.host ?? "LanDisc", urlString: url.absoluteString)
            if let name, !name.isEmpty { server.name = name }
            server.lastUsed = Date()
            list.removeAll { $0.id == server.id }
            list.append(server)
            savedServers = list
            ServerStore.save(list)
            ServerStore.lastServerID = server.id
            Keychain.setPassword(password, for: server.id)
            currentServer = server
            client = api
            isDemoMode = false
            status = st
            await refreshAll()
            return nil
        } catch {
            return error.localizedDescription
        }
    }

    func connect(to server: SavedServer, password: String?, announce: Bool = true) {
        Task {
            if let err = await connect(urlString: server.urlString, name: server.name, password: password), announce {
                banner = Banner(kind: .error, text: err)
            }
        }
    }

    /// Connects to the built-in simulated demo server. Makes no network calls
    /// and does not change the saved servers or the last real server used.
    func startDemo() async {
        let demo = DemoLanDiscClient()
        client = demo
        isDemoMode = true
        currentServer = SavedServer(name: DemoLanDiscClient.serverName, urlString: DemoLanDiscClient.serverAddress)
        banner = nil
        await refreshAll()
    }

    func disconnect() {
        let wasDemo = isDemoMode
        isDemoMode = false
        client = nil
        currentServer = nil
        status = nil
        slots = []
        library = []
        bootClients = []
        hardware = []
        appCatalog = AppCatalog(entries: [], source: .libraryFallback)
        // Leaving the demo keeps the last real server so it reconnects next launch.
        if !wasDemo { ServerStore.lastServerID = nil }
    }

    func forget(_ server: SavedServer) {
        savedServers.removeAll { $0.id == server.id }
        ServerStore.save(savedServers)
        Keychain.setPassword(nil, for: server.id)
        if currentServer?.id == server.id { disconnect() }
    }

    // MARK: Refresh

    func refreshAll() async {
        guard let client else { return }
        isRefreshing = true
        defer { isRefreshing = false }
        do {
            async let st = client.status()
            async let sl = client.slots()
            async let lib = client.library()
            status = try await st
            slots = try await sl
            library = try await lib
        } catch {
            banner = Banner(kind: .error, text: error.localizedDescription)
            return
        }
        bootClients = (try? await client.bootClients()) ?? []
        hardware = (try? await client.bootHardware()) ?? []
        if let cat = try? await client.appCatalog() { appCatalog = cat }
    }

    func refreshSlots() async {
        guard let client else { return }
        do { slots = try await client.slots() } catch {
            banner = Banner(kind: .error, text: error.localizedDescription)
        }
    }

    func rescanLibrary() async {
        guard let client else { return }
        do {
            try await client.rescanLibrary()
            library = try await client.library()
            banner = Banner(kind: .success, text: "Library rescanned: \(library.count) images.")
        } catch {
            banner = Banner(kind: .error, text: error.localizedDescription)
        }
    }

    // MARK: Slot actions

    func load(slot: String, image: LibraryImage) async {
        await load(slot: slot, path: image.path, title: image.displayTitle)
    }

    func load(slot: String, path: String, title: String? = nil) async {
        guard let client else { return }
        do {
            let s = try await client.load(slot: slot, image: path)
            replace(s)
            banner = Banner(kind: .success, text: "Loaded \(title ?? s.displayTitle) into \(slot).")
        } catch {
            banner = Banner(kind: .error, text: error.localizedDescription)
        }
    }

    func eject(slot: String) async {
        guard let client else { return }
        do {
            let s = try await client.eject(slot: slot)
            replace(s)
            banner = Banner(kind: .info, text: "Ejected \(slot).")
        } catch {
            banner = Banner(kind: .error, text: error.localizedDescription)
        }
    }

    func nextDisc(slot: Slot) async {
        guard let next = DiscSets.next(after: slot.image, in: library) else {
            banner = Banner(kind: .info, text: "\(slot.displayTitle) is not part of a multi-disc set.")
            return
        }
        await load(slot: slot.name, image: next)
    }

    func isMultiDisc(_ slot: Slot) -> Bool {
        !slot.image.isEmpty && DiscSets.position(of: slot.image, in: library) != nil
    }

    func discPosition(_ slot: Slot) -> String? {
        guard let p = DiscSets.position(of: slot.image, in: library) else { return nil }
        return "Disc \(p.index) of \(p.count)"
    }

    private func replace(_ s: Slot) {
        if let i = slots.firstIndex(where: { $0.name == s.name }) {
            slots[i] = s
        } else {
            slots.append(s)
        }
    }

    // MARK: Apps

    /// One-tap mount for an app. Uses the server apps API when present, otherwise
    /// matches the library and loads the disc into `slot`.
    func launch(app: AppEntry, slot: String, client mac: String?) async {
        guard let client else { return }
        if appCatalog.source == .server {
            do {
                if let result = try await client.launchApp(id: app.id, slot: slot, client: mac) {
                    await refreshSlots()
                    let where_ = result.slot ?? slot
                    banner = Banner(kind: .success, text: "Mounted \(app.title) in \(where_).")
                    return
                }
            } catch {
                banner = Banner(kind: .error, text: error.localizedDescription)
                return
            }
        }
        guard let image = AppMatcher.match(app, in: library) else {
            banner = Banner(kind: .error, text: "No library image matched \(app.title). Pick one from the Library tab.")
            return
        }
        await load(slot: slot, image: image)
    }
}
