import SwiftUI
import LanDiscKit

struct BootClientsView: View {
    @EnvironmentObject var model: AppModel
    @State private var showServers = false
    @State private var loadTarget: BootClient?

    var body: some View {
        List {
            Section("Server") {
                if model.isDemoMode {
                    Label("Demo Mode: simulated server with sample discs.", systemImage: "sparkles")
                        .font(.footnote)
                        .foregroundStyle(.tint)
                }
                if let s = model.status {
                    LabeledContent("Name", value: model.currentServer?.name ?? s.name)
                    LabeledContent("Address", value: model.currentServer?.urlString ?? "")
                    LabeledContent("Version", value: s.version)
                    LabeledContent("Uptime", value: Self.uptime(s.uptimeSeconds))
                    LabeledContent("Slots", value: "\(s.slots)")
                    LabeledContent("Library images", value: "\(s.images)")
                    if let used = s.cacheBytes, let max = s.cacheMax, max > 0 {
                        LabeledContent("View cache", value: "\(ByteCountFormatter.string(fromByteCount: used, countStyle: .file)) of \(ByteCountFormatter.string(fromByteCount: max, countStyle: .file))")
                    }
                    if !s.services.isEmpty {
                        HStack {
                            Text("Services")
                            Spacer()
                            ForEach(s.services.keys.sorted(), id: \.self) { k in
                                Text(k.uppercased())
                                    .font(.caption2.weight(.semibold))
                                    .padding(.horizontal, 6).padding(.vertical, 2)
                                    .background((s.services[k] == true ? Color.green : Color.secondary).opacity(0.15), in: Capsule())
                                    .foregroundStyle(s.services[k] == true ? Color.green : Color.secondary)
                            }
                        }
                    }
                    if let iqn = s.iscsiIQNPrefix {
                        LabeledContent("iSCSI", value: "\(iqn) (port \(s.iscsiPort ?? 3260))")
                    }
                } else {
                    Text("No status yet").foregroundStyle(.secondary)
                }
                Button("Switch or add server…") { showServers = true }
                Button(model.isDemoMode ? "Leave Demo Mode" : "Disconnect", role: .destructive) { model.disconnect() }
            }

            Section {
                if model.bootClients.isEmpty {
                    Text("No retro clients have been seen yet. Machines that PXE/iPXE boot or open the Mac boot page show up here.")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                ForEach(model.bootClients) { c in
                    BootClientRow(client: c) { loadTarget = c }
                }
            } header: {
                Text("Seen clients")
            }

            if !model.hardware.isEmpty {
                Section("Hardware catalog (\(model.hardware.count))") {
                    NavigationLink("Browse known hardware") {
                        HardwareListView(profiles: model.hardware)
                    }
                }
            }

            Section {
                LabeledContent("App", value: Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "0.1.0")
                Text("LanDisc by CraZyP Productions").font(.footnote).foregroundStyle(.secondary)
            } header: {
                Text("About")
            }
        }
        .navigationTitle("Boot & Clients")
        .refreshable { await model.refreshAll() }
        .sheet(isPresented: $showServers) {
            NavigationStack {
                ConnectView()
                    .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Done") { showServers = false } } }
            }
        }
        .confirmationDialog(loadTarget.map { "Load \($0.installer ?? "") into \(model.installSlotName)?" } ?? "",
                            isPresented: Binding(get: { loadTarget != nil }, set: { if !$0 { loadTarget = nil } }),
                            titleVisibility: .visible) {
            Button("Load installer") {
                if let c = loadTarget, let img = c.installer {
                    Task { await model.load(slot: model.installSlotName, path: img) }
                }
                loadTarget = nil
            }
        }
    }

    static func uptime(_ seconds: Int) -> String {
        let d = seconds / 86_400, h = (seconds % 86_400) / 3_600, m = (seconds % 3_600) / 60
        if d > 0 { return "\(d)d \(h)h \(m)m" }
        if h > 0 { return "\(h)h \(m)m" }
        return "\(m)m"
    }
}

struct BootClientRow: View {
    let client: BootClient
    let onLoad: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Image(systemName: isMac ? "desktopcomputer" : "pc")
                    .foregroundStyle(.tint)
                Text(client.displayName).font(.body.weight(.medium))
                if client.pinned {
                    Image(systemName: "pin.fill").font(.caption).foregroundStyle(.orange)
                }
                Spacer()
                if let seen = client.lastSeen {
                    Text(seen, style: .relative).font(.caption2).foregroundStyle(.secondary)
                }
            }
            Text(client.mac).font(.caption.monospaced()).foregroundStyle(.secondary)
            HStack(spacing: 6) {
                if let os = client.osFamily, !os.isEmpty { FormatBadge(text: os) }
                if let arch = client.arch, !arch.isEmpty { FormatBadge(text: arch) }
                if let p = client.platform, !p.isEmpty { FormatBadge(text: p) }
            }
            if let inst = client.installer {
                HStack {
                    Label(inst, systemImage: "wrench.and.screwdriver").font(.caption).lineLimit(1)
                    Spacer()
                    Button("Load installer", action: onLoad)
                        .buttonStyle(.bordered)
                        .controlSize(.small)
                }
            }
        }
        .padding(.vertical, 4)
    }

    private var isMac: Bool {
        let p = (client.platform ?? "").lowercased()
        return p.contains("mac") || (client.profile?.macEra?.isEmpty == false)
    }
}

struct HardwareListView: View {
    let profiles: [HardwareProfile]
    @State private var search = ""

    var body: some View {
        List(filtered) { p in
            VStack(alignment: .leading, spacing: 3) {
                Text(p.name).font(.body.weight(.medium))
                HStack(spacing: 6) {
                    if let e = p.era, !e.isEmpty { FormatBadge(text: e) }
                    ForEach(p.osFamilies ?? [], id: \.self) { FormatBadge(text: $0) }
                }
            }
        }
        .searchable(text: $search)
        .navigationTitle("Hardware")
    }

    private var filtered: [HardwareProfile] {
        guard !search.isEmpty else { return profiles }
        return profiles.filter { $0.name.localizedCaseInsensitiveContains(search) }
    }
}
