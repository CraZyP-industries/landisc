import SwiftUI
import LanDiscKit

struct RootView: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        Group {
            if model.isConnected {
                VStack(spacing: 0) {
                    if model.isDemoMode { DemoModeBanner() }
                    MainTabView()
                }
            } else {
                NavigationStack { ConnectView() }
            }
        }
        .overlay(alignment: .top) {
            if let banner = model.banner {
                BannerView(banner: banner)
                    .transition(.move(edge: .top).combined(with: .opacity))
                    .onTapGesture { model.banner = nil }
                    .task(id: banner.id) {
                        try? await Task.sleep(nanoseconds: 3_000_000_000)
                        if model.banner?.id == banner.id {
                            withAnimation { model.banner = nil }
                        }
                    }
            }
        }
        .animation(.spring(duration: 0.3), value: model.banner)
    }
}

struct BannerView: View {
    let banner: AppModel.Banner

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: icon)
            Text(banner.text).font(.subheadline).lineLimit(3)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(.regularMaterial, in: Capsule())
        .overlay(Capsule().stroke(color.opacity(0.4)))
        .foregroundStyle(color)
        .padding(.horizontal)
        .shadow(radius: 6, y: 2)
    }

    private var icon: String {
        switch banner.kind {
        case .success: return "checkmark.circle.fill"
        case .error: return "exclamationmark.triangle.fill"
        case .info: return "info.circle.fill"
        }
    }

    private var color: Color {
        switch banner.kind {
        case .success: return .green
        case .error: return .red
        case .info: return .accentColor
        }
    }
}

/// Subtle strip shown above every tab while Demo Mode is active.
struct DemoModeBanner: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "sparkles")
            VStack(alignment: .leading, spacing: 1) {
                Text("Demo Mode").font(.footnote.weight(.semibold))
                Text("Simulated server with sample discs. Nothing leaves this device.")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
            }
            Spacer(minLength: 8)
            Button("Use Real Server") { model.disconnect() }
                .font(.footnote.weight(.semibold))
                .buttonStyle(.bordered)
                .controlSize(.small)
        }
        .padding(.horizontal)
        .padding(.vertical, 8)
        .background(Color.accentColor.opacity(0.12))
        .overlay(alignment: .bottom) { Divider() }
        .accessibilityElement(children: .contain)
    }
}

struct MainTabView: View {
    var body: some View {
        TabView {
            NavigationStack { DiscsView() }
                .tabItem { Label("Discs", systemImage: "opticaldiscdrive") }
            NavigationStack { LibraryView() }
                .tabItem { Label("Library", systemImage: "books.vertical") }
            NavigationStack { AppsView() }
                .tabItem { Label("Apps", systemImage: "gamecontroller") }
            NavigationStack { BootClientsView() }
                .tabItem { Label("Boot & Clients", systemImage: "desktopcomputer") }
        }
    }
}

// MARK: - Connect

struct ConnectView: View {
    @EnvironmentObject var model: AppModel
    @StateObject private var discovery = BonjourDiscovery()
    @State private var address = ""
    @State private var password = ""
    @State private var name = ""
    @State private var connecting = false
    @State private var error: String?

    var body: some View {
        Form {
            Section {
                VStack(spacing: 6) {
                    Image(systemName: "opticaldisc.fill")
                        .font(.system(size: 52))
                        .foregroundStyle(.tint)
                    Text("LanDisc").font(.largeTitle.bold())
                    Text("Network CD-ROM changer").foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity)
                .listRowBackground(Color.clear)
            }

            Section {
                Button {
                    Task { await model.startDemo() }
                } label: {
                    HStack(spacing: 12) {
                        Image(systemName: "play.circle.fill")
                            .font(.title2)
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Try Demo Server").font(.body.weight(.semibold))
                            Text("Explore sample retro discs without a LanDisc server.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        Spacer()
                        Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.tertiary)
                    }
                }
                .accessibilityIdentifier("tryDemoServer")
            } footer: {
                Text("Demo Mode runs a simulated LanDisc server on this device, so you can try slots, swapping, the library, and apps without connecting to anything.")
            }

            if !model.savedServers.isEmpty {
                Section("Saved servers") {
                    ForEach(model.savedServers) { server in
                        Button {
                            connect(server.urlString, name: server.name, password: Keychain.password(for: server.id))
                        } label: {
                            HStack {
                                Image(systemName: "externaldrive.connected.to.line.below")
                                VStack(alignment: .leading) {
                                    Text(server.name).foregroundStyle(.primary)
                                    Text(server.urlString).font(.caption).foregroundStyle(.secondary)
                                }
                            }
                        }
                    }
                    .onDelete { idx in
                        for i in idx { model.forget(model.savedServers[i]) }
                    }
                }
            }

            Section {
                if discovery.servers.isEmpty {
                    HStack {
                        if discovery.isBrowsing { ProgressView().padding(.trailing, 6) }
                        Text(discovery.isBrowsing ? "Looking for LanDisc servers…" : "Discovery stopped")
                            .foregroundStyle(.secondary)
                    }
                }
                ForEach(discovery.servers) { s in
                    Button {
                        if let u = s.urlString { connect(u, name: s.name, password: password.isEmpty ? nil : password) }
                    } label: {
                        HStack {
                            Image(systemName: "bonjour")
                            VStack(alignment: .leading) {
                                Text(s.name).foregroundStyle(.primary)
                                Text(s.urlString ?? "Resolving…").font(.caption).foregroundStyle(.secondary)
                            }
                        }
                    }
                    .disabled(s.urlString == nil)
                }
            } header: {
                Text("Found on your network")
            } footer: {
                if let e = discovery.lastError { Text(e) }
                else { Text("Uses Bonjour (_landisc._tcp and _http._tcp). Allow Local Network access when iOS asks.") }
            }

            Section("Add a server manually") {
                TextField("Host or URL (e.g. landisc.local)", text: $address)
                    .keyboardType(.URL)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("Name (optional)", text: $name)
                SecureField("Password (optional)", text: $password)
                Button {
                    connect(address, name: name.isEmpty ? nil : name, password: password.isEmpty ? nil : password)
                } label: {
                    HStack {
                        Text("Connect")
                        if connecting { Spacer(); ProgressView() }
                    }
                }
                .disabled(address.trimmingCharacters(in: .whitespaces).isEmpty || connecting)
            }

            if let error {
                Section { Text(error).foregroundStyle(.red) }
            }
        }
        .navigationTitle("Connect")
        .navigationBarTitleDisplayMode(.inline)
        .onAppear { discovery.start() }
        .onDisappear { discovery.stop() }
    }

    private func connect(_ url: String, name: String?, password: String?) {
        connecting = true
        error = nil
        Task {
            error = await model.connect(urlString: url, name: name, password: password)
            connecting = false
        }
    }
}
