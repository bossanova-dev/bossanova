import AppKit
import BossClient
import BossCore
import Dependencies
import SwiftUI

/// An organization's session webhooks, owners only, as the web's Webhooks page lists them.
/// Turning one on or off, sending a test event, its recent deliveries, rotating its secret and
/// deleting it are native; the form that sets its URL, events and format opens on the web.
struct WebhooksPage: View {
  let model: AppModel
  let organizationID: String
  @Dependency(\.backend) var router
  @State var webhooks: [OrgWebhook]?
  @State var error: String?

  var body: some View {
    Form {
      Section {
        if let error {
          Text(error).foregroundStyle(Color.bossDanger)
        } else if let webhooks {
          if webhooks.isEmpty {
            Text("A webhook posts session events, such as a session needing you or merging, to an HTTPS endpoint, signed with its secret.")
              .foregroundStyle(Palette.secondary)
          }
          ForEach(webhooks) { w in
            NavigationLink(value: w) { WebhookRow(webhook: w) }
          }
        } else {
          Text("Loading webhooks…").foregroundStyle(Palette.secondary)
        }
      } header: {
        HStack {
          Text("Webhooks")
          Spacer()
          Button("New Webhook…") { NSWorkspace.shared.open(orgWebURL(model, organizationID, "webhooks/new")) }
            .linkButton()
        }
      }
    }
    .tokenForm()
    .navigationTitle("Webhooks")
    .navigationDestination(for: OrgWebhook.self) { w in
      WebhookDetailPage(model: model, organizationID: organizationID, webhook: w) { Task { await reload() } }
    }
    .task { await reload() }
  }

  func reload() async {
    do {
      webhooks = try await router.current.webhooks(organizationID: organizationID)
      error = nil
    } catch {
      self.error = "The webhooks could not be loaded. \(error.localizedDescription)"
    }
  }
}

/// A page of an organization's web settings.
@MainActor func orgWebURL(_ model: AppModel, _ organizationID: String, _ path: String) -> URL {
  let base = model.account?.environment?.webURL ?? CloudEnvironment.production.webURL
  return base.appendingPathComponent("\(organizationID)/settings/\(path)")
}

struct WebhookRow: View {
  let webhook: OrgWebhook

  var body: some View {
    HStack(spacing: 10) {
      Image(web: .link).foregroundStyle(Palette.secondary).frame(width: 18)
      VStack(alignment: .leading, spacing: 2) {
        Text(webhook.title).lineLimit(1)
        Text(webhook.sortedEventTypes.joined(separator: ", "))
          .font(Typography.rowSecondary)
          .foregroundStyle(Palette.secondary)
          .lineLimit(1)
      }
      Spacer()
      StatusDot(text: webhook.isEnabled ? "Enabled" : "Disabled", intent: webhook.isEnabled ? .success : .muted)
    }
  }
}

struct WebhookDetailPage: View {
  let model: AppModel
  let organizationID: String
  @State var webhook: OrgWebhook
  let changed: () -> Void
  @Dependency(\.backend) var router
  @Dependency(\.date.now) var now
  @Environment(\.dismiss) var dismiss
  @State var deliveries: [WebhookDelivery]?
  @State var secret: String?
  @State var error: String?
  @State var confirm: Action?

  enum Action: Identifiable { case rotate, delete; var id: Self { self } }

  init(model: AppModel, organizationID: String, webhook: OrgWebhook, changed: @escaping () -> Void) {
    self.model = model
    self.organizationID = organizationID
    _webhook = State(initialValue: webhook)
    self.changed = changed
  }

  var body: some View {
    Form {
      Section {
        Toggle("Enabled", isOn: Binding(get: { webhook.isEnabled }, set: { setEnabled($0) }))
          // A retire-only webhook can be turned off, never back on.
          .disabled(webhook.isRetireOnly && !webhook.isEnabled)
        LabeledContent("Endpoint") { Text(webhook.endpointName).textSelection(.enabled).lineLimit(1).truncationMode(.middle) }
        if !webhook.description.isEmpty { LabeledContent("Description", value: webhook.description) }
        LabeledContent("Events", value: webhook.sortedEventTypes.joined(separator: ", "))
        if !webhook.format.isEmpty { LabeledContent("Format", value: webhook.format) }
        if !webhook.managedBy.isEmpty { LabeledContent("Managed by", value: webhook.managedBy) }
        if webhook.isRetireOnly {
          Text(OrgWebhook.retireOnlyExplanation).font(Typography.rowSecondary).foregroundStyle(Palette.secondary)
        }
        if let error { Text(error).foregroundStyle(Color.bossDanger) }
      }
      if !webhook.isRetireOnly {
        Section("Signing secret") {
          if let secret {
            LabeledContent("New secret") {
              HStack {
                Text(secret).font(Typography.mono).textSelection(.enabled).lineLimit(1).truncationMode(.middle)
                Button("Copy") {
                  NSPasteboard.general.clearContents()
                  NSPasteboard.general.setString(secret, forType: .string)
                }
              }
            }
            Text("Copy it now: it is not shown again. Deliveries are signed with it from now on.")
              .font(Typography.rowSecondary)
              .foregroundStyle(Palette.secondary)
          } else {
            Button("Rotate Secret…") { confirm = .rotate }
          }
        }
      }
      Section {
        if let deliveries {
          if deliveries.isEmpty { Text("Nothing has been sent yet.").foregroundStyle(Palette.secondary) }
          ForEach(deliveries) { d in WebhookDeliveryRow(delivery: d, now: now) }
        } else {
          Text("Loading deliveries…").foregroundStyle(Palette.secondary)
        }
      } header: {
        HStack {
          Text("Recent deliveries")
          Spacer()
          if !webhook.isRetireOnly && webhook.isEnabled && !webhook.eventTypes.isEmpty {
            Menu("Send Test Event") {
              ForEach(webhook.sortedEventTypes, id: \.self) { type in
                Button(type) { sendTest(type) }
              }
            }
            .menuStyle(.borderlessButton)
            .fixedSize()
          }
        }
      }
      Section {
        if !webhook.isRetireOnly {
          Button("Edit in Browser…") { NSWorkspace.shared.open(orgWebURL(model, organizationID, "webhooks/\(webhook.id)")) }
        }
        Button("Delete Webhook…", role: .destructive) { confirm = .delete }
      }
    }
    .tokenForm()
    .navigationTitle(webhook.title)
    .task { await loadDeliveries() }
    .confirmationDialog(
      confirm == .delete ? "Delete “\(webhook.title)”?" : "Rotate the signing secret?",
      isPresented: Binding(get: { confirm != nil }, set: { if !$0 { confirm = nil } }),
      presenting: confirm
    ) { action in
      switch action {
      case .delete: Button("Delete", role: .destructive) { delete() }
      case .rotate: Button("Rotate") { rotate() }
      }
    } message: { action in
      switch action {
      case .delete: Text("Session events stop going to this endpoint.")
      case .rotate: Text("The endpoint must accept the new secret before the next delivery, or it will refuse it.")
      }
    }
  }

  func loadDeliveries() async {
    deliveries = (try? await router.current.webhookDeliveries(organizationID: organizationID, id: webhook.id)) ?? []
  }

  func setEnabled(_ on: Bool) {
    let before = webhook.isEnabled
    webhook.isEnabled = on
    Task {
      do {
        try await router.current.setWebhookEnabled(organizationID: organizationID, id: webhook.id, on)
        error = nil
        changed()
      } catch {
        webhook.isEnabled = before
        self.error = error.localizedDescription
      }
    }
  }

  func sendTest(_ type: String) {
    Task {
      do {
        let d = try await router.current.sendWebhookTest(organizationID: organizationID, id: webhook.id, eventType: type)
        deliveries = [d] + (deliveries ?? []).filter { $0.id != d.id }
        error = nil
      } catch {
        self.error = error.localizedDescription
      }
    }
  }

  func rotate() {
    Task {
      do {
        secret = try await router.current.rotateWebhookSecret(organizationID: organizationID, id: webhook.id)
        error = nil
      } catch {
        self.error = error.localizedDescription
      }
    }
  }

  func delete() {
    Task {
      do {
        try await router.current.deleteWebhook(organizationID: organizationID, id: webhook.id)
        changed()
        dismiss()
      } catch {
        self.error = error.localizedDescription
      }
    }
  }
}

struct WebhookDeliveryRow: View {
  let delivery: WebhookDelivery
  let now: Date

  var body: some View {
    HStack(alignment: .firstTextBaseline) {
      VStack(alignment: .leading, spacing: 2) {
        HStack(spacing: 4) {
          StatusDot(text: delivery.statusLabel, intent: delivery.statusIntent)
          Text("· \(delivery.eventType)\(delivery.isTest ? " (test)" : "")").font(Typography.rowSecondary).foregroundStyle(Palette.secondary)
        }
        Text("\(delivery.responseText) · \(delivery.attempts) \(delivery.attempts == 1 ? "attempt" : "attempts")")
          .font(Typography.rowSecondary)
        if !delivery.lastError.isEmpty {
          Text(delivery.lastError).font(Typography.rowSecondary).foregroundStyle(Color.bossDanger)
        }
      }
      Spacer()
      if let at = delivery.createdAt {
        Text(RelativeTime.since(at, now: now) + " ago").font(Typography.rowSecondary).foregroundStyle(Palette.secondary)
          .help(at.formatted())
      }
    }
  }
}
