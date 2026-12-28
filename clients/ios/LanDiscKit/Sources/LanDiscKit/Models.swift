import Foundation

// MARK: - Status

/// `GET /api/v1/status`
public struct ServerStatus: Codable, Hashable, Sendable {
    public var name: String
    public var version: String
    public var uptimeSeconds: Int
    public var slots: Int
    public var images: Int
    public var services: [String: Bool]
    public var cacheBytes: Int64?
    public var cacheMax: Int64?
    public var installSlot: String?
    public var iscsiIQNPrefix: String?
    public var iscsiPort: Int?
    public var shares: [String: String]?

    enum CodingKeys: String, CodingKey {
        case name, version, slots, images, services, shares
        case uptimeSeconds = "uptime_seconds"
        case cacheBytes = "cache_bytes"
        case cacheMax = "cache_max"
        case installSlot = "install_slot"
        case iscsiIQNPrefix = "iscsi_iqn_prefix"
        case iscsiPort = "iscsi_port"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? "LanDisc"
        version = try c.decodeIfPresent(String.self, forKey: .version) ?? "unknown"
        uptimeSeconds = try c.decodeIfPresent(Int.self, forKey: .uptimeSeconds) ?? 0
        slots = try c.decodeIfPresent(Int.self, forKey: .slots) ?? 0
        images = try c.decodeIfPresent(Int.self, forKey: .images) ?? 0
        services = try c.decodeIfPresent([String: Bool].self, forKey: .services) ?? [:]
        cacheBytes = try c.decodeIfPresent(Int64.self, forKey: .cacheBytes)
        cacheMax = try c.decodeIfPresent(Int64.self, forKey: .cacheMax)
        installSlot = try c.decodeIfPresent(String.self, forKey: .installSlot)
        iscsiIQNPrefix = try c.decodeIfPresent(String.self, forKey: .iscsiIQNPrefix)
        iscsiPort = try c.decodeIfPresent(Int.self, forKey: .iscsiPort)
        shares = try c.decodeIfPresent([String: String].self, forKey: .shares)
    }

    public init(name: String = "LanDisc", version: String, uptimeSeconds: Int = 0, slots: Int = 0,
                images: Int = 0, services: [String: Bool] = [:], installSlot: String? = nil) {
        self.name = name
        self.version = version
        self.uptimeSeconds = uptimeSeconds
        self.slots = slots
        self.images = images
        self.services = services
        self.installSlot = installSlot
    }
}

// MARK: - Library

/// One entry from `GET /api/v1/library`.
public struct LibraryImage: Codable, Hashable, Identifiable, Sendable {
    public var index: Int
    public var path: String
    public var size: Int64
    public var modified: Date?
    public var format: String
    public var label: String
    public var platform: String?
    public var mac: Bool

    public var id: String { path }

    /// File name without directories.
    public var fileName: String { (path as NSString).lastPathComponent }

    /// Friendly title: the volume label when present, otherwise the file name without extension.
    public var displayTitle: String {
        if !label.isEmpty { return label }
        return (fileName as NSString).deletingPathExtension
    }

    /// Lower-case file extension (iso, cue, bin, dmg, img, ...).
    public var fileExtension: String { (fileName as NSString).pathExtension.lowercased() }

    public var isFloppy: Bool { MediaKind.classify(path: path, format: format, size: size) == .floppy }

    enum CodingKeys: String, CodingKey {
        case index, path, size, format, label, platform, mac
        case modified = "mtime"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        index = try c.decodeIfPresent(Int.self, forKey: .index) ?? 0
        path = try c.decode(String.self, forKey: .path)
        size = try c.decodeIfPresent(Int64.self, forKey: .size) ?? 0
        modified = try c.decodeIfPresent(Date.self, forKey: .modified)
        format = try c.decodeIfPresent(String.self, forKey: .format) ?? ""
        label = try c.decodeIfPresent(String.self, forKey: .label) ?? ""
        platform = try c.decodeIfPresent(String.self, forKey: .platform)
        mac = try c.decodeIfPresent(Bool.self, forKey: .mac) ?? false
    }

    public init(index: Int = 0, path: String, size: Int64 = 0, format: String = "iso9660",
                label: String = "", platform: String? = nil, mac: Bool = false) {
        self.index = index
        self.path = path
        self.size = size
        self.format = format
        self.label = label
        self.platform = platform
        self.mac = mac
    }
}

/// Coarse media grouping used by the Library filters.
public enum MediaKind: String, CaseIterable, Sendable {
    case cd = "CD / DVD"
    case floppy = "Floppy"
    case mac = "Mac"

    static let floppyExtensions: Set<String> = ["img", "ima", "vfd", "flp", "dsk", "image"]
    static let floppySizes: Set<Int64> = [
        163_840, 184_320, 327_680, 368_640, 737_280, 819_200,
        1_228_800, 1_474_560, 1_638_400, 1_720_320, 2_949_120,
        409_600, 819_200,
    ]

    public static func classify(path: String, format: String, size: Int64) -> MediaKind {
        let ext = (path as NSString).pathExtension.lowercased()
        let fmt = format.lowercased()
        if floppyExtensions.contains(ext) || fmt.contains("floppy") || fmt.contains("fat12") {
            return .floppy
        }
        if floppySizes.contains(size) && ext != "iso" && ext != "cue" && ext != "bin" && ext != "dmg" && ext != "toast" {
            return .floppy
        }
        return .cd
    }
}

// MARK: - Slots

/// One slot from `GET /api/v1/slots`.
public struct Slot: Codable, Hashable, Identifiable, Sendable {
    public var name: String
    public var number: Int
    public var image: String
    public var generation: UInt64
    public var state: String
    public var loadedAt: Date?
    public var loadedBy: String?
    public var label: String?
    public var format: String?
    public var lastError: String?

    public var id: String { name }
    public var isEmpty: Bool { image.isEmpty }
    public var isInstall: Bool { name.lowercased().hasPrefix("install") }

    /// Title to show on the slot card.
    public var displayTitle: String {
        if image.isEmpty { return "Empty" }
        if let label, !label.isEmpty { return label }
        return ((image as NSString).lastPathComponent as NSString).deletingPathExtension
    }

    enum CodingKeys: String, CodingKey {
        case name, number, image, generation, state, label, format
        case loadedAt = "loaded_at"
        case loadedBy = "loaded_by"
        case lastError = "last_error"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decode(String.self, forKey: .name)
        number = try c.decodeIfPresent(Int.self, forKey: .number) ?? 0
        image = try c.decodeIfPresent(String.self, forKey: .image) ?? ""
        generation = try c.decodeIfPresent(UInt64.self, forKey: .generation) ?? 0
        state = try c.decodeIfPresent(String.self, forKey: .state) ?? (image.isEmpty ? "empty" : "ready")
        loadedAt = try c.decodeIfPresent(Date.self, forKey: .loadedAt)
        loadedBy = try c.decodeIfPresent(String.self, forKey: .loadedBy)
        label = try c.decodeIfPresent(String.self, forKey: .label)
        format = try c.decodeIfPresent(String.self, forKey: .format)
        lastError = try c.decodeIfPresent(String.self, forKey: .lastError)
    }

    public init(name: String, number: Int = 0, image: String = "", generation: UInt64 = 0,
                state: String = "empty", label: String? = nil, format: String? = nil) {
        self.name = name
        self.number = number
        self.image = image
        self.generation = generation
        self.state = state
        self.label = label
        self.format = format
    }
}

// MARK: - Boot clients and hardware

public struct LookupResult: Codable, Hashable, Sendable {
    public var name: String
    public var era: String?
    public var osFamilies: [String]?

    enum CodingKeys: String, CodingKey {
        case name, era
        case osFamilies = "os_families"
    }
}

public struct HardwareProfile: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var manufacturer: String?
    public var products: [String]?
    public var arch: String?
    public var platform: String?
    public var era: String?
    public var osFamilies: [String]?
    public var macEra: String?

    enum CodingKeys: String, CodingKey {
        case id, name, manufacturer, products, arch, platform, era
        case osFamilies = "os_families"
        case macEra = "mac_era"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? name
        manufacturer = try c.decodeIfPresent(String.self, forKey: .manufacturer)
        products = try c.decodeIfPresent([String].self, forKey: .products)
        arch = try c.decodeIfPresent(String.self, forKey: .arch)
        platform = try c.decodeIfPresent(String.self, forKey: .platform)
        era = try c.decodeIfPresent(String.self, forKey: .era)
        osFamilies = try c.decodeIfPresent([String].self, forKey: .osFamilies)
        macEra = try c.decodeIfPresent(String.self, forKey: .macEra)
    }
}

/// One row from `GET /api/v1/boot/clients`.
public struct BootClient: Codable, Hashable, Identifiable, Sendable {
    public var mac: String
    public var manufacturer: String?
    public var product: String?
    public var arch: String?
    public var platform: String?
    public var lastSeen: Date?
    public var matchedRule: String?
    public var lookup: LookupResult?
    public var label: String?
    public var osFamily: String?
    public var recommendedImage: String?
    public var pinned: Bool
    public var profile: HardwareProfile?
    public var recommendedInstaller: String?

    public var id: String { mac }

    /// Best human name: pinned label, matched profile, lookup name, SMBIOS product, or the MAC.
    public var displayName: String {
        if let label, !label.isEmpty { return label }
        if let profile, !profile.name.isEmpty { return profile.name }
        if let lookup, !lookup.name.isEmpty { return lookup.name }
        let parts = [manufacturer, product].compactMap { $0 }.filter { !$0.isEmpty }
        if !parts.isEmpty { return parts.joined(separator: " ") }
        return mac
    }

    /// Installer to offer: the server recommendation first, then a pinned image.
    public var installer: String? {
        if let r = recommendedInstaller, !r.isEmpty { return r }
        if let r = recommendedImage, !r.isEmpty { return r }
        return nil
    }

    enum CodingKeys: String, CodingKey {
        case mac, manufacturer, product, arch, platform, lookup, label, pinned, profile
        case lastSeen = "last_seen"
        case matchedRule = "matched_rule"
        case osFamily = "os_family"
        case recommendedImage = "recommended_image"
        case recommendedInstaller = "recommended_installer"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        mac = try c.decodeIfPresent(String.self, forKey: .mac) ?? ""
        manufacturer = try c.decodeIfPresent(String.self, forKey: .manufacturer)
        product = try c.decodeIfPresent(String.self, forKey: .product)
        arch = try c.decodeIfPresent(String.self, forKey: .arch)
        platform = try c.decodeIfPresent(String.self, forKey: .platform)
        lastSeen = try c.decodeIfPresent(Date.self, forKey: .lastSeen)
        matchedRule = try c.decodeIfPresent(String.self, forKey: .matchedRule)
        lookup = try c.decodeIfPresent(LookupResult.self, forKey: .lookup)
        label = try c.decodeIfPresent(String.self, forKey: .label)
        osFamily = try c.decodeIfPresent(String.self, forKey: .osFamily)
        recommendedImage = try c.decodeIfPresent(String.self, forKey: .recommendedImage)
        pinned = try c.decodeIfPresent(Bool.self, forKey: .pinned) ?? false
        profile = try c.decodeIfPresent(HardwareProfile.self, forKey: .profile)
        recommendedInstaller = try c.decodeIfPresent(String.self, forKey: .recommendedInstaller)
    }
}

// MARK: - Apps catalog

/// One retro app or game that wants its disc present. Decoded leniently so the
/// app keeps working if the server-side catalog shape changes.
public struct AppEntry: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var title: String
    public var osFamilies: [String]
    public var category: String?
    public var executables: [String]
    public var volumeLabels: [String]
    public var discCount: Int
    public var requiresCDAudio: Bool
    public var notes: String?
    /// Library image the server already matched, if it reports one.
    public var matchedImage: String?
    /// Client this entry belongs to, if the server scopes entries per client.
    public var client: String?

    enum CodingKeys: String, CodingKey {
        case id, title, name, category, executables, notes, client, mac, slot
        case osFamilies = "os_families"
        case os = "os"
        case volumeLabels = "volume_labels"
        case discCount = "disc_count"
        case requiresCDAudio = "requires_cd_audio"
        case matchedImage = "matched_image"
        case image, libraryImage = "library_image"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let t = try c.decodeIfPresent(String.self, forKey: .title)
            ?? c.decodeIfPresent(String.self, forKey: .name) ?? ""
        title = t
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? t
        osFamilies = try c.decodeIfPresent([String].self, forKey: .osFamilies)
            ?? c.decodeIfPresent([String].self, forKey: .os) ?? []
        category = try c.decodeIfPresent(String.self, forKey: .category)
        executables = try c.decodeIfPresent([String].self, forKey: .executables) ?? []
        volumeLabels = try c.decodeIfPresent([String].self, forKey: .volumeLabels) ?? []
        discCount = try c.decodeIfPresent(Int.self, forKey: .discCount) ?? 1
        requiresCDAudio = try c.decodeIfPresent(Bool.self, forKey: .requiresCDAudio) ?? false
        notes = try c.decodeIfPresent(String.self, forKey: .notes)
        matchedImage = try c.decodeIfPresent(String.self, forKey: .matchedImage)
            ?? c.decodeIfPresent(String.self, forKey: .image)
            ?? c.decodeIfPresent(String.self, forKey: .libraryImage)
        client = try c.decodeIfPresent(String.self, forKey: .client)
            ?? c.decodeIfPresent(String.self, forKey: .mac)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encode(title, forKey: .title)
        try c.encode(osFamilies, forKey: .osFamilies)
        try c.encodeIfPresent(category, forKey: .category)
        try c.encode(executables, forKey: .executables)
        try c.encode(volumeLabels, forKey: .volumeLabels)
        try c.encode(discCount, forKey: .discCount)
        try c.encode(requiresCDAudio, forKey: .requiresCDAudio)
        try c.encodeIfPresent(notes, forKey: .notes)
        try c.encodeIfPresent(matchedImage, forKey: .matchedImage)
        try c.encodeIfPresent(client, forKey: .client)
    }

    public init(id: String, title: String, osFamilies: [String] = [], category: String? = nil,
                executables: [String] = [], volumeLabels: [String] = [], discCount: Int = 1,
                requiresCDAudio: Bool = false, notes: String? = nil, matchedImage: String? = nil,
                client: String? = nil) {
        self.id = id
        self.title = title
        self.osFamilies = osFamilies
        self.category = category
        self.executables = executables
        self.volumeLabels = volumeLabels
        self.discCount = discCount
        self.requiresCDAudio = requiresCDAudio
        self.notes = notes
        self.matchedImage = matchedImage
        self.client = client
    }
}

/// Result of `POST /api/v1/apps/launch`, decoded leniently.
public struct AppLaunchResult: Codable, Hashable, Sendable {
    public var slot: String?
    public var image: String?
    public var message: String?

    enum CodingKeys: String, CodingKey { case slot, image, message }

    public init(from decoder: Decoder) throws {
        guard let c = try? decoder.container(keyedBy: CodingKeys.self) else { return }
        slot = try c.decodeIfPresent(String.self, forKey: .slot)
        image = try c.decodeIfPresent(String.self, forKey: .image)
        message = try c.decodeIfPresent(String.self, forKey: .message)
    }

    public init(slot: String? = nil, image: String? = nil, message: String? = nil) {
        self.slot = slot
        self.image = image
        self.message = message
    }
}

/// Where the Apps tab got its list.
public enum AppCatalogSource: Sendable, Equatable {
    /// The server served `/api/v1/apps/catalog`.
    case server
    /// The server has no apps API (for example v0.2.1); the app matches the library itself.
    case libraryFallback
}

public struct AppCatalog: Sendable, Equatable {
    public var entries: [AppEntry]
    public var source: AppCatalogSource
    public init(entries: [AppEntry], source: AppCatalogSource) {
        self.entries = entries
        self.source = source
    }
}
