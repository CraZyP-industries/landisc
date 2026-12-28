import Foundation

/// Finds multi-disc sets in the library so a slot can step to the next disc.
public enum DiscSets {
    public struct Member: Hashable, Sendable {
        public var image: LibraryImage
        public var base: String
        public var number: Int
    }

    // Matches trailing disc markers such as "CD1", "CD 2", "(Disc 3)", "_disk4", "-d1", "CD1of4".
    private static let pattern = try! NSRegularExpression(
        pattern: #"(?i)[\s_\-.(\[]*(?:cd|disc|disk|dvd|d)[\s_\-.]*0*(\d{1,2})(?:[\s_\-.]*(?:of|/)[\s_\-.]*\d{1,2})?[\s)\]]*$"#
    )

    static func stem(_ image: LibraryImage) -> String {
        ((image.fileName as NSString).deletingPathExtension)
    }

    /// Splits a file name into its set base and disc number, if it has a disc marker.
    public static func parse(_ image: LibraryImage) -> Member? {
        let s = stem(image)
        let range = NSRange(s.startIndex..., in: s)
        guard let m = pattern.firstMatch(in: s, range: range),
              let numRange = Range(m.range(at: 1), in: s),
              let whole = Range(m.range, in: s),
              let n = Int(s[numRange]) else { return nil }
        let dir = (image.path as NSString).deletingLastPathComponent.lowercased()
        let base = dir + "/" + String(s[..<whole.lowerBound]).lowercased()
            .trimmingCharacters(in: CharacterSet(charactersIn: " _-.([ "))
        guard base.split(separator: "/").last?.isEmpty == false else { return nil }
        return Member(image: image, base: base, number: n)
    }

    /// All members of the set that contains `path`, sorted by disc number. Empty if not part of a set.
    public static func members(containing path: String, in library: [LibraryImage]) -> [LibraryImage] {
        guard let current = library.first(where: { $0.path == path }), let m = parse(current) else { return [] }
        let group = library.compactMap(parse).filter { $0.base == m.base }.sorted {
            $0.number != $1.number ? $0.number < $1.number : $0.image.path < $1.image.path
        }
        return group.count > 1 ? group.map(\.image) : []
    }

    /// The disc after `path` in its set, wrapping from the last disc back to the first.
    public static func next(after path: String, in library: [LibraryImage]) -> LibraryImage? {
        let group = members(containing: path, in: library)
        guard let i = group.firstIndex(where: { $0.path == path }) else { return nil }
        return group[(i + 1) % group.count]
    }

    /// 1-based position and set size for display, e.g. (2, 4).
    public static func position(of path: String, in library: [LibraryImage]) -> (index: Int, count: Int)? {
        let group = members(containing: path, in: library)
        guard let i = group.firstIndex(where: { $0.path == path }) else { return nil }
        return (i + 1, group.count)
    }
}

/// Matches app catalog entries to library images by volume label, then by title.
public enum AppMatcher {
    static func normalize(_ s: String) -> String {
        String(s.lowercased().unicodeScalars.filter { CharacterSet.alphanumerics.contains($0) })
    }

    /// Best library image for an app: server-matched image, exact volume label, then title in label or path.
    public static func match(_ app: AppEntry, in library: [LibraryImage]) -> LibraryImage? {
        if let m = app.matchedImage, !m.isEmpty,
           let hit = library.first(where: { $0.path == m }) ?? library.first(where: { $0.path.lowercased() == m.lowercased() }) {
            return hit
        }
        let labels = Set(app.volumeLabels.map { $0.lowercased() }.filter { !$0.isEmpty })
        if let hit = library.first(where: { !$0.label.isEmpty && labels.contains($0.label.lowercased()) }) {
            return hit
        }
        let normLabels = Set(app.volumeLabels.map(normalize).filter { $0.count >= 3 })
        if let hit = library.first(where: { normLabels.contains(normalize($0.label)) && !$0.label.isEmpty }) {
            return hit
        }
        let title = normalize(app.title)
        guard title.count >= 3 else { return nil }
        // Prefer disc 1 of a set when several files match.
        let hits = library.filter { normalize($0.label).contains(title) || normalize($0.fileName).contains(title) }
        return hits.first { DiscSets.parse($0)?.number == 1 } ?? hits.first
    }
}
