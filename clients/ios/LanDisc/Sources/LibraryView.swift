import SwiftUI
import LanDiscKit

enum LibraryFilter: String, CaseIterable, Identifiable {
    case all = "All"
    case cd = "CD / DVD"
    case floppy = "Floppy"
    case mac = "Mac"
    var id: String { rawValue }
}

struct LibraryView: View {
    @EnvironmentObject var model: AppModel
    @State private var search = ""
    @State private var filter: LibraryFilter = .all
    @State private var platform: String?
    @State private var chosen: LibraryImage?

    private var platforms: [String] {
        Array(Set(model.library.compactMap { $0.platform }.filter { !$0.isEmpty })).sorted()
    }

    private var filtered: [LibraryImage] {
        model.library.filter { img in
            switch filter {
            case .all: break
            case .cd: if img.isFloppy { return false }
            case .floppy: if !img.isFloppy { return false }
            case .mac: if !img.mac && img.platform != "mac" { return false }
            }
            if let platform, img.platform != platform { return false }
            if search.isEmpty { return true }
            let q = search.lowercased()
            return img.path.lowercased().contains(q) || img.label.lowercased().contains(q)
        }
    }

    var body: some View {
        List {
            Section {
                Picker("Filter", selection: $filter) {
                    ForEach(LibraryFilter.allCases) { Text($0.rawValue).tag($0) }
                }
                .pickerStyle(.segmented)
                .listRowBackground(Color.clear)
            }
            if filtered.isEmpty {
                EmptyState(icon: "tray", title: "Nothing here", message: "No images match this search or filter.")
                    .listRowBackground(Color.clear)
            }
            ForEach(filtered) { img in
                Button { chosen = img } label: { LibraryRow(image: img) }
                    .buttonStyle(.plain)
            }
        }
        .listStyle(.insetGrouped)
        .searchable(text: $search, prompt: "Search titles, labels, paths")
        .navigationTitle("Library")
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    Picker("Platform", selection: $platform) {
                        Text("All platforms").tag(String?.none)
                        ForEach(platforms, id: \.self) { Text($0).tag(String?.some($0)) }
                    }
                    Divider()
                    Button { Task { await model.rescanLibrary() } } label: {
                        Label("Rescan library", systemImage: "arrow.clockwise")
                    }
                } label: {
                    Image(systemName: platform == nil ? "line.3.horizontal.decrease.circle" : "line.3.horizontal.decrease.circle.fill")
                }
            }
        }
        .refreshable { await model.refreshAll() }
        .sheet(item: $chosen) { img in
            LoadIntoSlotSheet(image: img, fixedSlot: nil)
        }
    }
}

struct LibraryRow: View {
    let image: LibraryImage
    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: image.isFloppy ? "externaldrive" : (image.mac ? "opticaldisc.fill" : "opticaldisc"))
                .font(.title2)
                .foregroundStyle(.tint)
                .frame(width: 32)
            VStack(alignment: .leading, spacing: 3) {
                Text(image.displayTitle).font(.body.weight(.medium)).lineLimit(1)
                Text(image.path).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                HStack(spacing: 6) {
                    if !image.fileExtension.isEmpty { FormatBadge(text: image.fileExtension) }
                    if !image.format.isEmpty { FormatBadge(text: image.format) }
                    if let p = image.platform, !p.isEmpty { FormatBadge(text: p) }
                    if image.size > 0 {
                        Text(ByteCountFormatter.string(fromByteCount: image.size, countStyle: .file))
                            .font(.caption2).foregroundStyle(.secondary)
                    }
                }
            }
            Spacer()
            Image(systemName: "plus.circle").foregroundStyle(.tint)
        }
        .contentShape(Rectangle())
    }
}

/// "Load into Slot…" sheet.
/// - With an `image`: pick which slot to load it into.
/// - With a `fixedSlot`: pick which image to load into that slot (Swap).
struct LoadIntoSlotSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    let image: LibraryImage?
    let fixedSlot: String?
    @State private var search = ""

    var body: some View {
        NavigationStack {
            Group {
                if let image {
                    List {
                        Section {
                            LibraryRow(image: image)
                        }
                        Section("Load into slot") {
                            ForEach(model.slots) { slot in
                                Button {
                                    Task {
                                        await model.load(slot: slot.name, image: image)
                                        dismiss()
                                    }
                                } label: {
                                    slotRow(slot)
                                }
                            }
                        }
                    }
                } else if let fixedSlot {
                    List(candidates) { img in
                        Button {
                            Task {
                                await model.load(slot: fixedSlot, image: img)
                                dismiss()
                            }
                        } label: {
                            LibraryRow(image: img)
                        }
                        .buttonStyle(.plain)
                    }
                    .searchable(text: $search, prompt: "Search library")
                }
            }
            .navigationTitle(title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
            }
        }
        .presentationDetents([.medium, .large])
    }

    private var title: String {
        if let image { return "Load \(image.displayTitle)" }
        return "Swap \(fixedSlot ?? "")"
    }

    private var candidates: [LibraryImage] {
        guard !search.isEmpty else { return model.library }
        let q = search.lowercased()
        return model.library.filter { $0.path.lowercased().contains(q) || $0.label.lowercased().contains(q) }
    }

    private func slotRow(_ slot: Slot) -> some View {
        HStack {
            Image(systemName: slot.isInstall ? "wrench.and.screwdriver" : "opticaldiscdrive")
                .foregroundStyle(.tint)
            VStack(alignment: .leading) {
                Text(slot.name).foregroundStyle(.primary)
                Text(slot.isEmpty ? "Empty" : slot.displayTitle).font(.caption).foregroundStyle(.secondary)
            }
            Spacer()
            Image(systemName: "arrow.down.circle")
        }
    }
}
