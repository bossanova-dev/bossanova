import BossApp
import BossClient
import BossCore
import SwiftUI

/// How fast the repository's changes on GitHub show, and a row that makes them instant. On the free
/// plan there is no such row: Apple takes no app that sells a plan outside its own payments.
struct GitHubUpdatesRows: View {
  let model: AppModel
  let repo: Repository
  @State private var reader: GitHubUpdatesReader?
  @State private var isTurningOff = false

  var body: some View {
    if GitHubUpdates.applies(to: repo) {
      SetRow("GitHub updates", reader?.error ?? reader?.updates?.detail) {
        if let updates = reader?.updates { StatusDot(text: updates.label, intent: updates.intent) } else if reader?.error == nil { SetValue(text: "Checking…") }
      }
      .task(id: repo.id) {
        reader?.stop()
        let fresh = GitHubUpdatesReader(repository: repo, backend: { model.router.current }, open: { model.openExternal($0) })
        reader = fresh
        await fresh.load()
      }
      .onDisappear { reader?.stop() }
      if let updates = reader?.updates {
        if updates.isInstant {
          RowButton("Turn off instant updates") { isTurningOff = true }
            .confirmationDialog("Turn off instant updates for \(repo.displayName)?", isPresented: $isTurningOff, titleVisibility: .visible) {
              Button("Turn off", role: .destructive) { Task { await reader?.turnOff() } }
            } message: {
              Text(GitHubUpdates.turnOffMessage)
            }
        } else if let action = updates.action, !updates.needsCloud {
          RowButton(action) { Task { await reader?.openGitHub() } }
        }
      } else if reader?.error != nil {
        RowButton("Try again") { Task { await reader?.load() } }
      }
    }
  }
}
