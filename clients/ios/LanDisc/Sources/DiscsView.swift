import SwiftUI
import LanDiscKit

struct DiscsView: View {
    @EnvironmentObject var model: AppModel
    @State private var swapSlot: Slot?
    @State private var ejectCandidate: Slot?

    var body: some View {
        ScrollView {
            LazyVStack(spacing: 14) {
                ForEach(model.slots) { slot in
                    SlotCard(
                        slot: slot,
                        position: model.discPosition(slot),
                        isMultiDisc: model.isMultiDisc(slot),
                        onSwap: { swapSlot = slot },
                        onEject: { ejectCandidate = slot },
                        onNext: { Task { await model.nextDisc(slot: slot) } }
                    )
                }
                if model.slots.isEmpty && !model.isRefreshing {
                    EmptyState(icon: "opticaldiscdrive", title: "No slots", message: "Pull to refresh, or check the server.")
                }
            }
            .padding()
        }
        .background(Color(.systemGroupedBackground))
        .navigationTitle("Discs")
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                if model.isRefreshing { ProgressView() }
                else {
                    Button { Task { await model.refreshAll() } } label: { Image(systemName: "arrow.clockwise") }
                }
            }
        }
        .refreshable { await model.refreshAll() }
        .sheet(item: $swapSlot) { slot in
            LoadIntoSlotSheet(image: nil, fixedSlot: slot.name)
        }
        .confirmationDialog("Eject \(ejectCandidate?.name ?? "")?", isPresented: Binding(
            get: { ejectCandidate != nil },
            set: { if !$0 { ejectCandidate = nil } }
        ), titleVisibility: .visible) {
            Button("Eject", role: .destructive) {
                if let s = ejectCandidate { Task { await model.eject(slot: s.name) } }
                ejectCandidate = nil
            }
        }
        .task { await model.refreshSlots() }
    }
}

struct SlotCard: View {
    let slot: Slot
    let position: String?
    let isMultiDisc: Bool
    let onSwap: () -> Void
    let onEject: () -> Void
    let onNext: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .top, spacing: 14) {
                ZStack {
                    Circle()
                        .fill(slot.isEmpty ? Color(.tertiarySystemFill) : Color.accentColor.opacity(0.18))
                        .frame(width: 58, height: 58)
                    Image(systemName: slot.isInstall ? "wrench.and.screwdriver.fill" : "opticaldisc.fill")
                        .font(.system(size: 28))
                        .foregroundStyle(slot.isEmpty ? Color.secondary : Color.accentColor)
                        .rotationEffect(.degrees(slot.isEmpty ? 0 : 0))
                }
                VStack(alignment: .leading, spacing: 4) {
                    HStack {
                        Text(slot.name.uppercased())
                            .font(.caption.weight(.bold))
                            .foregroundStyle(.secondary)
                        Spacer()
                        StateBadge(state: slot.state)
                    }
                    Text(slot.displayTitle)
                        .font(.title3.weight(.semibold))
                        .lineLimit(2)
                    if !slot.image.isEmpty {
                        Text(slot.image).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                    }
                    HStack(spacing: 6) {
                        if let f = slot.format, !f.isEmpty { FormatBadge(text: f) }
                        if let position { FormatBadge(text: position) }
                    }
                    if let err = slot.lastError, !err.isEmpty {
                        Text(err).font(.caption).foregroundStyle(.red)
                    }
                }
            }
            HStack(spacing: 10) {
                Button(action: onSwap) {
                    Label(slot.isEmpty ? "Load" : "Swap", systemImage: "arrow.triangle.2.circlepath")
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent)
                Button(action: onNext) {
                    Label("Next Disc", systemImage: "forward.end.fill")
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.bordered)
                .disabled(!isMultiDisc)
                Button(role: .destructive, action: onEject) {
                    Label("Eject", systemImage: "eject.fill")
                        .labelStyle(.iconOnly)
                        .frame(minWidth: 28)
                }
                .buttonStyle(.bordered)
                .disabled(slot.isEmpty)
            }
            .controlSize(.regular)
        }
        .padding(16)
        .background(Color(.secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 18, style: .continuous))
        .shadow(color: .black.opacity(0.06), radius: 6, y: 2)
    }
}

struct StateBadge: View {
    let state: String
    var body: some View {
        Text(state.capitalized)
            .font(.caption2.weight(.semibold))
            .padding(.horizontal, 8).padding(.vertical, 3)
            .background(color.opacity(0.15), in: Capsule())
            .foregroundStyle(color)
    }
    private var color: Color {
        switch state {
        case "ready": return .green
        case "error": return .red
        default: return .secondary
        }
    }
}

struct FormatBadge: View {
    let text: String
    var body: some View {
        Text(text.uppercased())
            .font(.caption2.weight(.medium))
            .padding(.horizontal, 6).padding(.vertical, 2)
            .background(Color(.tertiarySystemFill), in: RoundedRectangle(cornerRadius: 5))
            .foregroundStyle(.secondary)
    }
}

struct EmptyState: View {
    let icon: String
    let title: String
    let message: String
    var body: some View {
        VStack(spacing: 8) {
            Image(systemName: icon).font(.system(size: 40)).foregroundStyle(.secondary)
            Text(title).font(.headline)
            Text(message).font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
        }
        .frame(maxWidth: .infinity)
        .padding(32)
    }
}
