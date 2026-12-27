import AppKit
import BossClient
import BossCore
import Dependencies
import SwiftUI

/// An organization's session webhooks, owners only, as the web's Webhooks page lists them:
/// each with its endpoint and events, whether it is on, and a test send. Turning one on or off,
/// its recent deliveries, rotating its secret and deleting it are native on its page; the form
/// that sets its URL, events and format opens on the web.
struct WebhooksPage: View {
  let model: AppModel
  let organizationID: String
  @Dependency(\.backend) var router
  @State var webhooks: [OrgWebhook]?
  @State var error: String?
  @State var opened: OrgWebhook?
  @State var sending: Set<String> = []

  var body: some View {
    SettingsPage("Webhooks") {
      SettingsGroup {
        ForEach(webhooks ?? []) { w in WebhookRow(webhook: w, isSending: sending.contains(w.id), open: { opened = w }, test: { sendTest(w) }) }
        SettingsEmptyRow(note: emptyNote) {
          if error != nil { Button("Try again") { Task { await reload() } }.pillButton(small: true) }
          Button { NSWorkspace.shared.open(orgWebURL(model, organizationID, "webhooks/new")) } label: {
            ButtonLabel(title: "New webhook", icon: .plus)
          }
          .ghostButton()
        }
      }
    }
    .navigationDestination(item: $opened) { w in
      WebhookDetailPage(model: model, organizationID: organizationID, webhook: w) { Task { await reload() } }
    }
    .task { await reload() }
  }

  var emptyNote: String {
    if let error { return error }
    guard let webhooks else { return "Loading webhooks…" }
    return webhooks.isEmpty ? "No webhooks." : ""
  }

  func reload() async {
    do {
      webhooks = try await router.current.webhooks(organizationID: organizationID)
      error = nil
    } catch {
      self.error = "The webhooks could not be loaded. \(error.localizedDescription)"
    }
  }

  /// Sends the webhook's first event as a test, and says what the endpoint answered.
  func sendTest(_ w: OrgWebhook) {
    guard let type = w.sortedEventTypes.first else { return }
    sending.insert(w.id)
    Task {
      do {
        let d = try await router.current.sendWebhookTest(organizationID: organizationID, id: w.id, eventType: type)
        model.banner = AppModel.Banner(text: "Test sent to \(w.title): \(d.responseText)", isError: d.statusIntent == .danger)
      } catch {
        model.banner = AppModel.Banner(text: error.localizedDescription, isError: true)
      }
      sending.remove(w.id)
    }
  }
}

/// A page of an organization's web settings.
@MainActor func orgWebURL(_ model: AppModel, _ organizationID: String, _ path: String) -> URL {
  let base = model.account?.environment?.webURL ?? CloudEnvironment.production.webURL
  return base.appendingPathComponent("\(organizationID)/settings/\(path)")
}

/// One webhook: its name, which opens its page, the endpoint and events under it, then whether it
/// is on and Send test.
struct WebhookRow: View {
  let webhook: OrgWebhook
  let isSending: Bool
  let open: () -> Void
  let test: () -> Void

  var body: some View {
    SettingsRow(
      description: webhook.isRetireOnly
        ? OrgWebhook.retireOnlyExplanation : "\(webhook.url) · \(webhook.sortedEventTypes.joined(separator: ", "))"
    ) {
      Button(webhook.title, action: open).buttonStyle(.plain).linkCursor().lineLimit(1)
    } control: {
      StatusDot(text: webhook.isEnabled ? "Enabled" : "Disabled", intent: webhook.isEnabled ? .success : .muted)
      if !webhook.isRetireOnly {
        Button("Send test", action: test)
          .ghostButton()
          .disabled(isSending || !webhook.isEnabled || webhook.eventTypes.isEmpty)
          .accessibilityLabel("Send a test to \(webhook.title)")
      }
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
  @State var deliveriesError: String?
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
    SettingsPage(webhook.title, lede: error) {
      SettingsSection("General") {
        SettingsRow("Enabled", description: webhook.isRetireOnly ? OrgWebhook.retireOnlyExplanation : nil) {
          SettingsToggle(label: "Enabled", isOn: Binding(get: { webhook.isEnabled }, set: { setEnabled($0) }))
            // A retire-only webhook can be turned off, never back on.
            .disabled(webhook.isRetireOnly && !webhook.isEnabled)
        }
        SettingsRow("Endpoint") { SettingsValue(text: webhook.endpointName).truncationMode(.middle) }
        if !webhook.description.isEmpty { SettingsRow("Description") { SettingsValue(text: webhook.description) } }
        SettingsRow("Events") { SettingsValue(text: webhook.sortedEventTypes.joined(separator: ", ")) }
        if !webhook.format.isEmpty { SettingsRow("Format") { SettingsValue(text: webhook.format) } }
        if !webhook.managedBy.isEmpty { SettingsRow("Managed by") { SettingsValue(text: webhook.managedBy) } }
      }
      if !webhook.isRetireOnly {
        SettingsSection("Signing secret") {
          if let secret {
            SettingsSecretRow(
              title: "New secret", description: "Copy it now: it is not shown again. Deliveries are signed with it from now on.",
              value: secret
            ) { self.secret = nil }
          } else {
            SettingsRow("Rotate the secret", description: "The endpoint must accept the new secret before the next delivery") {
              Button("Rotate…") { confirm = .rotate }.pillButton(small: true)
            }
          }
        }
      }
      SettingsSection("Recent deliveries") {
        if !webhook.isRetireOnly && webhook.isEnabled && !webhook.eventTypes.isEmpty {
          DropdownMenu(edge: .trailing) {
            ForEach(webhook.sortedEventTypes, id: \.self) { type in
              Button(type) { sendTest(type) }
            }
          } label: {
            SelectFace(text: "Send test event")
          }
          .buttonStyle(.plain)
          .fixedSize()
        }
      } content: {
        if let deliveries {
          if deliveries.isEmpty { SettingsEmptyRow(note: "Nothing has been sent yet.") }
          ForEach(deliveries) { d in WebhookDeliveryRow(delivery: d, now: now) }
        } else {
          SettingsReadRow(loading: "Loading deliveries…", error: deliveriesError) { await loadDeliveries() }
        }
      }
      SettingsSection("Danger zone") {
        if !webhook.isRetireOnly {
          SettingsRow("Edit the webhook", description: "Its URL, events and format are edited on the web") {
            Button { NSWorkspace.shared.open(orgWebURL(model, organizationID, "webhooks/\(webhook.id)")) } label: {
              Text("Edit in Browser")
              Image(web: .ext, size: Scale.iconMd)
            }
            .ghostButton()
          }
        }
        SettingsRow("Delete webhook", description: "Session events stop going to this endpoint") {
          Button("Delete…", role: .destructive) { confirm = .delete }.pillButton(.danger, small: true)
        }
      }
    }
    .settingsDrill(webhook.title)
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
    deliveriesError = nil
    do { deliveries = try await router.current.webhookDeliveries(organizationID: organizationID, id: webhook.id) } catch {
      deliveriesError = "The deliveries could not be loaded. \(error.localizedDescription)"
    }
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

/// One delivery: its outcome and event, the answer and attempts, and how long ago.
struct WebhookDeliveryRow: View {
  let delivery: WebhookDelivery
  let now: Date

  var body: some View {
    SettingsRow(
      description: ["\(delivery.responseText) · \(delivery.attempts) \(delivery.attempts == 1 ? "attempt" : "attempts")", delivery.lastError]
        .filter { !$0.isEmpty }.joined(separator: " · ")
    ) {
      HStack(spacing: Scale.sp6) {
        StatusDot(text: delivery.statusLabel, intent: delivery.statusIntent)
        Text("· \(delivery.eventType)\(delivery.isTest ? " (test)" : "")").font(.system(size: Scale.fsMini)).foregroundStyle(Palette.cardSecondary)
      }
    } control: {
      if let at = delivery.createdAt {
        SettingsValue(text: RelativeTime.since(at, now: now) + " ago").help(at.formatted())
      }
    }
  }
}
