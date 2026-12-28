import Foundation
import Network

/// A LanDisc server found on the LAN through Bonjour.
struct DiscoveredServer: Identifiable, Hashable {
    var id: String { name + "." + type }
    var name: String
    var type: String
    var host: String?
    var port: Int?

    var urlString: String? {
        guard let host else { return nil }
        let h = host.contains(":") && !host.hasPrefix("[") ? "[\(host)]" : host
        return "http://\(h):\(port ?? 8080)"
    }

    var isLanDiscNamed: Bool {
        type.hasPrefix("_landisc") || name.localizedCaseInsensitiveContains("landisc")
    }
}

/// Browses `_landisc._tcp` and `_http._tcp` with NWBrowser and resolves each result to a host and port.
@MainActor
final class BonjourDiscovery: ObservableObject {
    @Published private(set) var servers: [DiscoveredServer] = []
    @Published private(set) var isBrowsing = false
    @Published private(set) var lastError: String?

    private var browsers: [NWBrowser] = []
    private var resolvers: [NWConnection] = []
    private var found: [String: DiscoveredServer] = [:]

    static let serviceTypes = ["_landisc._tcp", "_http._tcp"]

    func start() {
        stop()
        isBrowsing = true
        lastError = nil
        for type in Self.serviceTypes {
            let params = NWParameters()
            params.includePeerToPeer = false
            let browser = NWBrowser(for: .bonjour(type: type, domain: nil), using: params)
            browser.stateUpdateHandler = { [weak self] state in
                Task { @MainActor in
                    if case .failed(let err) = state { self?.lastError = err.localizedDescription }
                    if case .waiting(let err) = state { self?.lastError = err.localizedDescription }
                }
            }
            browser.browseResultsChangedHandler = { [weak self] results, _ in
                Task { @MainActor in self?.handle(results: results, type: type) }
            }
            browser.start(queue: .main)
            browsers.append(browser)
        }
    }

    func stop() {
        browsers.forEach { $0.cancel() }
        browsers = []
        resolvers.forEach { $0.cancel() }
        resolvers = []
        isBrowsing = false
    }

    private func handle(results: Set<NWBrowser.Result>, type: String) {
        var seen = Set<String>()
        for result in results {
            guard case let .service(name, svcType, _, _) = result.endpoint else { continue }
            let key = name + "." + svcType
            seen.insert(key)
            if found[key] == nil {
                found[key] = DiscoveredServer(name: name, type: svcType)
                resolve(endpoint: result.endpoint, key: key)
            }
        }
        // Drop services of this type that went away.
        for (key, value) in found where value.type == type && !seen.contains(key) {
            found.removeValue(forKey: key)
        }
        publish()
    }

    private func resolve(endpoint: NWEndpoint, key: String) {
        let conn = NWConnection(to: endpoint, using: .tcp)
        resolvers.append(conn)
        conn.stateUpdateHandler = { [weak self, weak conn] state in
            guard let conn else { return }
            switch state {
            case .ready:
                let remote = conn.currentPath?.remoteEndpoint
                Task { @MainActor in
                    self?.resolved(key: key, endpoint: remote)
                    conn.cancel()
                }
            case .failed, .cancelled:
                break
            default:
                break
            }
        }
        conn.start(queue: .global(qos: .utility))
        // Give up resolving after a few seconds.
        DispatchQueue.global().asyncAfter(deadline: .now() + 5) { conn.cancel() }
    }

    private func resolved(key: String, endpoint: NWEndpoint?) {
        guard var server = found[key], case let .hostPort(host, port)? = endpoint else { return }
        switch host {
        case .name(let n, _): server.host = n
        case .ipv4(let a): server.host = "\(a)".components(separatedBy: "%").first
        case .ipv6(let a): server.host = "\(a)".components(separatedBy: "%").first
        @unknown default: break
        }
        server.port = Int(port.rawValue)
        found[key] = server
        publish()
    }

    private func publish() {
        // Prefer _landisc._tcp entries; hide generic _http._tcp services that are clearly not LanDisc,
        // but keep unnamed ones out unless they mention LanDisc, to avoid listing every web server.
        var list = Array(found.values).filter { $0.isLanDiscNamed }
        // De-duplicate the same server advertised on both types.
        var byName: [String: DiscoveredServer] = [:]
        for s in list {
            if let existing = byName[s.name], existing.type.hasPrefix("_landisc") { continue }
            byName[s.name] = s
        }
        list = Array(byName.values)
        servers = list.sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
    }
}
