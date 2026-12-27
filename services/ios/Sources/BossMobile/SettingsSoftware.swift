import BossApp
import BossCore
import SwiftUI

/// The Bossanova a computer runs: its version, an update when there is one, and a restart.
struct SoftwareSection: View {
  let model: AppModel
  let machine: Machine
  @State private var updater: SoftwareUpdater?
  @State private var asking: Ask?

  private enum Ask { case update, restart }

  var body: some View {
    Section {
      if let updater { rows(updater) }
    } header: {
      CardTitle("Bossanova")
    } footer: {
      if let why = updater?.error { FootNote(why) }
    }
    .task(id: machine.id) {
      if updater?.machineID != machine.id { updater = make() }
      await updater?.load()
    }
  }

  @ViewBuilder private func rows(_ updater: SoftwareUpdater) -> some View {
    SetRow(updater.software.map { "Version \($0.version)" } ?? "Version", detail(updater)) {
      if updater.isBusy || (updater.software == nil && updater.error == nil) { Spinner(size: Scale.fs18, color: Palette.secondary) }
    }
    if !updater.isBusy, let new = updater.software?.update {
      RowButton("Update to \(new)…") { asking = .update }
        .asks("Update \(machine.hostname)?", "Update and restart", isAsking: isAsking(.update), warning: updater.software?.restartWarning) {
          await updater.update()
        }
    }
    RowButton("Restart Bossanova…") { asking = .restart }
      .disabled(updater.isBusy || updater.software == nil)
      .asks("Restart Bossanova on \(machine.hostname)?", "Restart", isAsking: isAsking(.restart), warning: updater.software?.restartWarning) {
        await updater.restart()
      }
  }

  private func isAsking(_ ask: Ask) -> Binding<Bool> {
    Binding(get: { asking == ask }, set: { if !$0, asking == ask { asking = nil } })
  }

  private func detail(_ updater: SoftwareUpdater) -> String? {
    guard let s = updater.software else { return updater.error == nil ? "Checking…" : "Not known" }
    return updater.isBusy && !s.isBusy ? "Waiting for it to come back…" : s.detail
  }

  private func make() -> SoftwareUpdater {
    SoftwareUpdater(
      machineID: machine.id, hostname: machine.hostname, backend: { model.router.current },
      say: { model.banner = AppModel.Banner(text: $0, isError: $1) })
  }
}

extension View {
  /// Asks at its own row before the computer goes offline.
  fileprivate func asks(
    _ title: String, _ confirm: String, isAsking: Binding<Bool>, warning: String?, action: @escaping @MainActor () async -> Void
  ) -> some View {
    confirmationDialog(title, isPresented: isAsking, titleVisibility: .visible) {
      Button(confirm) { Task { await action() } }
    } message: { Text(warning ?? "") }
  }
}
