import SwiftUI
import LanDiscKit

struct AppsView: View {
    @EnvironmentObject var model: AppModel
    @State private var search = ""
    @State private var osFilter: String?
    @State private var targetSlot = "disc1"
    @State private var selectedClient: String?
    @State private var pending: AppEntry?
    @State private var libraryPick: AppEntry?

    private var osFamilies: [String] {
        Array(Set(model.appCatalog.entries.flatMap(\.osFamilies))).sorted()
    }

    private var entries: [AppEntry] {
        model.appCatalog.entries.filter { app in
            if let selectedClient, let c = app.client, !c.isEmpty, c != selectedClient { return false }
            if let osFilter, !app.osFamilies.contains(osFilter) { return false }
            if search.isEmpty { return true }
            let q = search.lowercased()
            return app.title.lowercased().contains(q) || app.executables.contains { $0.lowercased().contains(q) }
        }
        .sorted { $0.title.localizedCaseInsensitiveCompare($1.title) == .orderedAscending }
    }

    var body: some View {
        List {
            if model.appCatalog.source == .libraryFallback {
                Section {
                    Label {
                        Text("This server has no apps API (v0.2.1 or earlier). LanDisc uses its built-in list and matches discs in your library by volume label or title.")
                            .font(.footnote)
                    } icon: {
                        Image(systemName: "info.circle").foregroundStyle(.tint)
                    }
                }
            }

            Section {
                Picker("Mount into", selection: $targetSlot) {
                    ForEach(model.slots) { Text($0.name).tag($0.name) }
                }
                if !model.bootClients.isEmpty {
                    Picker("Client", selection: $selectedClient) {
                        Text("Any").tag(String?.none)
                        ForEach(model.bootClients) { c in
                            Text(c.displayName).tag(String?.some(c.mac))
                        }
                    }
                }
            }

            if entries.isEmpty {
                EmptyState(icon: "gamecontroller", title: "No apps", message: "No apps match this search.")
                    .listRowBackground(Color.clear)
            }

            ForEach(entries) { app in
                AppRow(app: app, match: AppMatcher.match(app, in: model.library)) {
                    pending = app
                } onPick: {
                    libraryPick = app
                }
            }
        }
        .listStyle(.insetGrouped)
        .searchable(text: $search, prompt: "Search apps and games")
        .navigationTitle("Apps")
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    Picker("OS", selection: $osFilter) {
                        Text("All systems").tag(String?.none)
                        ForEach(osFamilies, id: \.self) { Text($0).tag(String?.some($0)) }
                    }
                } label: {
                    Image(systemName: osFilter == nil ? "line.3.horizontal.decrease.circle" : "line.3.horizontal.decrease.circle.fill")
                }
            }
        }
        .refreshable { await model.refreshAll() }
        .confirmationDialog(pending.map { "Mount the disc for \($0.title) in \(targetSlot)?" } ?? "",
                            isPresented: Binding(get: { pending != nil }, set: { if !$0 { pending = nil } }),
                            titleVisibility: .visible) {
            Button("Mount") {
                if let app = pending {
                    Task { await model.launch(app: app, slot: targetSlot, client: selectedClient) }
                }
                pending = nil
            }
        }
        .sheet(item: $libraryPick) { app in
            LibrarySearchSheet(initialQuery: app.title, slot: targetSlot)
        }
        .onAppear {
            if !model.slots.contains(where: { $0.name == targetSlot }), let first = model.slots.first {
                targetSlot = first.name
            }
        }
    }
}

struct AppRow: View {
    let app: AppEntry
    let match: LibraryImage?
    let onMount: () -> Void
    let onPick: () -> Void

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: app.category == "app" ? "app.fill" : "gamecontroller.fill")
                .font(.title2)
                .foregroundStyle(.tint)
                .frame(width: 32)
            VStack(alignment: .leading, spacing: 3) {
                Text(app.title).font(.body.weight(.medium))
                HStack(spacing: 6) {
                    ForEach(app.osFamilies, id: \.self) { FormatBadge(text: $0) }
                    if app.discCount > 1 { FormatBadge(text: "\(app.discCount) discs") }
                    if app.requiresCDAudio { FormatBadge(text: "CD audio") }
                }
                if let match {
                    Text("Disc: \(match.path)").font(.caption).foregroundStyle(.secondary).lineLimit(1)
                } else {
                    Text("No matching disc in library").font(.caption).foregroundStyle(.orange)
                }
            }
            Spacer()
            if match != nil {
                Button(action: onMount) {
                    Label("Mount", systemImage: "play.fill").labelStyle(.iconOnly)
                }
                .buttonStyle(.borderedProminent)
                .buttonBorderShape(.capsule)
            } else {
                Button(action: onPick) {
                    Label("Find", systemImage: "magnifyingglass").labelStyle(.iconOnly)
                }
                .buttonStyle(.bordered)
                .buttonBorderShape(.capsule)
            }
        }
        .padding(.vertical, 2)
    }
}

/// Fallback library search so the user can pick the right disc by hand.
struct LibrarySearchSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    let initialQuery: String
    let slot: String
    @State private var search = ""

    var body: some View {
        NavigationStack {
            List(results) { img in
                Button {
                    Task {
                        await model.load(slot: slot, image: img)
                        dismiss()
                    }
                } label: {
                    LibraryRow(image: img)
                }
                .buttonStyle(.plain)
            }
            .searchable(text: $search, prompt: "Search library")
            .navigationTitle("Pick a disc for \(slot)")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
            }
            .onAppear { if search.isEmpty { search = initialQuery } }
        }
    }

    private var results: [LibraryImage] {
        guard !search.isEmpty else { return model.library }
        let q = search.lowercased()
        let direct = model.library.filter { $0.path.lowercased().contains(q) || $0.label.lowercased().contains(q) }
        if !direct.isEmpty { return direct }
        // Loosen: match any word of the query.
        let words = q.split(separator: " ").map(String.init).filter { $0.count >= 3 }
        return model.library.filter { img in
            words.contains { img.path.lowercased().contains($0) || img.label.lowercased().contains($0) }
        }
    }
}
