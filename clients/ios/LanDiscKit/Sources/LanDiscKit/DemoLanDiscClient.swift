import Foundation

/// A simulated LanDisc server that lives entirely in memory.
///
/// Used by the iOS app's Demo Mode so anyone (including an App Store reviewer)
/// can try every screen without a real LanDisc server on their network.
/// It never opens a network connection.
public actor DemoLanDiscClient: LanDiscClient {
    /// Name shown for the demo server in the app.
    public static let serverName = "LanDisc Demo Server"
    /// Placeholder address shown for the demo server. Nothing connects to it.
    public static let serverAddress = "demo.landisc.local"

    private var slotList: [Slot]
    private var images: [LibraryImage]
    private let apps: [AppEntry]
    private let clients: [BootClient]
    private let hardwareList: [HardwareProfile]
    private let started = Date()
    /// Counts every call, so tests can confirm Demo Mode stays in memory.
    public private(set) var callCount = 0

    public init() {
        images = Self.sampleLibrary()
        slotList = Self.sampleSlots(library: images)
        apps = Self.sampleApps(library: images)
        clients = Self.decodeList(Self.sampleClientsJSON)
        hardwareList = Self.decodeList(Self.sampleHardwareJSON)
    }

    // MARK: LanDiscClient

    public func status() async throws -> ServerStatus {
        callCount += 1
        var st = ServerStatus(
            name: Self.serverName,
            version: "0.3.0",
            uptimeSeconds: max(0, Int(Date().timeIntervalSince(started))) + 3 * 86_400 + 4 * 3_600,
            slots: slotList.count,
            images: images.count,
            services: ["http": true, "smb": true, "afp": true, "iscsi": true, "nbd": false],
            installSlot: "install"
        )
        st.cacheBytes = 1_288_490_188
        st.cacheMax = 8_589_934_592
        st.iscsiIQNPrefix = "iqn.2026-01.local.landisc"
        st.iscsiPort = 3260
        st.shares = [
            "install_smb": "//<host>/install",
            "install_afp": "/mac/install/",
            "install_iscsi": "iqn.2026-01.local.landisc:install",
            "views": "views",
            "views_mac": "views-mac",
        ]
        return st
    }

    public func library(query: String?, platform: String?) async throws -> [LibraryImage] {
        callCount += 1
        let q = (query ?? "").lowercased()
        let p = (platform ?? "").lowercased()
        return images.filter { img in
            if !q.isEmpty && !(img.path.lowercased().contains(q) || img.label.lowercased().contains(q)) { return false }
            if !p.isEmpty && (img.platform ?? "").lowercased() != p { return false }
            return true
        }
    }

    public func rescanLibrary() async throws {
        callCount += 1
    }

    public func slots() async throws -> [Slot] {
        callCount += 1
        return sortedSlots()
    }

    public func slot(_ name: String) async throws -> Slot {
        callCount += 1
        return slotList[try index(of: name)]
    }

    @discardableResult
    public func load(slot name: String, image: String) async throws -> Slot {
        callCount += 1
        return try loadLocked(slot: name, image: image, by: "api")
    }

    @discardableResult
    public func eject(slot name: String) async throws -> Slot {
        callCount += 1
        let i = try index(of: name)
        slotList[i].image = ""
        slotList[i].label = nil
        slotList[i].format = nil
        slotList[i].state = "empty"
        slotList[i].loadedAt = nil
        slotList[i].loadedBy = nil
        slotList[i].lastError = nil
        slotList[i].generation += 1
        return slotList[i]
    }

    public func bootClients() async throws -> [BootClient] {
        callCount += 1
        return clients
    }

    public func bootHardware() async throws -> [HardwareProfile] {
        callCount += 1
        return hardwareList
    }

    public func appCatalog(bundled: [AppEntry]) async throws -> AppCatalog {
        callCount += 1
        return AppCatalog(entries: apps, source: .server)
    }

    /// Mounts the disc matched to an app, like `POST /api/v1/apps/launch`.
    public func launchApp(id: String, slot: String, client: String?) async throws -> AppLaunchResult? {
        callCount += 1
        guard let app = apps.first(where: { $0.id == id }) ?? apps.first(where: { $0.title == id }) else {
            throw LanDiscError.server(status: 404, code: "no_match",
                                      message: "No demo app matched \(id).")
        }
        guard let image = AppMatcher.match(app, in: images) else {
            throw LanDiscError.server(status: 404, code: "no_match",
                                      message: "No disc matched \(app.title). Pick one from the Library tab.")
        }
        let target = slot.isEmpty ? "disc1" : slot
        let s = try loadLocked(slot: target, image: image.path, by: "apps")
        return AppLaunchResult(slot: s.name, image: image.path, message: "Mounted \(app.title) in \(s.name).")
    }

    // MARK: Internals

    private func sortedSlots() -> [Slot] {
        slotList.sorted { a, b in
            if a.isInstall != b.isInstall { return !a.isInstall }
            if a.number != b.number { return a.number < b.number }
            return a.name < b.name
        }
    }

    private func index(of name: String) throws -> Int {
        let key = name.lowercased()
        if let i = slotList.firstIndex(where: { $0.name.lowercased() == key }) { return i }
        if let n = Int(key), let i = slotList.firstIndex(where: { $0.number == n && !$0.isInstall }) { return i }
        throw LanDiscError.server(status: 404, code: "slot_not_found", message: "No slot named \(name).")
    }

    private func resolve(_ ref: String) -> LibraryImage? {
        if ref.hasPrefix("#"), let n = Int(ref.dropFirst()) {
            return images.first { $0.index == n }
        }
        if let hit = images.first(where: { $0.path == ref }) { return hit }
        if let hit = images.first(where: { $0.path.lowercased() == ref.lowercased() }) { return hit }
        let base = (ref as NSString).lastPathComponent.lowercased()
        return images.first { $0.fileName.lowercased() == base }
    }

    private func loadLocked(slot name: String, image ref: String, by actor: String) throws -> Slot {
        let i = try index(of: name)
        guard let img = resolve(ref) else {
            slotList[i].lastError = "No library image matched \(ref)."
            throw LanDiscError.server(status: 404, code: "image_not_found", message: "No library image matched \(ref).")
        }
        if img.isFloppy {
            let msg = "\(img.path) is a floppy image (\(img.format)), not an optical disc, so it cannot be loaded into CD-ROM slot \(slotList[i].name); download it as a file instead (for example over HTTP, SMB or AFP)"
            slotList[i].lastError = msg
            throw LanDiscError.server(status: 400, code: "not_optical", message: msg)
        }
        slotList[i].image = img.path
        slotList[i].label = img.label.isEmpty ? nil : img.label
        slotList[i].format = img.format
        slotList[i].state = "ready"
        slotList[i].loadedAt = Date()
        slotList[i].loadedBy = actor
        slotList[i].lastError = nil
        slotList[i].generation += 1
        return slotList[i]
    }

    // MARK: Sample data

    static func sampleLibrary() -> [LibraryImage] {
        let mb: Int64 = 1_048_576
        let items: [(String, String, String, Int64, String?, Bool)] = [
            // path, label, format, size, platform, mac
            ("pc/Myst (USA).iso", "Myst (USA)", "iso9660", 612 * mb, "dos", false),
            ("pc/Riven (USA) (Disc 1).iso", "Riven Disc 1", "iso9660", 648 * mb, "win95", false),
            ("pc/Riven (USA) (Disc 2).iso", "Riven Disc 2", "iso9660", 655 * mb, "win95", false),
            ("pc/Riven (USA) (Disc 3).iso", "Riven Disc 3", "iso9660", 641 * mb, "win95", false),
            ("pc/Riven (USA) (Disc 4).iso", "Riven Disc 4", "iso9660", 650 * mb, "win95", false),
            ("pc/Riven (USA) (Disc 5).iso", "Riven Disc 5", "iso9660", 612 * mb, "win95", false),
            ("pc/Duke Nukem 3D Atomic Edition.cue", "DUKE3D", "cue", 688 * mb, "dos", false),
            ("mac/Marathon 2 - Durandal.iso", "Marathon 2", "hfs", 412 * mb, "mac", true),
            ("pc/Oregon Trail II.iso", "OREGON TRAIL II", "iso9660", 524 * mb, "win95", false),
            ("install/Windows 98 SE.iso", "WIN98", "iso9660", 640 * mb, "win98", false),
            ("floppy/Oregon Trail (Floppy).img", "OREGON", "fat-floppy", 1_474_560, "dos", false),
        ]
        return items.enumerated().map { i, it in
            LibraryImage(index: i + 1, path: it.0, size: it.3, format: it.2, label: it.1, platform: it.4, mac: it.5)
        }
    }

    static func sampleSlots(library: [LibraryImage]) -> [Slot] {
        func loaded(_ name: String, _ number: Int, _ path: String) -> Slot {
            let img = library.first { $0.path == path }
            var s = Slot(name: name, number: number, image: path, generation: 1, state: "ready",
                         label: img?.label, format: img?.format)
            s.loadedAt = Date().addingTimeInterval(-3_600)
            s.loadedBy = "web"
            return s
        }
        return [
            loaded("disc1", 1, "pc/Myst (USA).iso"),
            Slot(name: "disc2", number: 2),
            loaded("install", 0, "install/Windows 98 SE.iso"),
        ]
    }

    static func sampleApps(library: [LibraryImage]) -> [AppEntry] {
        func path(_ p: String) -> String? { library.first { $0.path == p }?.path }
        return [
            AppEntry(id: "demo-myst", title: "Myst", osFamilies: ["dos", "win31", "win95"], category: "game",
                     executables: ["myst.exe"], volumeLabels: ["Myst (USA)"],
                     notes: "Keep the Myst disc mounted while playing.",
                     matchedImage: path("pc/Myst (USA).iso")),
            AppEntry(id: "demo-riven", title: "Riven: The Sequel to Myst", osFamilies: ["win95", "mac-classic"],
                     category: "game", executables: ["riven.exe"], volumeLabels: ["Riven Disc 1"], discCount: 5,
                     notes: "Five discs, one per age. Use Next Disc when the game asks for the next one.",
                     matchedImage: path("pc/Riven (USA) (Disc 1).iso")),
            AppEntry(id: "demo-duke3d", title: "Duke Nukem 3D (Atomic Edition)", osFamilies: ["dos"], category: "game",
                     executables: ["duke3d.exe"], volumeLabels: ["DUKE3D"],
                     notes: "Atomic Edition checks for the CD.",
                     matchedImage: path("pc/Duke Nukem 3D Atomic Edition.cue")),
            AppEntry(id: "demo-marathon2", title: "Marathon 2: Durandal (Mac)", osFamilies: ["mac-classic"],
                     category: "game", executables: ["Marathon 2"], volumeLabels: ["Marathon 2"],
                     matchedImage: path("mac/Marathon 2 - Durandal.iso")),
            AppEntry(id: "demo-oregon-trail", title: "The Oregon Trail II", osFamilies: ["win95"], category: "game",
                     executables: ["oregon32.exe"], volumeLabels: ["OREGON TRAIL II"],
                     matchedImage: path("pc/Oregon Trail II.iso")),
            AppEntry(id: "demo-win98", title: "Windows 98 Second Edition (install)", osFamilies: ["win98"],
                     category: "os", volumeLabels: ["WIN98"],
                     notes: "Mounts the installer in the install slot.",
                     matchedImage: path("install/Windows 98 SE.iso")),
        ]
    }

    static let sampleClientsJSON = """
    [
      {"mac": "00:0c:29:4d:65:01", "label": "486 DX2 (DOS 6.22)", "arch": "x86", "platform": "pc",
       "os_family": "dos", "pinned": true, "recommended_installer": "install/Windows 98 SE.iso"},
      {"mac": "00:05:02:7a:1b:9c", "manufacturer": "Apple", "product": "Power Macintosh G3", "arch": "ppc",
       "platform": "mac", "os_family": "mac-classic", "pinned": false,
       "lookup": {"name": "Power Macintosh G3", "era": "1997-1999", "os_families": ["mac-classic"]}}
    ]
    """

    static let sampleHardwareJSON = """
    [
      {"id": "demo-486", "name": "486 DX2", "manufacturer": "Generic PC", "arch": "x86", "platform": "pc",
       "era": "1992-1995", "os_families": ["dos", "win31"]},
      {"id": "demo-pentium", "name": "Pentium MMX", "manufacturer": "Generic PC", "arch": "x86", "platform": "pc",
       "era": "1997-1999", "os_families": ["dos", "win95", "win98"]},
      {"id": "demo-g3", "name": "Power Macintosh G3", "manufacturer": "Apple", "arch": "ppc", "platform": "mac",
       "era": "1997-1999", "os_families": ["mac-classic"], "mac_era": "old-world"}
    ]
    """

    static func decodeList<T: Decodable>(_ json: String) -> [T] {
        (try? JSONDecoder().decode([T].self, from: Data(json.utf8))) ?? []
    }
}
