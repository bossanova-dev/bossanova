import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// Security & access, as the web lays it out: the browsers approved for encrypted terminals
/// (managed on the web), the commands that approve and revoke credential devices, and the
/// person's API tokens.
struct SecurityPage: View {
  let model: AppModel
  @SharedReader(.organizations) var organizations
  @Dependency(\.backend) var router
  @Dependency(\.date.now) var now
  @State var tokens: [APIToken]?
  @State var error: String?
  @State var isNewShown = false
  @State var created: (name: String, plaintext: String)?
  @State var revoking: APIToken?

  static let credentialCommands: [(title: String, detail: String, command: String)] = [
    ("See every machine and its state", "Approved, waiting for approval or revoked", "boss account devices ls"),
    (
      "Approve a waiting machine", "Run it on an approved machine after comparing the fingerprint",
      "boss account devices approve <daemon-id> --fingerprint <fingerprint>"
    ),
    ("Revoke a machine", "It stops receiving credentials at once", "boss account devices revoke <daemon-id>"),
  ]

  var body: some View {
    SettingsPage("Security & access") {
      // A browser pairs itself with its own key, so the Mac names the browsers' page rather than
      // pairing one here.
      SettingsSection("Viewer devices") {
        SettingsRow("Browsers approved for encrypted terminals", description: "Approved and removed on the web, where each browser keeps its key") {
          Button { NSWorkspace.shared.open(webURL("settings/security")) } label: {
            Text("Open")
            Image(web: .ext, size: Scale.iconMd)
          }
          .ghostButton()
        }
      }
      SettingsSection("Credential devices") {
        ForEach(Self.credentialCommands, id: \.command) { row in
          SettingsCommandRow(title: row.title, description: row.detail, command: row.command)
        }
      }
      SettingsSection("API tokens") {
        if let created {
          SettingsSecretRow(title: "Your new token \(created.name)", value: created.plaintext) { self.created = nil }
        }
        ForEach(tokens?.filter { !$0.isRevoked } ?? []) { t in
          SettingsRow(t.name, description: t.summary(now: now)) {
            Button("Revoke", role: .destructive) { revoking = t }
              .pillButton(.danger, small: true)
              .accessibilityLabel("Revoke \(t.name)")
          }
        }
        SettingsEmptyRow(note: emptyNote) {
          Button { isNewShown = true } label: { ButtonLabel(title: "New token", icon: .plus) }.ghostButton()
        }
      }
    }
    .task { await reload() }
    .tokenSheet(isPresented: $isNewShown) {
      NewTokenView(model: model) { name, plaintext in
        created = (name, plaintext)
        Task { await reload() }
      }
    }
    .confirmationDialog(
      "Revoke \(revoking?.name ?? "")?", isPresented: Binding(get: { revoking != nil }, set: { if !$0 { revoking = nil } }),
      presenting: revoking
    ) { t in
      Button("Revoke Token", role: .destructive) { revoke(t) }
    } message: { _ in
      Text("Anything that uses it stops working at once.")
    }
  }

  /// The tokens group's note: loading, why they could not be read, or that there are none.
  var emptyNote: String {
    if let error { return error }
    guard let tokens else { return "Loading…" }
    return tokens.contains { !$0.isRevoked } ? "" : "No API tokens."
  }

  func webURL(_ path: String) -> URL {
    (model.account?.environment?.webURL ?? CloudEnvironment.production.webURL).appendingPathComponent(path)
  }

  func reload() async {
    do {
      tokens = try await router.current.apiTokens()
      error = nil
    } catch {
      self.error = "Your tokens could not be read. \(error.localizedDescription)"
    }
  }

  func revoke(_ t: APIToken) {
    Task {
      do {
        try await router.current.revokeAPIToken(id: t.id)
        await reload()
      } catch {
        self.error = Self.tokenError(error)
      }
    }
  }

  static func tokenError(_ error: Error) -> String {
    if let e = error as? BackendError, e.message.localizedCaseInsensitiveContains("exhausted") {
      return "Revoke an unused token first."
    }
    return error.localizedDescription
  }
}

/// The new-token form: a name, the organization it acts in, full or read-only access, and when it
/// expires. The plaintext comes back once, to the Security page.
struct NewTokenView: View {
  let model: AppModel
  let created: (String, String) -> Void
  @SharedReader(.organizations) var organizations
  @Dependency(\.backend) var router
  @Dependency(\.date.now) var now
  @Environment(\.dismiss) var dismiss
  @State var name = ""
  @State var organizationID = ""
  @State var access: TokenAccess = .full
  @State var expiry: TokenExpiry = .days90
  @State var isWorking = false
  @State var error: String?
  @Environment(\.settingsPageTop) var top

  init(model: AppModel, name: String = "", created: @escaping (String, String) -> Void) {
    self.model = model
    self.created = created
    _name = State(initialValue: name)
  }

  var org: Organization? { organizations.first { $0.id == organizationID } ?? organizations.first }

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp16) {
      SettingsSection("General") {
        SettingsRow("Name", description: "So you can tell your tokens apart") {
          TextField("Name", text: $name, prompt: Text("e.g. ci-deploy"))
            .labelsHidden()
            .accessibilityLabel("Name")
            .settingsField()
            .onSubmit { if canCreate { create() } }
        }
        SettingsRow("Organization", description: "The only organization the token can reach") {
          SettingsSelect(
            label: "Organization", selection: Binding(get: { org?.id ?? "" }, set: { organizationID = $0 }),
            options: organizations.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }.map { ($0.id, $0.name) })
        }
        SettingsRow("Access") {
          SettingsSelect(label: "Access", selection: $access, options: TokenAccess.allCases.map { ($0, $0.label) })
        }
        SettingsRow("Expires") {
          SettingsSelect(label: "Expires", selection: $expiry, options: TokenExpiry.allCases.map { ($0, $0.label) })
        }
      }
      SettingsFormButtons(error: error) {
        Button("Cancel") { dismiss() }.pillButton().keyboardShortcut(.cancelAction)
        Button("Create token", action: create)
          .pillButton(.accent)
          .keyboardShortcut(.defaultAction)
          .disabled(!canCreate)
      }
    }
    // The settings page's column, so the sheet reads as the web's New API token page.
    .padding(.horizontal, Scale.sp24)
    .padding(.top, top)
    .padding(.bottom, Scale.sp24)
    .frame(width: SettingsMetrics.column + 2 * Scale.sp24)
    .background(Palette.content)
  }

  var canCreate: Bool { !isWorking && !name.trimmingCharacters(in: .whitespaces).isEmpty && org != nil }

  func create() {
    guard let org else { return }
    let trimmed = name.trimmingCharacters(in: .whitespaces)
    isWorking = true
    error = nil
    Task {
      do {
        let p = try await router.current.permissions()
        let granted = access.grant(TokenAccess.held(all: p.all, effective: p.effective, isOwner: org.isOwner))
        guard !granted.isEmpty else {
          error = "Your permissions could not be read. Try again."
          isWorking = false
          return
        }
        let plaintext = try await router.current.createAPIToken(
          name: trimmed, organizationID: org.id, permissions: granted, expiresAt: expiry.date(from: now))
        created(trimmed, plaintext)
        dismiss()
      } catch {
        self.error = SecurityPage.tokenError(error)
      }
      isWorking = false
    }
  }
}
