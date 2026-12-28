import SwiftUI
import LanDiscKit

struct ServersView: View {
    @EnvironmentObject var model: MacModel
    @StateObject private var bonjour = BonjourDiscovery()
    @State private var address = ""
    @State private var password = ""
    @State private var error: String?
    @State private var connecting = false

    var body: some View {
        Form {
            Section("Connected") {
                if let s = model.currentServer, model.isConnected {
                    LabeledContent("Server", value: s.name)
                    LabeledContent("Address", value: s.urlString)
                    Button("Disconnect") { model.disconnect() }
                } else {
                    Text("Not connected").foregroundStyle(.secondary)
                }
            }

            Section("Found on your network (Bonjour)") {
                if bonjour.servers.isEmpty {
                    Text(bonjour.isBrowsing ? "Looking for LanDisc servers..." : "No servers found.")
                        .foregroundStyle(.secondary)
                }
                ForEach(bonjour.servers) { s in
                    HStack {
                        VStack(alignment: .leading) {
                            Text(s.name)
                            Text(s.urlString ?? "Resolving...").font(.caption).foregroundStyle(.secondary)
                        }
                        Spacer()
                        Button("Connect") {
                            if let u = s.urlString { connect(u, name: s.name) }
                        }
                        .disabled(s.urlString == nil)
                    }
                }
                if let e = bonjour.lastError {
                    Text(e).font(.caption).foregroundStyle(.red)
                }
                Button("Search again") { bonjour.start() }
            }

            Section("Saved servers") {
                if model.savedServers.isEmpty {
                    Text("None yet.").foregroundStyle(.secondary)
                }
                ForEach(model.savedServers) { s in
                    HStack {
                        VStack(alignment: .leading) {
                            Text(s.name)
                            Text(s.urlString).font(.caption).foregroundStyle(.secondary)
                        }
                        Spacer()
                        Button("Connect") {
                            Task {
                                connecting = true
                                error = await model.connect(urlString: s.urlString, name: s.name, password: Keychain.password(for: s.id))
                                connecting = false
                            }
                        }
                        Button("Forget") { model.forget(s) }
                    }
                }
            }

            Section("Connect manually") {
                TextField("Server address", text: $address, prompt: Text("landisc.local:8080"))
                SecureField("Password (optional)", text: $password)
                HStack {
                    Button(connecting ? "Connecting..." : "Connect") { connect(address, name: nil) }
                        .disabled(address.isEmpty || connecting)
                        .keyboardShortcut(.defaultAction)
                }
                if let error {
                    Text(error).foregroundStyle(.red).font(.caption)
                }
                Text("Passwords are stored in your Keychain.")
                    .font(.caption).foregroundStyle(.secondary)
            }
        }
        .formStyle(.grouped)
        .frame(minWidth: 440, minHeight: 440)
        .onAppear { bonjour.start() }
        .onDisappear { bonjour.stop() }
    }

    private func connect(_ url: String, name: String?) {
        Task {
            connecting = true
            error = await model.connect(urlString: url, name: name, password: password.isEmpty ? nil : password)
            connecting = false
            if error == nil { password = "" }
        }
    }
}
