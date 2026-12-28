import SwiftUI
import AppKit
import LanDiscKit

struct MenuContentView: View {
    @EnvironmentObject var model: MacModel
    @Environment(\.openWindow) private var openWindow
    @State private var swapSlot: Slot?
    @State private var swapSearch = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            header
            Divider()
            if model.isConnected {
                slotsSection
            } else {
                VStack(alignment: .leading, spacing: 6) {
                    Text("Not connected").font(.headline)
                    Text("Pick a server found on your network, or enter its address.")
                        .font(.caption).foregroundStyle(.secondary)
                    Button("Connect to a server...") { show("servers") }
                }
            }
            if let msg = model.message {
                Text(msg)
                    .font(.caption)
                    .foregroundStyle(model.messageIsError ? Color.red : Color.secondary)
                    .lineLimit(3)
            }
            Divider()
            footer
        }
        .padding(12)
        .frame(width: 380)
        .task {
            if model.isConnected { await model.refreshAll() }
        }
    }

    private var header: some View {
        HStack {
            Image(systemName: "opticaldisc")
            VStack(alignment: .leading, spacing: 1) {
                Text(model.currentServer?.name ?? "LanDisc").font(.headline)
                if let st = model.status {
                    Text("Connected - version \(st.version), \(st.slots) slots, \(st.images) images")
                        .font(.caption).foregroundStyle(.secondary)
                } else if model.client != nil {
                    Text("Server not responding").font(.caption).foregroundStyle(.red)
                } else {
                    Text("No server").font(.caption).foregroundStyle(.secondary)
                }
            }
            Spacer()
            if model.isRefreshing { ProgressView().controlSize(.small) }
            Button { Task { await model.refreshAll() } } label: { Image(systemName: "arrow.clockwise") }
                .buttonStyle(.borderless)
                .help("Refresh")
                .disabled(model.client == nil)
        }
    }

    private var slotsSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(model.slots) { slot in
                VStack(alignment: .leading, spacing: 4) {
                    HStack {
                        Text(slot.name).font(.system(.body, design: .monospaced)).bold()
                        Spacer()
                        if let pos = model.discPosition(slot) {
                            Text(pos).font(.caption2).foregroundStyle(.secondary)
                        }
                    }
                    Text(slot.isEmpty ? "Empty" : slot.displayTitle)
                        .font(.callout)
                        .foregroundStyle(slot.isEmpty ? .secondary : .primary)
                        .lineLimit(1)
                    HStack(spacing: 6) {
                        Button("Swap...") { swapSearch = ""; swapSlot = slot }
                        Button("Next Disc") { Task { await model.nextDisc(slot: slot) } }
                            .disabled(!model.isMultiDisc(slot))
                        Button("Eject") { Task { await model.eject(slot: slot.name) } }
                            .disabled(slot.isEmpty)
                        Spacer()
                        Menu("Mount on this Mac") {
                            Button("Attach disc image") { Task { await model.mountOnThisMac(slot: slot) } }
                            Button("Open slot share in Finder") { model.openShare(slot: slot) }
                        }
                        .fixedSize()
                        .disabled(slot.isEmpty)
                    }
                    .controlSize(.small)
                    if swapSlot?.id == slot.id {
                        swapPicker(for: slot)
                    }
                }
                .padding(8)
                .background(Color.primary.opacity(0.05), in: RoundedRectangle(cornerRadius: 6))
            }
        }
    }

    private func swapPicker(for slot: Slot) -> some View {
        let items = model.library.filter { img in
            MacLibraryFilter.optical.matches(img) &&
            (swapSearch.isEmpty || img.path.localizedCaseInsensitiveContains(swapSearch) || img.label.localizedCaseInsensitiveContains(swapSearch))
        }
        return VStack(alignment: .leading, spacing: 4) {
            HStack {
                TextField("Find a disc", text: $swapSearch).textFieldStyle(.roundedBorder)
                Button("Cancel") { swapSlot = nil }
            }
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 2) {
                    ForEach(items.prefix(200)) { img in
                        Button {
                            swapSlot = nil
                            Task { await model.load(slot: slot.name, image: img) }
                        } label: {
                            HStack {
                                Text(img.displayTitle).lineLimit(1)
                                Spacer()
                                Text(img.path).font(.caption2).foregroundStyle(.secondary).lineLimit(1)
                            }
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
            .frame(maxHeight: 160)
        }
        .controlSize(.small)
    }

    private var footer: some View {
        HStack {
            Button("Library...") { show("library") }
            Button("Servers...") { show("servers") }
            Spacer()
            Button("Quit") { NSApplication.shared.terminate(nil) }
        }
        .controlSize(.small)
    }

    private func show(_ id: String) {
        openWindow(id: id)
        NSApplication.shared.activate(ignoringOtherApps: true)
    }
}
