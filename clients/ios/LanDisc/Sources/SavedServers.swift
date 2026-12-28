import Foundation
import Security

/// A LanDisc server the user has connected to before. The password is kept in the Keychain, not here.
struct SavedServer: Codable, Hashable, Identifiable {
    var id: UUID
    var name: String
    var urlString: String
    var lastUsed: Date

    var url: URL? { URL(string: urlString) }

    init(id: UUID = UUID(), name: String, urlString: String, lastUsed: Date = Date()) {
        self.id = id
        self.name = name
        self.urlString = urlString
        self.lastUsed = lastUsed
    }
}

/// Saved server list in UserDefaults.
enum ServerStore {
    private static let key = "landisc.savedServers"
    private static let lastKey = "landisc.lastServerID"

    static func load() -> [SavedServer] {
        guard let data = UserDefaults.standard.data(forKey: key),
              let list = try? JSONDecoder().decode([SavedServer].self, from: data) else { return [] }
        return list.sorted { $0.lastUsed > $1.lastUsed }
    }

    static func save(_ list: [SavedServer]) {
        if let data = try? JSONEncoder().encode(list) {
            UserDefaults.standard.set(data, forKey: key)
        }
    }

    static var lastServerID: UUID? {
        get { UserDefaults.standard.string(forKey: lastKey).flatMap(UUID.init(uuidString:)) }
        set { UserDefaults.standard.set(newValue?.uuidString, forKey: lastKey) }
    }
}

/// Minimal Keychain wrapper for optional server passwords.
enum Keychain {
    private static let service = "productions.crazyp.landisc.server"

    static func password(for id: UUID) -> String? {
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: id.uuidString,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne,
        ]
        var item: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess,
              let data = item as? Data else { return nil }
        return String(data: data, encoding: .utf8)
    }

    static func setPassword(_ password: String?, for id: UUID) {
        let base: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: id.uuidString,
        ]
        SecItemDelete(base as CFDictionary)
        guard let password, !password.isEmpty else { return }
        var add = base
        add[kSecValueData as String] = Data(password.utf8)
        add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
        SecItemAdd(add as CFDictionary, nil)
    }
}
