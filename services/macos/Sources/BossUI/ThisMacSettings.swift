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

/// Adds a repository to this Mac: a folder already on it, an address to download from, or one the
/// person's other computers have.
struct AddRepositorySheet: View {
  let mac: any BossBackend
  /// Every repository the person can see, on this Mac or not.
  let known: [Repository]
  let added: () async -> Void
  @State var setup = RepoSetup()
  @State var address = ""
  @State var isWorking = false
  @State var error: String?
  @Environment(\.dismiss) var dismiss

  var missing: [Repository] { known.filter { !setup.onThisMac.contains($0.id) } }

  var body: some View {
    AccountFormSheet {
      SettingsSection("Add a repository to this Mac") {
        SettingsRow("A folder on this Mac", description: "A project you already have here") {
          Button("Choose…", action: pick).pillButton().disabled(isWorking)
        }
        SettingsRow("From GitHub", description: "Goes into the Code folder in your home folder") {
          TextField("Address", text: $address, prompt: Text("owner/name or a link"))
            .labelsHidden()
            .accessibilityLabel("Repository address")
            .settingsField()
            .onSubmit(download)
          Button("Add", action: download).pillButton(.accent).disabled(isWorking || RepoAddress.repository(address) == nil)
        }
      }
      if !missing.isEmpty {
        SettingsSection("On your other computers") {
          ForEach(missing) { r in
            SettingsRow(r.displayName, description: r.id) {
              Button("Add") { clone(r) }.pillButton(small: true).disabled(isWorking).accessibilityLabel("Add \(r.displayName)")
            }
          }
        }
      }
      SettingsFormButtons(error: error) {
        if isWorking { ProgressView().controlSize(.small) }
        Button("Done") { dismiss() }.pillButton().keyboardShortcut(.cancelAction)
      }
    }
    .task { await setup.loadThisMac(mac) }
  }

  func pick() {
    guard let url = RepoSetup.pickFolder() else { return }
    work { try await mac.registerRepository(path: url.path, name: url.lastPathComponent) }
  }

  func download() {
    guard !isWorking, let r = RepoAddress.repository(address) else { return }
    clone(r)
  }

  func clone(_ r: Repository) {
    let path = setup.path(for: r)
    work { try await mac.cloneRepository(r, to: path) }
  }

  func work(_ add: @escaping () async throws -> Repository) {
    (isWorking, error) = (true, nil)
    Task {
      do {
        _ = try await add()
        await added()
        dismiss()
      } catch { self.error = error.localizedDescription }
      isWorking = false
    }
  }
}
