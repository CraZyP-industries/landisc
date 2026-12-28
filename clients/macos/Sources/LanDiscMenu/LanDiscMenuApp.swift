import SwiftUI
import AppKit

@main
struct LanDiscMenuApp: App {
    @StateObject private var model = MacModel()

    var body: some Scene {
        MenuBarExtra {
            MenuContentView()
                .environmentObject(model)
        } label: {
            Image(systemName: model.isConnected ? "opticaldisc.fill" : "opticaldisc")
        }
        .menuBarExtraStyle(.window)

        Window("LanDisc Library", id: "library") {
            LibraryWindow()
                .environmentObject(model)
        }
        .defaultSize(width: 760, height: 520)

        Window("LanDisc Servers", id: "servers") {
            ServersView()
                .environmentObject(model)
        }
        .defaultSize(width: 460, height: 460)
    }
}
