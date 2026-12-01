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
    Form {
      Section("Terminal viewers") {
        LabeledContent {
          Button("Open in Browser") { NSWorkspace.shared.open(webURL("settings/security")) }
        } label: {
          Text("Browsers approved for encrypted terminals")
          Text("Approved and removed on the web, where each browser keeps its key")
        }
      }
      Section {
        ForEach(Self.credentialCommands, id: \.command) { row in
          LabeledContent {
            CopyButton(text: row.command)
          } label: {
            Text(row.title)
            Text(row.command).font(Typography.mono).textSelection(.enabled)
            Text(row.detail)
          }
        }
      } header: {
        Text("Credential devices")
      } footer: {
        Text("An approved machine signs each change with its own key, so these run in a terminal, not here.")
      }
      Section {
        if let created {
          VStack(alignment: .leading, spacing: 6) {
            Text("“\(created.name)” is ready. Copy it now: it is not shown again.").fontWeight(.medium)
            HStack {
              Text(created.plaintext).font(Typography.mono).textSelection(.enabled).lineLimit(1).truncationMode(.middle)
              Spacer()
              CopyButton(text: created.plaintext)
              Button("Done") { self.created = nil }
            }
          }
        }
        if let error { Text(error).foregroundStyle(Color.bossDanger) }
        if let tokens {
          let live = tokens.filter { !$0.isRevoked }
          if live.isEmpty { Text("No API tokens.").foregroundStyle(Palette.secondary) }
          ForEach(live) { t in
            LabeledContent {
              Button("Revoke", role: .destructive) { revoking = t }
            } label: {
              Text(t.name)
              Text(t.summary(now: now))
            }
          }
        } else if error == nil {
          Text("Loading…").foregroundStyle(Palette.secondary)
        }
      } header: {
        HStack {
          Text("API tokens")
          Spacer()
          Button("New Token…") { isNewShown = true }.linkButton()
        }
      }
    }
    .tokenForm()
    .navigationTitle("Security & access")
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

struct CopyButton: View {
  let text: String
  @State var copied = false

  var body: some View {
    Button(copied ? "Copied" : "Copy") {
      NSPasteboard.general.clearContents()
      NSPasteboard.general.setString(text, forType: .string)
      copied = true
    }
    .help("Copy \(text)")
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

  init(model: AppModel, name: String = "", created: @escaping (String, String) -> Void) {
    self.model = model
    self.created = created
    _name = State(initialValue: name)
  }

  var org: Organization? { organizations.first { $0.id == organizationID } ?? organizations.first }

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      Text("New API token").font(.headline).padding([.horizontal, .top], 20)
      Form {
        TextField("Name", text: $name, prompt: Text("So you can tell your tokens apart"))
        Picker("Organization", selection: Binding(get: { org?.id ?? "" }, set: { organizationID = $0 })) {
          ForEach(organizations) { Text($0.name).tag($0.id) }
        }
        Picker("Access", selection: $access) {
          ForEach(TokenAccess.allCases, id: \.self) { Text($0.label).tag($0) }
        }
        .pickerStyle(.radioGroup)
        Picker("Expires", selection: $expiry) {
          ForEach(TokenExpiry.allCases, id: \.self) { Text($0.label).tag($0) }
        }
      }
      .tokenForm()
      if let error { Text(error).foregroundStyle(Color.bossDanger).padding(.horizontal, 20) }
      HStack {
        Spacer()
        Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
        Button("Create Token", action: create)
          .keyboardShortcut(.defaultAction)
          .primaryButton()
          .disabled(isWorking || name.trimmingCharacters(in: .whitespaces).isEmpty || org == nil)
      }
      .padding(20)
    }
    .frame(width: 460)
  }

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
