import XCTest
@testable import LanDiscKit

final class DemoLanDiscClientTests: XCTestCase {
    func testInitialStatusSlotsAndLibrary() async throws {
        let demo = DemoLanDiscClient()
        let status = try await demo.status()
        XCTAssertEqual(status.name, DemoLanDiscClient.serverName)
        XCTAssertEqual(status.slots, 3)
        XCTAssertEqual(status.installSlot, "install")
        XCTAssertEqual(status.services["smb"], true)

        let slots = try await demo.slots()
        XCTAssertEqual(slots.map(\.name), ["disc1", "disc2", "install"])
        XCTAssertEqual(slots[0].displayTitle, "Myst (USA)")
        XCTAssertTrue(slots[1].isEmpty)
        XCTAssertEqual(slots[2].image, "install/Windows 98 SE.iso")

        let library = try await demo.library()
        XCTAssertGreaterThanOrEqual(library.count, 8)
        XCTAssertLessThanOrEqual(library.count, 11)
        XCTAssertEqual(library.filter { $0.path.contains("Riven") }.count, 5)
        XCTAssertTrue(library.contains { $0.label == "DUKE3D" })
        XCTAssertTrue(library.contains { $0.label == "Marathon 2" && $0.mac })
        XCTAssertTrue(library.contains { $0.path.contains("Oregon Trail II") })
        XCTAssertEqual(library.filter(\.isFloppy).count, 1)

        let clients = try await demo.bootClients()
        XCTAssertFalse(clients.isEmpty)
        let hardware = try await demo.bootHardware()
        XCTAssertFalse(hardware.isEmpty)
    }

    func testLibrarySearchAndPlatformFilter() async throws {
        let demo = DemoLanDiscClient()
        let riven = try await demo.library(query: "riven", platform: nil)
        XCTAssertEqual(riven.count, 5)
        let mac = try await demo.library(query: nil, platform: "mac")
        XCTAssertEqual(mac.map(\.label), ["Marathon 2"])
    }

    func testSwapUpdatesSlotInMemory() async throws {
        let demo = DemoLanDiscClient()
        let before = try await demo.slot("disc2")
        let loaded = try await demo.load(slot: "disc2", image: "pc/Duke Nukem 3D Atomic Edition.cue")
        XCTAssertEqual(loaded.image, "pc/Duke Nukem 3D Atomic Edition.cue")
        XCTAssertEqual(loaded.displayTitle, "DUKE3D")
        XCTAssertEqual(loaded.state, "ready")
        XCTAssertGreaterThan(loaded.generation, before.generation)
        let after = try await demo.slot("disc2")
        XCTAssertEqual(after.image, loaded.image)

        // Swapping again replaces the disc.
        let swapped = try await demo.load(slot: "disc2", image: "pc/Oregon Trail II.iso")
        XCTAssertEqual(swapped.displayTitle, "OREGON TRAIL II")
        XCTAssertGreaterThan(swapped.generation, loaded.generation)
    }

    func testNextDiscWalksRivenAndWraps() async throws {
        let demo = DemoLanDiscClient()
        let library = try await demo.library()
        var slot = try await demo.load(slot: "disc1", image: "pc/Riven (USA) (Disc 1).iso")
        XCTAssertEqual(DiscSets.position(of: slot.image, in: library)?.count, 5)
        for expected in 2...5 {
            let next = try XCTUnwrap(DiscSets.next(after: slot.image, in: library))
            slot = try await demo.load(slot: "disc1", image: next.path)
            XCTAssertEqual(slot.displayTitle, "Riven Disc \(expected)")
        }
        let wrap = try XCTUnwrap(DiscSets.next(after: slot.image, in: library))
        slot = try await demo.load(slot: "disc1", image: wrap.path)
        XCTAssertEqual(slot.displayTitle, "Riven Disc 1")
    }

    func testEjectClearsSlot() async throws {
        let demo = DemoLanDiscClient()
        let ejected = try await demo.eject(slot: "disc1")
        XCTAssertTrue(ejected.isEmpty)
        XCTAssertEqual(ejected.state, "empty")
        XCTAssertNil(ejected.label)
        let slots = try await demo.slots()
        XCTAssertTrue(slots[0].isEmpty)
        // Other slots are untouched.
        XCTAssertEqual(slots[2].image, "install/Windows 98 SE.iso")
    }

    func testFloppyIsRejectedFromCDSlot() async throws {
        let demo = DemoLanDiscClient()
        let library = try await demo.library()
        let floppy = try XCTUnwrap(library.first(where: \.isFloppy))
        do {
            try await demo.load(slot: "disc2", image: floppy.path)
            XCTFail("floppy images must not load into a CD-ROM slot")
        } catch let LanDiscError.server(status, code, message) {
            XCTAssertEqual(status, 400)
            XCTAssertEqual(code, "not_optical")
            XCTAssertTrue(message.contains("not an optical disc"))
        }
        let disc2 = try await demo.slot("disc2")
        XCTAssertTrue(disc2.isEmpty)
    }

    func testUnknownSlotAndImageFail() async throws {
        let demo = DemoLanDiscClient()
        do {
            try await demo.load(slot: "disc9", image: "pc/Myst (USA).iso")
            XCTFail("unknown slot should fail")
        } catch let LanDiscError.server(_, code, _) {
            XCTAssertEqual(code, "slot_not_found")
        }
        do {
            try await demo.load(slot: "disc2", image: "pc/missing.iso")
            XCTFail("unknown image should fail")
        } catch let LanDiscError.server(_, code, _) {
            XCTAssertEqual(code, "image_not_found")
        }
    }

    func testAppCatalogAndOneTapMount() async throws {
        let demo = DemoLanDiscClient()
        let catalog = try await demo.appCatalog()
        XCTAssertEqual(catalog.source, .server)
        XCTAssertGreaterThanOrEqual(catalog.entries.count, 5)
        let library = try await demo.library()
        for app in catalog.entries {
            XCTAssertNotNil(AppMatcher.match(app, in: library), "\(app.title) should match a demo disc")
        }

        let riven = try XCTUnwrap(catalog.entries.first { $0.id == "demo-riven" })
        let result = try await demo.launchApp(id: riven.id, slot: "disc2", client: nil)
        XCTAssertEqual(result?.slot, "disc2")
        XCTAssertEqual(result?.image, "pc/Riven (USA) (Disc 1).iso")
        let disc2 = try await demo.slot("disc2")
        XCTAssertEqual(disc2.displayTitle, "Riven Disc 1")
        XCTAssertEqual(disc2.loadedBy, "apps")

        let marathon = try XCTUnwrap(catalog.entries.first { $0.id == "demo-marathon2" })
        _ = try await demo.launchApp(id: marathon.id, slot: "disc1", client: nil)
        let disc1 = try await demo.slot("disc1")
        XCTAssertEqual(disc1.displayTitle, "Marathon 2")
    }

    func testRescanKeepsLibrary() async throws {
        let demo = DemoLanDiscClient()
        let before = try await demo.library()
        try await demo.rescanLibrary()
        let after = try await demo.library()
        XCTAssertEqual(before, after)
    }

    func testDemoClientIsUsableThroughProtocol() async throws {
        let client: any LanDiscClient = DemoLanDiscClient()
        let slots = try await client.slots()
        XCTAssertEqual(slots.count, 3)
        let real: any LanDiscClient = LanDiscAPIClient(baseURL: URL(string: "http://landisc.example:8080")!)
        XCTAssertTrue(real is LanDiscAPIClient)
    }
}
