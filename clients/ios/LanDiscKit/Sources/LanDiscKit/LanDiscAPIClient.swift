import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

// MARK: - Errors

public enum LanDiscError: Error, LocalizedError, Equatable, Sendable {
    case invalidURL(String)
    case unauthorized
    /// The endpoint does not exist on this server version (HTTP 404 with no API error body).
    case notSupported(String)
    case server(status: Int, code: String, message: String)
    case network(String)
    case decoding(String)

    public var errorDescription: String? {
        switch self {
        case .invalidURL(let s): return "Not a valid server address: \(s)"
        case .unauthorized: return "The server needs a password, or the password is wrong."
        case .notSupported(let p): return "This server does not support \(p)."
        case .server(_, _, let m): return m
        case .network(let m): return "Could not reach the server: \(m)"
        case .decoding(let m): return "Unexpected reply from the server: \(m)"
        }
    }
}

// MARK: - Server address

public enum ServerAddress {
    /// Turns user input ("landisc.local", "host:8080", "http://host:8080/") into a base URL.
    /// Defaults to http and port 8080.
    public static func normalize(_ input: String, defaultPort: Int = 8080) -> URL? {
        var s = input.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else { return nil }
        if !s.contains("://") { s = "http://" + s }
        guard var comps = URLComponents(string: s), let host = comps.host, !host.isEmpty else { return nil }
        if comps.scheme != "http" && comps.scheme != "https" { return nil }
        if comps.port == nil && comps.scheme == "http" { comps.port = defaultPort }
        comps.path = ""
        comps.query = nil
        comps.fragment = nil
        comps.user = nil
        comps.password = nil
        return comps.url
    }
}

// MARK: - Client

/// Async/await client for the LanDisc REST API (`/api/v1/...`).
public struct LanDiscAPIClient: Sendable {
    public let baseURL: URL
    public let password: String?
    private let session: URLSession

    public init(baseURL: URL, password: String? = nil, session: URLSession? = nil) {
        self.baseURL = baseURL
        self.password = (password?.isEmpty ?? true) ? nil : password
        if let session {
            self.session = session
        } else {
            let cfg = URLSessionConfiguration.ephemeral
            cfg.timeoutIntervalForRequest = 10
            cfg.timeoutIntervalForResource = 30
            cfg.waitsForConnectivity = false
            self.session = URLSession(configuration: cfg)
        }
    }

    // MARK: Endpoints

    public func status() async throws -> ServerStatus {
        try await get("api/v1/status")
    }

    public func library(query: String? = nil, platform: String? = nil) async throws -> [LibraryImage] {
        var items: [URLQueryItem] = []
        if let query, !query.isEmpty { items.append(URLQueryItem(name: "q", value: query)) }
        if let platform, !platform.isEmpty { items.append(URLQueryItem(name: "platform", value: platform)) }
        return try await get("api/v1/library", query: items)
    }

    public func rescanLibrary() async throws {
        _ = try await send("api/v1/library/rescan", method: "POST", body: nil)
    }

    public func slots() async throws -> [Slot] {
        let list: [Slot] = try await get("api/v1/slots")
        return list.sorted { a, b in
            if a.isInstall != b.isInstall { return !a.isInstall }
            if a.number != b.number { return a.number < b.number }
            return a.name < b.name
        }
    }

    public func slot(_ name: String) async throws -> Slot {
        try await get("api/v1/slots/\(Self.escape(name))")
    }

    @discardableResult
    public func load(slot: String, image: String) async throws -> Slot {
        let body = try JSONEncoder().encode(["image": image])
        let data = try await send("api/v1/slots/\(Self.escape(slot))/load", method: "POST", body: body)
        return try Self.decode(Slot.self, from: data)
    }

    @discardableResult
    public func eject(slot: String) async throws -> Slot {
        let data = try await send("api/v1/slots/\(Self.escape(slot))/eject", method: "POST", body: nil)
        return try Self.decode(Slot.self, from: data)
    }

    /// Seen boot clients. Returns an empty list when boot support is disabled (404).
    public func bootClients() async throws -> [BootClient] {
        do {
            return try await get("api/v1/boot/clients")
        } catch LanDiscError.notSupported {
            return []
        } catch LanDiscError.server(let status, let code, _) where status == 404 && code == "boot_disabled" {
            return []
        }
    }

    /// Hardware catalog. Returns an empty list when boot support is disabled.
    public func bootHardware() async throws -> [HardwareProfile] {
        do {
            return try await get("api/v1/boot/hardware")
        } catch LanDiscError.notSupported {
            return []
        } catch LanDiscError.server(let status, _, _) where status == 404 {
            return []
        }
    }

    /// Apps catalog from the server, or a library-matched fallback built from the
    /// bundled catalog when the server has no apps API (v0.2.1 and earlier).
    public func appCatalog(bundled: [AppEntry] = BundledAppCatalog.entries) async throws -> AppCatalog {
        do {
            let data = try await send("api/v1/apps/catalog", method: "GET", body: nil)
            let entries = try Self.decodeCatalog(data)
            return AppCatalog(entries: entries, source: .server)
        } catch LanDiscError.notSupported {
            return AppCatalog(entries: bundled, source: .libraryFallback)
        } catch LanDiscError.server(let status, _, _) where status == 404 || status == 405 || status == 501 {
            return AppCatalog(entries: bundled, source: .libraryFallback)
        }
    }

    /// Asks the server to mount the disc for an app. Returns nil when the server
    /// has no apps API, so the caller can fall back to loading a matched image.
    public func launchApp(id: String, slot: String = "disc1", client: String? = nil) async throws -> AppLaunchResult? {
        var payload: [String: String] = ["id": id, "app": id, "slot": slot]
        if let client, !client.isEmpty { payload["client"] = client }
        let body = try JSONEncoder().encode(payload)
        do {
            let data = try await send("api/v1/apps/launch", method: "POST", body: body)
            if data.isEmpty { return AppLaunchResult(slot: slot) }
            return (try? Self.decode(AppLaunchResult.self, from: data)) ?? AppLaunchResult(slot: slot)
        } catch LanDiscError.notSupported {
            return nil
        } catch LanDiscError.server(let status, _, _) where status == 404 || status == 405 || status == 501 {
            return nil
        }
    }

    // MARK: Plumbing

    static func escape(_ s: String) -> String {
        s.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))) ?? s
    }

    func url(_ path: String, query: [URLQueryItem] = []) throws -> URL {
        guard var comps = URLComponents(url: baseURL, resolvingAgainstBaseURL: false) else {
            throw LanDiscError.invalidURL(baseURL.absoluteString)
        }
        let base = comps.path.hasSuffix("/") ? String(comps.path.dropLast()) : comps.path
        comps.path = base + "/" + path
        comps.queryItems = query.isEmpty ? nil : query
        guard let u = comps.url else { throw LanDiscError.invalidURL(path) }
        return u
    }

    private func get<T: Decodable>(_ path: String, query: [URLQueryItem] = []) async throws -> T {
        let data = try await send(path, method: "GET", body: nil, query: query)
        return try Self.decode(T.self, from: data)
    }

    @discardableResult
    func send(_ path: String, method: String, body: Data?, query: [URLQueryItem] = []) async throws -> Data {
        var req = URLRequest(url: try url(path, query: query))
        req.httpMethod = method
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        if let body {
            req.httpBody = body
            req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        if let password {
            // The server checks only the password part of HTTP Basic auth.
            let token = Data("landisc:\(password)".utf8).base64EncodedString()
            req.setValue("Basic \(token)", forHTTPHeaderField: "Authorization")
        }
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: req)
        } catch {
            throw LanDiscError.network(error.localizedDescription)
        }
        guard let http = response as? HTTPURLResponse else {
            throw LanDiscError.network("no HTTP response")
        }
        if (200..<300).contains(http.statusCode) { return data }
        if http.statusCode == 401 { throw LanDiscError.unauthorized }
        let apiErr = try? JSONDecoder().decode(APIErrorEnvelope.self, from: data)
        if http.statusCode == 404 && apiErr == nil {
            throw LanDiscError.notSupported("/" + path)
        }
        throw LanDiscError.server(status: http.statusCode,
                                  code: apiErr?.error.code ?? "http_\(http.statusCode)",
                                  message: apiErr?.error.message ?? "Server returned HTTP \(http.statusCode).")
    }

    static func decoder() -> JSONDecoder {
        let d = JSONDecoder()
        d.dateDecodingStrategy = .custom { decoder in
            let c = try decoder.singleValueContainer()
            let s = try c.decode(String.self)
            if let date = LenientDate.parse(s) { return date }
            throw DecodingError.dataCorruptedError(in: c, debugDescription: "bad date \(s)")
        }
        return d
    }

    static func decode<T: Decodable>(_ type: T.Type, from data: Data) throws -> T {
        do {
            return try decoder().decode(T.self, from: data)
        } catch {
            throw LanDiscError.decoding(String(describing: error))
        }
    }

    /// Accepts a bare array or an object wrapping it under "entries", "apps", "catalog", or "items".
    static func decodeCatalog(_ data: Data) throws -> [AppEntry] {
        let d = decoder()
        if let list = try? d.decode([AppEntry].self, from: data) { return list }
        struct Wrapper: Decodable {
            var entries: [AppEntry]?
            var apps: [AppEntry]?
            var catalog: [AppEntry]?
            var items: [AppEntry]?
        }
        if let w = try? d.decode(Wrapper.self, from: data),
           let list = w.entries ?? w.apps ?? w.catalog ?? w.items {
            return list
        }
        throw LanDiscError.decoding("unrecognized apps catalog format")
    }
}

struct APIErrorEnvelope: Decodable {
    struct Body: Decodable {
        var code: String
        var message: String
    }
    var error: Body
}

/// Parses RFC 3339 timestamps with or without fractional seconds, as Go writes them.
public enum LenientDate {
    public static func parse(_ s: String) -> Date? {
        let frac = ISO8601DateFormatter()
        frac.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = frac.date(from: s) { return d }
        let plain = ISO8601DateFormatter()
        plain.formatOptions = [.withInternetDateTime]
        if let d = plain.date(from: s) { return d }
        // Go can emit nanoseconds (9 digits); trim to milliseconds.
        if let dot = s.firstIndex(of: ".") {
            let rest = s[s.index(after: dot)...]
            let digits = rest.prefix { $0.isNumber }
            let suffix = rest.dropFirst(digits.count)
            let ms = String(digits.prefix(3)).padding(toLength: 3, withPad: "0", startingAt: 0)
            return frac.date(from: s[..<dot] + "." + ms + suffix)
        }
        return nil
    }
}
