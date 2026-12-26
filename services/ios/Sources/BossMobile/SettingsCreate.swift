import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

/// A new organization, then its General page.
struct NewOrganizationPage: View {
  let model: AppModel
  @Binding var path: [SettingsDestination]
  @SharedReader(.organizations) var organizations
  @State private var name = ""
  @State private var error: String?
  @State private var isCreating = false

  var body: some View {
    SettingsForm("New organization") {
      Section {
        TextField("Name", text: $name, prompt: Text("e.g. Acme")).accessibilityLabel("Name").autocorrectionDisabled().submitLabel(.done).onSubmit(create)
      } header: {
        Text("Name")
      } footer: {
        FootNote("Shown in the sidebar and on invitations")
      }
      if let error { Text(error).foregroundStyle(Token.red) }
    }
    .toolbar { SaveButton(title: "Create", isOff: isCreating, action: create) }
  }

  func create() {
    let wanted = name.trimmingCharacters(in: .whitespaces)
    if wanted.isEmpty { return error = "Give the organization a name" }
    if organizations.contains(where: { $0.name.lowercased() == wanted.lowercased() }) {
      return error = "You already have an organization called \(wanted)"
    }
    (error, isCreating) = (nil, true)
    Task {
      do {
        let made = try await model.router.current.createOrganization(name: wanted)
        try? await $organizations.load()
        path = [.org(made.id, "general")]
      } catch { self.error = error.localizedDescription }
      isCreating = false
    }
  }
}

/// Invites several people at once, all in one role. Addresses already in the organization are
/// skipped, and any that fail stay in the box to send again.
struct InviteSheet: View {
  let orgName: String
  let known: Set<String>
  let send: (String, Bool) async throws -> Void
  let sent: () -> Void
  @State private var text = ""
  @State private var isOwner = false
  @State private var error: String?
  @State private var isSending = false
  @Environment(\.dismiss) private var dismiss

  var body: some View {
    SheetFrame(title: "Invite to \(orgName)") {
      Form {
        Group {
          Section("Email") {
            TextField("Email", text: $text, prompt: Text(verbatim: "name@example.com, name2@example.com…"), axis: .vertical).accessibilityLabel("Email").lineLimit(3...8)
              .keyboardType(.emailAddress).textInputAutocapitalization(.never).autocorrectionDisabled()
          }
          Picker("Role", selection: $isOwner) {
            Text("Member").tag(false)
            Text("Owner").tag(true)
          }
          if let error { Text(error).foregroundStyle(Token.red) }
        }
        .listRowBackground(Palette.card)
      }
      .font(Face.body)
      .tokenForm()
      .toolbar { SaveButton(title: "Send", isOff: isSending, action: invite) }
    }
  }

  func invite() {
    let emails: [String]
    do { emails = try InviteEmails.parse(text).filter { !known.contains($0) } } catch { return self.error = error.localizedDescription }
    if emails.isEmpty { return error = "Everyone here is already in \(orgName)" }
    (error, isSending) = (nil, true)
    Task {
      var failed: [String] = []
      for email in emails {
        do { try await send(email, isOwner) } catch {
          failed.append(email)
          self.error = error.localizedDescription
        }
      }
      isSending = false
      if failed.count < emails.count { sent() }
      if failed.isEmpty { dismiss() } else { text = failed.joined(separator: ", ") }
    }
  }
}

/// A new webhook, or changes to one: where it posts, in what format and for which events.
struct WebhookSheet: View {
  let model: AppModel
  let organizationID: String
  let existing: OrgWebhook?
  let saved: (OrgWebhook, String?) -> Void
  @State private var draft: WebhookDraft
  @State private var formats: [WebhookChoice] = []
  @State private var events: [WebhookChoice]?
  @State private var isFullConfirmed = false
  @State private var error: String?
  @State private var isSaving = false
  @Environment(\.dismiss) private var dismiss

  init(model: AppModel, organizationID: String, existing: OrgWebhook? = nil, saved: @escaping (OrgWebhook, String?) -> Void) {
    (self.model, self.organizationID, self.existing, self.saved) = (model, organizationID, existing, saved)
    _draft = State(initialValue: existing.map(WebhookDraft.init) ?? WebhookDraft())
  }

  /// Full content leaves the encrypted setup, so turning it on asks first.
  var needsConfirm: Bool { draft.isFullContent && existing?.isFullContent != true }
  /// The formats offered, and the stored one when the server no longer lists it.
  var choices: [WebhookChoice] {
    formats.contains { $0.id == draft.format } ? formats : formats + [WebhookChoice(id: draft.format, label: draft.format)]
  }

  var body: some View {
    SheetFrame(title: existing == nil ? "New webhook" : "Edit webhook") {
      Form {
        Group {
          // First, where the keyboard cannot cover it.
          if let error { Text(error).foregroundStyle(Token.red) }
          general
          content
          Section("Events") {
            if let events {
              ForEach(events) { e in
                SetToggle(
                  e.label, e.detail,
                  isOn: Binding(
                    get: { draft.eventTypes.contains(e.id) },
                    set: { if $0 { draft.eventTypes.insert(e.id) } else { draft.eventTypes.remove(e.id) } }))
              }
            } else { ListNote(text: "Loading events…") }
          }
        }
        .listRowBackground(Palette.card)
      }
      .font(Face.body)
      .tokenForm()
      .toolbar { SaveButton(title: existing == nil ? "Create" : "Save", isOff: isSaving || (needsConfirm && !isFullConfirmed), action: save) }
      .task {
        do { (formats, events) = try await model.router.current.webhookChoices(organizationID: organizationID) } catch {
          events = []
          self.error = "The events could not be loaded. \(error.localizedDescription)"
        }
      }
    }
  }

  var general: some View {
    Section("General") {
      TextField("Name", text: $draft.name, prompt: Text("Name, e.g. Slack #builds")).accessibilityLabel("Name")
      TextField("Endpoint", text: $draft.url, prompt: Text(verbatim: "https://…")).accessibilityLabel("Endpoint").keyboardType(.URL)
        .textInputAutocapitalization(.never).autocorrectionDisabled()
      Picker("Format", selection: $draft.format) { ForEach(choices) { Text($0.label).tag($0.id) } }.disabled(formats.isEmpty)
      if existing != nil { SetToggle("Enabled", "A disabled webhook sends nothing", isOn: $draft.isEnabled) }
    }
  }

  var content: some View {
    Section {
      Picker("Content", selection: $draft.isFullContent) {
        Text("Metadata only").tag(false)
        Text("Full content").tag(true)
      }
      .onChange(of: draft.isFullContent) { isFullConfirmed = false }
      if needsConfirm {
        SetToggle("I understand", "Session titles and branch names will leave the encrypted setup", isOn: $isFullConfirmed)
      }
    } footer: {
      FootNote(draft.isFullContent ? WebhookDraft.fullContentWarning : "Sends IDs, status, PR link and a deep link to the session; no title or branch name")
    }
  }

  func save() {
    if let problem = draft.problem(isNew: existing == nil) { return error = problem }
    (error, isSaving) = (nil, true)
    Task {
      do {
        let r = try await model.router.current.saveWebhook(organizationID: organizationID, draft, existing: existing)
        saved(r.webhook, r.secret)
        dismiss()
      } catch { self.error = error.localizedDescription }
      isSaving = false
    }
  }
}

/// A form's one action, at the right of its bar.
struct SaveButton: ToolbarContent {
  let title: String
  let isOff: Bool
  let action: () -> Void
  var body: some ToolbarContent {
    ToolbarItem(placement: .confirmationAction) {
      Button(title, action: action).buttonStyle(.glassProminent).tint(Token.accent).disabled(isOff)
    }
  }
}
