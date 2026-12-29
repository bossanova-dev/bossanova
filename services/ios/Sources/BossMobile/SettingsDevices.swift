import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

/// Devices, as the web lists them: every computer, browser and phone that can open this account's
/// encrypted sessions, and whether this iPhone trusts each computer.
struct DevicesPage: View {
  let model: AppModel
  @SharedReader(.machines) private var machines
  @State private var comparing: DeviceList.Device?

  var body: some View {
    let list = model.devices
    SettingsForm("Devices", lede: "Computers, phones and browsers that can open your encrypted sessions.") {
      if let list {
        let waiting = list.toCompare
        if !waiting.isEmpty {
          Section {
            ForEach(waiting) { comparisonRow($0) }
          } header: {
            CardTitle("Check these computers")
          } footer: {
            FootNote("Their keys changed since this iPhone confirmed them. Check each one to open its terminals and send it files.")
          }
        }
        Section(titled: waiting.isEmpty ? "Devices" : "Trusted devices") {
          ForEach((list.devices ?? []).filter { !waiting.contains($0) }) { row($0) }
          ListState(error: list.error, count: list.devices?.count, loading: "Loading your devices…", empty: "No devices yet.", retry: list.reload)
        }
      } else {
        Section {
          RowWords(title: "Approve this iPhone first", detail: "Your devices show here once this iPhone is approved.")
          NavigationLink(value: SettingsDestination.security) { Text("Approve this iPhone…").foregroundStyle(Token.link) }
        }
      }
      Section {
        RowButton("Add or remove a device on the web") { model.openExternal(model.webURL("settings/devices")) }
      }
    }
    .task { await list?.reload() }
    .refreshable { await list?.reload() }
    .phoneSheet(item: $comparing, detents: [.large]) { ConfirmComputerSheet(device: $0, model: model) }
    .holdsBanner(model, while: list?.toCompare.isEmpty == false)
  }

  @ViewBuilder func row(_ d: DeviceList.Device) -> some View {
    let title = d.title(machines)
    let kind = d.isThisDevice ? "This iPhone" : d.kindWords
    let detail = [kind, model.devices?.letInIDs.contains(d.id) == true ? NewDevices.tag : nil, "added \(d.addedAt.formatted(.dateTime.day().month(.abbreviated)))"].compactMap { $0 }.joined(separator: " · ")
    SetRow(title, "\(detail)\n\(d.fingerprint)") {
      if d.trust == .trusted { StatusDot(text: "Trusted", intent: .success) }
    }
  }

  func comparisonRow(_ d: DeviceList.Device) -> some View {
    Across(gap: Scale.sp12) {
      ComparedComputer(device: d, cloudName: "\(d.cloudName(machines)).")
    } trailing: {
      if d.trust == .changed {
        Button("Key changed…") { comparing = d }.buttonStyle(.pill).accessibilityLabel("Key changed, fingerprint \(d.fingerprint)")
      } else {
        Button("Confirm…") { comparing = d }.buttonStyle(.pillPrimary).accessibilityLabel("Confirm fingerprint \(d.fingerprint)")
      }
    }
  }
}

/// A computer to compare, headed by the fingerprint of the key that would be kept. What the cloud
/// calls it comes under that and draws nothing outside its own lines.
struct ComparedComputer: View {
  let device: DeviceList.Device
  let cloudName: String

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp2) {
      Text(device.fingerprint)
        .font(.system(.subheadline, design: .monospaced).weight(.semibold))
        .foregroundStyle(Palette.title)
        .lineLimit(1)
        .minimumScaleFactor(0.3)
        .accessibilityLabel("Fingerprint \(device.fingerprint)")
      Text(cloudName).font(Face.mini).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true).clipped()
    }
    .padding(.vertical, Scale.sp3)
  }
}

/// One computer's fingerprint, large, for the person to compare with the one it prints about itself.
struct ConfirmComputerSheet: View {
  let device: DeviceList.Device
  let model: AppModel
  @SharedReader(.machines) private var machines
  @Environment(\.dismiss) private var dismiss
  @State private var isWorking = false
  @State private var error: String?

  /// The device as the list has it now, while the list still has the fingerprint this was opened for.
  var listed: DeviceList.Device? { model.devices?.listed(device) }

  var body: some View {
    let d = listed ?? device
    SheetFrame(title: d.trust == .changed ? "Key changed" : "Confirm a computer") {
      TokenForm {
        Section {
          Text(d.fingerprint)
            .font(.system(.title2, design: .monospaced).weight(.semibold))
            .minimumScaleFactor(0.3)
            .lineLimit(1)
            .frame(maxWidth: .infinity)
            .padding(.vertical, Scale.sp16)
            .textSelection(.enabled)
            .accessibilityLabel("Fingerprint \(d.fingerprint)")
        } header: {
          CardTitle(d.trust == .changed ? "New fingerprint" : "Fingerprint")
        } footer: {
          FootNote("\(d.cloudName(machines)), but only the fingerprint shows it is yours. You check it once.").clipped()
        }
        if listed == nil {
          ErrorNote(DeviceList.unlisted)
        } else if d.trust == .changed {
          Section {
            RowWords(
              title: "This computer has a different key",
              detail: "This iPhone confirmed another key for it before. That is expected if Bossanova was set up again there. If it wasn’t, leave this alone. You compare the new key before anything opens.")
            RowButton("Forget the old key") { act { try await $0.forget(d) } }
          }
        } else {
          Section {
            RowWords(title: "Compare it on the computer", detail: DeviceList.comparison)
          }
          Section {
            Button("It matches") {
              act {
                try await $0.confirm(d)
                dismiss()
              }
            }
            .buttonStyle(.widePrimary)
            .listRowSeparator(.hidden)
            Button("It doesn’t match") { dismiss() }.buttonStyle(.wide).listRowSeparator(.hidden)
          }
          .disabled(isWorking || d.fingerprint.isEmpty)
        }
        if listed != nil, let error { ErrorNote(error) }
      }
    }
    .holdsBanner(model)
  }

  func act(_ work: @escaping (DeviceList) async throws -> Void) {
    guard let list = model.devices else { return }
    isWorking = true
    error = nil
    Task {
      do { try await work(list) } catch { self.error = error.localizedDescription }
      isWorking = false
    }
  }
}

/// Keeps the banner off every screen while this one compares a fingerprint.
private struct BannerHold: ViewModifier {
  let model: AppModel
  let isComparing: Bool
  @State private var id = UUID()

  func body(content: Content) -> some View {
    content
      .onChange(of: isComparing, initial: true) { _, holds in
        if holds { model.comparisons.insert(id) } else { model.comparisons.remove(id) }
      }
      .onDisappear { model.comparisons.remove(id) }
  }
}

extension View {
  /// Shows no banner while this view is on screen and `isComparing`.
  func holdsBanner(_ model: AppModel, while isComparing: Bool = true) -> some View {
    modifier(BannerHold(model: model, isComparing: isComparing))
  }

  /// Reads the devices again, as something failed that a computer’s changed key explains.
  func findsUntrustedComputer(_ model: AppModel, when failed: Bool) -> some View {
    task(id: failed) { if failed { await model.devices?.reload() } }
  }
}
