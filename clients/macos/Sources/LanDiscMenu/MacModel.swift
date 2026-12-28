import Foundation
import AppKit
import LanDiscKit

/// Library filters for the macOS controller.
enum MacLibraryFilter: String, CaseIterable, Identifiable {
    case all = "All"
    case optical = "CD / DVD"
    case floppy = "Floppy"
    case apple = "Apple II / Nibble / Flux"
    case mac = "Mac"

    var id: String { rawValue }

    private static let nibbleFlux: Set<String> = [
        "nib", "nb2", "woz", "a2r", "hfe", "scp", "mfm", "dfi", "ufi", "g64", "ipf", "nbz",
    ]
    private static let appleFormats: Set<String> = ["do", "po", "2mg", "d13"]

    static func isAppleOrNibbleOrFlux(_ img: LibraryImage) -> Bool {
        let ext = img.fileExtension
        if nibbleFlux.contains(ext) || appleFormats.contains(ext) { return true }
        let fmt = img.format.lowercased()
        if fmt.contains("apple2") || fmt.contains("nibble") || fmt.contains("flux") || fmt.contains("woz") { return true }
        if ext == "dsk" && (img.size == 143_360 || img.size == 143_488) { return true }
        if let p = img.platform?.lowercased(), p.contains("apple2") || p.contains("apple-ii") { return true }
        if img.path.lowercased().hasPrefix("apple2/") || img.path.lowercased().contains("/apple2/") { return true }
        return false
    }

    func matches(_ img: LibraryImage) -> Bool {
        switch self {
        case .all: return true
        case .optical: return !img.isFloppy && !Self.isAppleOrNibbleOrFlux(img) && !isHardDisk(img)
        case .floppy: return img.isFloppy && !Self.isAppleOrNibbleOrFlux(img)
        case .apple: return Self.isAppleOrNibbleOrFlux(img)
        case .mac: return img.mac || img.platform?.lowercased() == "mac" || ["toast", "dc42", "image", "hfv", "smi"].contains(img.fileExtension)
        }
    }

    private func isHardDisk(_ img: LibraryImage) -> Bool {
        ["hdv", "hdf", "vhd"].contains(img.fileExtension)
    }
}

@MainActor
final class MacModel: ObservableObject {
    @Published var savedServers: [SavedServer] = ServerStore.load()
    @Published var currentServer: SavedServer?
    @Published var client: LanDiscAPIClient?
    @Published var status: ServerStatus?
    @Published var slots: [Slot] = []
    @Published var library: [LibraryImage] = []
    @Published var appCatalog = AppCatalog(entries: [], source: .libraryFallback)
    @Published var isRefreshing = false
    @Published var message: String?
    @Published var messageIsError = false
    @Published var mountedOnMac: [String: String] = [:]   // slot -> mounted image path

    let bonjour = BonjourDiscovery()

    var isConnected: Bool { client != nil && status != nil }

    init() {
        if let id = ServerStore.lastServerID, let s = savedServers.first(where: { $0.id == id }) {
            Task { await connect(urlString: s.urlString, name: s.name, password: Keychain.password(for: s.id)) }
        }
    }

    func note(_ text: String, error: Bool = false) {
        message = text
        messageIsError = error
    }

    // MARK: Servers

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
            status = st
            note("Connected to \(server.name).")
            await refreshAll()
            return nil
        } catch {
            return error.localizedDescription
        }
    }

    func disconnect() {
        client = nil
        currentServer = nil
        status = nil
        slots = []
        library = []
        ServerStore.lastServerID = nil
        note("Disconnected.")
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
            status = nil
            note(error.localizedDescription, error: true)
            return
        }
        if let cat = try? await client.appCatalog() { appCatalog = cat }
    }

    // MARK: Slot actions

    func load(slot: String, image: LibraryImage) async {
        guard let client else { return }
        do {
            _ = try await client.load(slot: slot, image: image.path)
            note("Loaded \(image.displayTitle) into \(slot).")
            await refreshSlots()
        } catch {
            note(error.localizedDescription, error: true)
        }
    }

    func eject(slot: String) async {
        guard let client else { return }
        do {
            _ = try await client.eject(slot: slot)
            note("Ejected \(slot).")
            await refreshSlots()
        } catch {
            note(error.localizedDescription, error: true)
        }
    }

    func refreshSlots() async {
        guard let client else { return }
        if let sl = try? await client.slots() { slots = sl }
        if let st = try? await client.status() { status = st }
    }

    func nextDisc(slot: Slot) async {
        guard let next = DiscSets.next(after: slot.image, in: library) else {
            note("\(slot.displayTitle) is not part of a multi-disc set.")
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

    /// One-tap mount for an app. Uses the server apps API when present, otherwise matches the library.
    func launch(app: AppEntry, slot: String) async {
        guard let client else { return }
        if appCatalog.source == .server {
            do {
                if let result = try await client.launchApp(id: app.id, slot: slot, client: nil) {
                    await refreshSlots()
                    note("Mounted \(app.title) in \(result.slot ?? slot).")
                    return
                }
            } catch {
                note(error.localizedDescription, error: true)
                return
            }
        }
        guard let image = AppMatcher.match(app, in: library) else {
            note("No library image matched \(app.title).", error: true)
            return
        }
        await load(slot: slot, image: image)
    }

    // MARK: Mount on this Mac

    /// Raw image URL on the server. `/images/` is served with HTTP Range support.
    func imageURL(for path: String) -> URL? {
        guard let base = client?.baseURL else { return nil }
        var url = base
        for part in ["images"] + path.split(separator: "/").map(String.init) {
            url.appendPathComponent(part)
        }
        return url
    }

    /// Downloads the slot's image over HTTP and attaches it with hdiutil.
    func mountOnThisMac(slot: Slot) async {
        guard !slot.image.isEmpty else {
            note("\(slot.name) is empty.", error: true)
            return
        }
        guard let remote = imageURL(for: slot.image) else { return }
        note("Downloading \((slot.image as NSString).lastPathComponent)...")
        do {
            let (tmp, response) = try await URLSession.shared.download(from: remote)
            if let http = response as? HTTPURLResponse, http.statusCode != 200 {
                try? FileManager.default.removeItem(at: tmp)
                if http.statusCode == 404 {
                    note("The server did not serve the raw image (HTTP 404). Turn on raw image downloads, or open the slot share instead.", error: true)
                } else {
                    note("Download failed (HTTP \(http.statusCode)).", error: true)
                }
                return
            }
            let dir = FileManager.default.temporaryDirectory.appendingPathComponent("LanDiscMounts", isDirectory: true)
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            let dest = dir.appendingPathComponent((slot.image as NSString).lastPathComponent)
            try? FileManager.default.removeItem(at: dest)
            try FileManager.default.moveItem(at: tmp, to: dest)
            let out = try await Self.run("/usr/bin/hdiutil", ["attach", dest.path])
            if out.status == 0 {
                mountedOnMac[slot.name] = dest.path
                note("Mounted \(dest.lastPathComponent) on this Mac.")
            } else {
                note("hdiutil could not attach \(dest.lastPathComponent): \(out.text)", error: true)
            }
        } catch {
            note(error.localizedDescription, error: true)
        }
    }

    /// Opens the slot's SMB share in the Finder.
    func openShare(slot: Slot) {
        guard let host = client?.baseURL.host else { return }
        let share = slot.name
        if let url = URL(string: "smb://\(host)/\(share)") {
            NSWorkspace.shared.open(url)
        }
    }

    static func run(_ tool: String, _ args: [String]) async throws -> (status: Int32, text: String) {
        try await withCheckedThrowingContinuation { cont in
            let p = Process()
            p.executableURL = URL(fileURLWithPath: tool)
            p.arguments = args
            let pipe = Pipe()
            p.standardOutput = pipe
            p.standardError = pipe
            p.terminationHandler = { proc in
                let data = pipe.fileHandleForReading.readDataToEndOfFile()
                let text = String(data: data, encoding: .utf8) ?? ""
                cont.resume(returning: (proc.terminationStatus, text.trimmingCharacters(in: .whitespacesAndNewlines)))
            }
            do { try p.run() } catch { cont.resume(throwing: error) }
        }
    }
}
