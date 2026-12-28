import SwiftUI
import LanDiscKit

struct LibraryWindow: View {
    @EnvironmentObject var model: MacModel
    @State private var tab = 0
    @State private var search = ""
    @State private var filter: MacLibraryFilter = .all
    @State private var targetSlot = "disc1"
    @State private var appSearch = ""

    private var slotNames: [String] {
        let names = model.slots.map(\.name)
        return names.isEmpty ? ["disc1"] : names
    }

    private var filtered: [LibraryImage] {
        model.library.filter { img in
            guard filter.matches(img) else { return false }
            if search.isEmpty { return true }
            return img.path.localizedCaseInsensitiveContains(search) || img.label.localizedCaseInsensitiveContains(search)
        }
    }

    private var apps: [AppEntry] {
        let list = model.appCatalog.entries.sorted { $0.title.localizedCaseInsensitiveCompare($1.title) == .orderedAscending }
        if appSearch.isEmpty { return list }
        return list.filter { $0.title.localizedCaseInsensitiveContains(appSearch) }
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                Picker("", selection: $tab) {
                    Text("Library").tag(0)
                    Text("Apps").tag(1)
                }
                .pickerStyle(.segmented)
                .frame(width: 220)
                Spacer()
                Text("Load into")
                Picker("", selection: $targetSlot) {
                    ForEach(slotNames, id: \.self) { Text($0).tag($0) }
                }
                .frame(width: 120)
                Button { Task { await model.refreshAll() } } label: { Image(systemName: "arrow.clockwise") }
            }
            .padding(10)
            Divider()
            if tab == 0 { libraryList } else { appsList }
            if let msg = model.message {
                Divider()
                Text(msg)
                    .font(.caption)
                    .foregroundStyle(model.messageIsError ? Color.red : Color.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(8)
            }
        }
        .searchable(text: tab == 0 ? $search : $appSearch, prompt: tab == 0 ? "Search titles, labels, paths" : "Search apps")
        .navigationTitle("LanDisc Library")
        .onAppear {
            if !slotNames.contains(targetSlot), let first = slotNames.first { targetSlot = first }
        }
    }

    private var libraryList: some View {
        VStack(spacing: 0) {
            Picker("Filter", selection: $filter) {
                ForEach(MacLibraryFilter.allCases) { Text($0.rawValue).tag($0) }
            }
            .pickerStyle(.segmented)
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            List(filtered) { img in
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(img.displayTitle)
                        Text("\(img.path)  -  \(img.format)").font(.caption).foregroundStyle(.secondary).lineLimit(1)
                    }
                    Spacer()
                    Text(ByteCountFormatter.string(fromByteCount: img.size, countStyle: .file))
                        .font(.caption).foregroundStyle(.secondary)
                    Button(MacLibraryFilter.optical.matches(img) ? "Load" : "Not a disc") {
                        Task { await model.load(slot: targetSlot, image: img) }
                    }
                    .disabled(!MacLibraryFilter.optical.matches(img))
                    .help(MacLibraryFilter.optical.matches(img) ? "Load into \(targetSlot)" : "Only optical CD/DVD images can go into a slot")
                }
            }
        }
    }

    private var appsList: some View {
        List(apps) { app in
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text(app.title)
                    Text(app.osFamilies.joined(separator: ", ")).font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                if let m = AppMatcher.match(app, in: model.library) {
                    Text(m.displayTitle).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                } else {
                    Text("No match").font(.caption).foregroundStyle(.orange)
                }
                Button("Mount") { Task { await model.launch(app: app, slot: targetSlot) } }
            }
        }
    }
}
