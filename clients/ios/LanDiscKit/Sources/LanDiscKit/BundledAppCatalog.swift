import Foundation

/// Built-in list of retro apps and games that want their disc present.
/// Used by the Apps tab when the server has no apps API (v0.2.1 and earlier).
public enum BundledAppCatalog {
    public static let entries: [AppEntry] = load()

    static func load() -> [AppEntry] {
        guard let url = Bundle.module.url(forResource: "bundled-apps", withExtension: "json"),
              let data = try? Data(contentsOf: url),
              let list = try? JSONDecoder().decode([AppEntry].self, from: data) else {
            return []
        }
        return list
    }
}
