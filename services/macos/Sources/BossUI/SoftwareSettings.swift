import BossApp
import BossCore
import SwiftUI

/// The Bossanova a computer runs: its version, an update when there is one, and a restart.
struct SoftwareSection: View {
  let model: AppModel
  let machine: Machine
  let isChangeable: Bool
  @State var updater: SoftwareUpdater?
  @State var asking: Ask?

  enum Ask: Identifiable {
    case update, restart
    var id: Self { self }
  }

  var body: some View {
    SettingsSection("Bossanova") {
      SettingsRow(updater?.software.map { "Version \($0.version)" } ?? "Version", description: detail) {
        if isWorking {
          ProgressView().controlSize(.small)
        } else if let new = updater?.software?.update {
          Button("Update to \(new)…") { asking = .update }.pillButton(.accent).disabled(!isChangeable)
        }
      }
      SettingsRow("Restart Bossanova", description: "Starts it again on the version it has") {
        Button("Restart…") { asking = .restart }.pillButton()
          .disabled(!isChangeable || isWorking || updater?.software == nil)
      }
      if let why = updater?.error {
        if updater?.software == nil {
          SettingsReadRow(loading: "", error: why) { await updater?.load() }
        } else {
          SettingsRow("That didn’t work", description: why) { EmptyView() }
        }
      }
    }
    .task(id: machine.id) {
      if updater?.machineID != machine.id { updater = make() }
      await updater?.load()
    }
    .tokenSheet(item: $asking) { ask in
      SettingsConfirmSheet(
        title: ask == .update ? "Update \(machine.hostname)?" : "Restart Bossanova on \(machine.hostname)?",
        message: updater?.software?.restartWarning ?? "", confirmLabel: ask == .update ? "Update and restart" : "Restart",
        isDestructive: false
      ) {
        // The section shows a refusal, and follows the computer after this sheet closes.
        if ask == .update { await updater?.update() } else { await updater?.restart() }
      }
    }
  }

  var isWorking: Bool { updater.map { $0.isBusy || ($0.software == nil && $0.error == nil) } ?? true }

  var detail: String {
    guard let updater, let s = updater.software else { return updater?.error == nil ? "Checking…" : "Not known" }
    return updater.isBusy && !s.isBusy ? "Waiting for it to come back…" : s.detail
  }

  func make() -> SoftwareUpdater {
    SoftwareUpdater(
      machineID: machine.id, hostname: machine.hostname, backend: { model.router.current },
      say: { model.banner = AppModel.Banner(text: $0, isError: $1) })
  }
}
