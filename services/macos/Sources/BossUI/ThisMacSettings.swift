import AppKit
import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

extension AppModel {
  /// This Mac's own service. A signed-in app shows the cloud's machines, but skills, agents and new
  /// repositories live on this Mac, so those ask it directly.
  var thisMacBackend: any BossBackend {
    @Dependency(\.backend) var router
    return account.flatMap { $0.isSignedIn ? $0.local() : nil } ?? router.current
  }
}

/// What the cloud may do on this Mac. Its page reads it, and leaves the row out when it can't.
struct CloudAccessRow: View {
  let setting: any CloudAccessSetting
  @Binding var access: CloudAccess
  @State var asked: CloudAccess?
  @State var error: String?

  var body: some View {
    SettingsRow("Cloud access", description: error ?? access.consequence) {
      SettingsSelect(
        label: "Cloud access", selection: Binding(get: { access }, set: { choose($0) }),
        options: CloudAccess.allCases.map { ($0, $0.label) })
    }
    .confirmationDialog(
      "Allow full access?", isPresented: Binding(get: { asked != nil }, set: { if !$0 { asked = nil } }), presenting: asked
    ) { wanted in
      Button("Allow Full Access") { save(wanted) }
    } message: { _ in
      Text(CloudAccess.fullWarning)
    }
  }

  func choose(_ wanted: CloudAccess) {
    guard wanted != access else { return }
    if wanted == .full { asked = wanted } else { save(wanted) }
  }

  func save(_ wanted: CloudAccess) {
    Task {
      do {
        try await setting.set(wanted)
        (access, error) = (wanted, nil)
      } catch { self.error = error.localizedDescription }
    }
  }
}

/// Whether this Mac trusts a repository's own configuration. Its page reads it, and leaves the row
/// out when this Mac does not have the repository.
struct TrustedRepositoryRow: View {
  let machine: any RepositoryTrust
  let repo: Repository
  @Binding var isTrusted: Bool
  @State var error: String?

  var body: some View {
    SettingsRow(
      "Trusted on this Mac", description: error ?? "Lets its sessions here use its connected tools, and secrets such as proof upload keys"
    ) {
      SettingsToggle(label: "Trusted on this Mac", isOn: Binding(get: { isTrusted }, set: { save($0) }))
    }
  }

  func save(_ on: Bool) {
    Task {
      do {
        try await machine.setTrusted(repositoryID: repo.id, on)
        (isTrusted, error) = (on, nil)
      } catch { self.error = error.localizedDescription }
    }
  }
}
