import BossApp
import BossClient
import BossCore
import SwiftUI

/// How fast the repository's changes on GitHub show, and the button that makes them instant, as the
/// web's repository page has them.
struct GitHubUpdatesRow: View {
  let model: AppModel
  let repo: Repository
  @State private var reader: GitHubUpdatesReader?
  @State private var asking: Question?

  enum Question: String, Identifiable {
    case turnOff, needsCloud
    var id: String { rawValue }
  }

  var body: some View {
    if GitHubUpdates.applies(to: repo) {
      SettingsRow("GitHub updates", description: reader?.error ?? reader?.updates?.detail) { control }
        .task(id: repo.id) {
          reader?.stop()
          let fresh = GitHubUpdatesReader(repository: repo, backend: { model.router.current }, open: { model.openExternal($0) })
          reader = fresh
          await fresh.load()
        }
        .onDisappear { reader?.stop() }
        .tokenSheet(item: $asking) { ask in
          switch ask {
          case .turnOff:
            SettingsConfirmSheet(
              title: "Turn off instant updates for \(repo.displayName)?", message: GitHubUpdates.turnOffMessage, confirmLabel: "Turn off"
            ) { await reader?.turnOff() }
          case .needsCloud:
            SettingsConfirmSheet(
              title: GitHubUpdates.needsCloudTitle, message: GitHubUpdates.needsCloudMessage, confirmLabel: "Start Cloud", isDestructive: false
            ) { model.openExternal(model.webURL("subscribe")) }
          }
        }
    }
  }

  @ViewBuilder var control: some View {
    if let updates = reader?.updates {
      StatusDot(text: updates.label, intent: updates.intent)
      if updates.isInstant {
        Button("Turn off") { asking = .turnOff }.ghostButton()
      } else if let action = updates.action {
        Button(action) { if updates.needsCloud { asking = .needsCloud } else { Task { await reader?.openGitHub() } } }.pillButton(small: true)
      }
    } else if reader?.error != nil {
      Button("Try again") { Task { await reader?.load() } }.pillButton(small: true)
    } else {
      SettingsValue(text: "Checking…")
    }
  }
}
