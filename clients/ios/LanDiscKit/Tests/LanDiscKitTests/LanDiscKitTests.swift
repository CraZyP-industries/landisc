import XCTest
@testable import LanDiscKit

/// URLProtocol stub that serves canned responses and records requests.
final class StubProtocol: URLProtocol {
    struct Reply {
        var status: Int
        var body: String
        var contentType: String = "application/json"
    }

    static var handler: ((URLRequest) -> Reply)?
    static var requests: [URLRequest] = []
    static let lock = NSLock()

    static func reset(_ h: @escaping (URLRequest) -> Reply) {
        lock.lock(); defer { lock.unlock() }
        handler = h
        requests = []
    }

    static func session() -> URLSession {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.protocolClasses = [StubProtocol.self]
        return URLSession(configuration: cfg)
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        var req = request
        if req.httpBody == nil, let stream = req.httpBodyStream {
            stream.open()
            var data = Data()
            var buf = [UInt8](repeating: 0, count: 4096)
            while stream.hasBytesAvailable {
                let n = stream.read(&buf, maxLength: buf.count)
                if n <= 0 { break }
                data.append(buf, count: n)
            }
            stream.close()
            req.httpBody = data
        }
        StubProtocol.lock.lock()
        StubProtocol.requests.append(req)
        let reply = StubProtocol.handler?(req) ?? Reply(status: 500, body: "")
        StubProtocol.lock.unlock()
        let resp = HTTPURLResponse(url: request.url!, statusCode: reply.status, httpVersion: "HTTP/1.1",
                                   headerFields: ["Content-Type": reply.contentType])!
        client?.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(reply.body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}

final class LanDiscKitTests: XCTestCase {
    let base = URL(string: "http://landisc.example:8080")!

    func client(password: String? = nil) -> LanDiscAPIClient {
        LanDiscAPIClient(baseURL: base, password: password, session: StubProtocol.session())
    }

    func testServerAddressNormalization() {
        XCTAssertEqual(ServerAddress.normalize("landisc.local")?.absoluteString, "http://landisc.local:8080")
        XCTAssertEqual(ServerAddress.normalize(" landisc.local:9000 ")?.absoluteString, "http://landisc.local:9000")
        XCTAssertEqual(ServerAddress.normalize("http://landisc.local:8080/")?.absoluteString, "http://landisc.local:8080")
        XCTAssertEqual(ServerAddress.normalize("https://landisc.example")?.absoluteString, "https://landisc.example")
        XCTAssertNil(ServerAddress.normalize(""))
        XCTAssertNil(ServerAddress.normalize("ftp://landisc.local"))
    }

    func testStatusAndBasicAuth() async throws {
        StubProtocol.reset { _ in
            .init(status: 200, body: #"{"name":"LanDisc","version":"0.2.1","uptime_seconds":42,"slots":5,"images":12,"services":{"smb":true,"afp":false},"install_slot":"install","shares":{"views":"views"}}"#)
        }
        let s = try await client(password: "secret").status()
        XCTAssertEqual(s.version, "0.2.1")
        XCTAssertEqual(s.slots, 5)
        XCTAssertEqual(s.services["smb"], true)
        XCTAssertEqual(s.installSlot, "install")
        let req = StubProtocol.requests.first!
        XCTAssertEqual(req.url?.path, "/api/v1/status")
        let expected = "Basic " + Data("landisc:secret".utf8).base64EncodedString()
        XCTAssertEqual(req.value(forHTTPHeaderField: "Authorization"), expected)
    }

    func testNoAuthHeaderWithoutPassword() async throws {
        StubProtocol.reset { _ in .init(status: 200, body: #"{"version":"0.2.1"}"#) }
        _ = try await client().status()
        XCTAssertNil(StubProtocol.requests.first?.value(forHTTPHeaderField: "Authorization"))
    }

    func testUnauthorized() async {
        StubProtocol.reset { _ in .init(status: 401, body: "unauthorized\n", contentType: "text/plain") }
        do {
            _ = try await client().slots()
            XCTFail("expected unauthorized")
        } catch {
            XCTAssertEqual(error as? LanDiscError, .unauthorized)
        }
    }

    func testLibraryDecodesDatesAndQuery() async throws {
        StubProtocol.reset { _ in
            .init(status: 200, body: #"""
            [{"index":1,"path":"dos/myst.iso","size":600000000,"mtime":"2026-12-20T10:11:12.123456789Z","format":"iso9660","label":"MYST","platform":"dos"},
             {"index":2,"path":"mac/marathon.dmg","size":1000,"mtime":"2026-12-20T10:11:12Z","format":"hfs","label":"Marathon","mac":true}]
            """#)
        }
        let lib = try await client().library(query: "my st")
        XCTAssertEqual(lib.count, 2)
        XCTAssertEqual(lib[0].label, "MYST")
        XCTAssertNotNil(lib[0].modified)
        XCTAssertNotNil(lib[1].modified)
        XCTAssertTrue(lib[1].mac)
        let url = StubProtocol.requests.first!.url!
        XCTAssertEqual(url.path, "/api/v1/library")
        XCTAssertTrue(url.query?.contains("q=my%20st") ?? false, url.absoluteString)
    }

    func testSlotsSortedAndLoadEject() async throws {
        StubProtocol.reset { req in
            let path = req.url!.path
            if path == "/api/v1/slots" {
                return .init(status: 200, body: #"""
                [{"name":"install","number":0,"image":"","generation":0,"state":"empty"},
                 {"name":"disc2","number":2,"image":"","generation":1,"state":"empty"},
                 {"name":"disc1","number":1,"image":"dos/7thguest.iso","generation":3,"state":"ready","loaded_at":"2026-12-28T15:00:00.5Z","loaded_by":"api","label":"7TH_GUEST_1","format":"iso9660"}]
                """#)
            }
            if path.hasSuffix("/load") {
                return .init(status: 200, body: #"{"name":"disc2","number":2,"image":"dos/myst.iso","generation":2,"state":"ready","label":"MYST"}"#)
            }
            if path.hasSuffix("/eject") {
                return .init(status: 200, body: #"{"name":"disc2","number":2,"image":"","generation":3,"state":"empty"}"#)
            }
            return .init(status: 404, body: "404 page not found\n", contentType: "text/plain")
        }
        let slots = try await client().slots()
        XCTAssertEqual(slots.map(\.name), ["disc1", "disc2", "install"])
        XCTAssertEqual(slots[0].displayTitle, "7TH_GUEST_1")
        XCTAssertNotNil(slots[0].loadedAt)

        let loaded = try await client().load(slot: "disc2", image: "dos/myst.iso")
        XCTAssertEqual(loaded.image, "dos/myst.iso")
        let loadReq = StubProtocol.requests.last!
        XCTAssertEqual(loadReq.httpMethod, "POST")
        XCTAssertEqual(loadReq.url?.path, "/api/v1/slots/disc2/load")
        let body = try JSONSerialization.jsonObject(with: loadReq.httpBody ?? Data()) as? [String: String]
        XCTAssertEqual(body?["image"], "dos/myst.iso")

        let ejected = try await client().eject(slot: "disc2")
        XCTAssertTrue(ejected.isEmpty)
        XCTAssertEqual(StubProtocol.requests.last?.url?.path, "/api/v1/slots/disc2/eject")
    }

    func testServerErrorEnvelope() async {
        StubProtocol.reset { _ in
            .init(status: 404, body: #"{"error":{"code":"image_not_found","message":"image not found"}}"#)
        }
        do {
            _ = try await client().load(slot: "disc1", image: "nope.iso")
            XCTFail("expected error")
        } catch let e as LanDiscError {
            XCTAssertEqual(e, .server(status: 404, code: "image_not_found", message: "image not found"))
        } catch {
            XCTFail("unexpected \(error)")
        }
    }

    func testBootClientsAndDisabledBoot() async throws {
        StubProtocol.reset { req in
            if req.url!.path == "/api/v1/boot/clients" {
                return .init(status: 200, body: #"""
                [{"mac":"aa:bb:cc:dd:ee:ff","manufacturer":"Dell","product":"OptiPlex GX1","last_seen":"2026-12-28T14:00:00Z",
                  "matched_rule":"dell-gx1","profile":{"id":"dell-gx1","name":"Dell OptiPlex GX1","os_families":["win98"]},
                  "recommended_installer":"win98-install.iso"}]
                """#)
            }
            return .init(status: 200, body: #"[{"id":"dell-gx1","name":"Dell OptiPlex GX1","manufacturer":"Dell"}]"#)
        }
        let clients = try await client().bootClients()
        XCTAssertEqual(clients.count, 1)
        XCTAssertEqual(clients[0].displayName, "Dell OptiPlex GX1")
        XCTAssertEqual(clients[0].installer, "win98-install.iso")
        let hw = try await client().bootHardware()
        XCTAssertEqual(hw.first?.name, "Dell OptiPlex GX1")

        StubProtocol.reset { _ in
            .init(status: 404, body: #"{"error":{"code":"boot_disabled","message":"boot catalog is not available"}}"#)
        }
        let none = try await client().bootClients()
        XCTAssertTrue(none.isEmpty)
    }

    func testAppCatalogFromServerWrapped() async throws {
        StubProtocol.reset { _ in
            .init(status: 200, body: #"{"entries":[{"id":"dos-myst","title":"Myst","os_families":["dos"],"volume_labels":["MYST"],"matched_image":"dos/myst.iso"}]}"#)
        }
        let cat = try await client().appCatalog()
        XCTAssertEqual(cat.source, .server)
        XCTAssertEqual(cat.entries.first?.matchedImage, "dos/myst.iso")
    }

    func testAppCatalogFallsBackOnV021() async throws {
        StubProtocol.reset { _ in .init(status: 404, body: "404 page not found\n", contentType: "text/plain") }
        let cat = try await client().appCatalog()
        XCTAssertEqual(cat.source, .libraryFallback)
        XCTAssertGreaterThanOrEqual(cat.entries.count, 70, "bundled catalog should load from package resources")
        XCTAssertTrue(cat.entries.contains { $0.title == "Myst" })
    }

    func testLaunchFallback() async throws {
        StubProtocol.reset { _ in .init(status: 404, body: "404 page not found\n", contentType: "text/plain") }
        let r = try await client().launchApp(id: "dos-myst")
        XCTAssertNil(r)

        StubProtocol.reset { _ in .init(status: 200, body: #"{"slot":"disc1","image":"dos/myst.iso"}"#) }
        let ok = try await client().launchApp(id: "dos-myst", slot: "disc1", client: "aa:bb:cc:dd:ee:ff")
        XCTAssertEqual(ok?.image, "dos/myst.iso")
        let body = try JSONSerialization.jsonObject(with: StubProtocol.requests.last!.httpBody ?? Data()) as? [String: String]
        XCTAssertEqual(body?["id"], "dos-myst")
        XCTAssertEqual(body?["client"], "aa:bb:cc:dd:ee:ff")
    }

    func testDiscSetsNextDisc() {
        let lib = [
            LibraryImage(path: "win/riven/Riven CD1.iso", label: "RIVEN_1"),
            LibraryImage(path: "win/riven/Riven CD2.iso", label: "RIVEN_2"),
            LibraryImage(path: "win/riven/Riven CD3.iso", label: "RIVEN_3"),
            LibraryImage(path: "dos/myst.iso", label: "MYST"),
            LibraryImage(path: "mac/Monkey4 CD1.iso"),
            LibraryImage(path: "mac/Monkey4 CD2.iso"),
        ]
        XCTAssertEqual(DiscSets.next(after: "win/riven/Riven CD1.iso", in: lib)?.path, "win/riven/Riven CD2.iso")
        XCTAssertEqual(DiscSets.next(after: "win/riven/Riven CD3.iso", in: lib)?.path, "win/riven/Riven CD1.iso")
        XCTAssertNil(DiscSets.next(after: "dos/myst.iso", in: lib))
        XCTAssertEqual(DiscSets.next(after: "mac/Monkey4 CD2.iso", in: lib)?.path, "mac/Monkey4 CD1.iso")
        let pos = DiscSets.position(of: "win/riven/Riven CD2.iso", in: lib)
        XCTAssertEqual(pos?.index, 2)
        XCTAssertEqual(pos?.count, 3)
    }

    func testAppMatcher() {
        let lib = [
            LibraryImage(path: "dos/7thguest.iso", label: "7TH_GUEST_1"),
            LibraryImage(path: "dos/myst.iso", label: "MYST"),
            LibraryImage(path: "win/Monkey Island 4 CD2.iso", label: ""),
            LibraryImage(path: "win/Monkey Island 4 CD1.iso", label: ""),
        ]
        XCTAssertEqual(AppMatcher.match(AppEntry(id: "m", title: "Myst", volumeLabels: ["MYST"]), in: lib)?.path, "dos/myst.iso")
        XCTAssertEqual(AppMatcher.match(AppEntry(id: "s", title: "Something", matchedImage: "dos/7thguest.iso"), in: lib)?.path, "dos/7thguest.iso")
        XCTAssertEqual(AppMatcher.match(AppEntry(id: "k", title: "Monkey Island 4"), in: lib)?.path, "win/Monkey Island 4 CD1.iso")
        XCTAssertNil(AppMatcher.match(AppEntry(id: "x", title: "Not In Library", volumeLabels: ["NOPE"]), in: lib))
    }

    func testFloppyClassification() {
        XCTAssertEqual(MediaKind.classify(path: "dos/boot.img", format: "", size: 1_474_560), .floppy)
        XCTAssertEqual(MediaKind.classify(path: "mac/disk1.dsk", format: "", size: 819_200), .floppy)
        XCTAssertEqual(MediaKind.classify(path: "dos/myst.iso", format: "iso9660", size: 600_000_000), .cd)
    }
}
