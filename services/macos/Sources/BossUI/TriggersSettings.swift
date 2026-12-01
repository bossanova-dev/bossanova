import AppKit
import BossClient
import BossCore
import Dependencies
import SwiftUI

/// An organization's triggers, as the web's Triggers page lists them. Turning one on or off,
/// its recent runs, rotating an HTTP trigger's secret and deleting it are native; the trigger
/// form itself, with its filters and launch settings, opens on the web.
struct TriggersPage: View {
  let model: AppModel
  let organizationID: String
  @Dependency(\.backend) var router
  @State var triggers: [OrgTrigger]?
  @State var eventNames: [String: String] = [:]
  @State var error: String?

  var body: some View {
    Form {
      Section {
        if let error {
          Text(error).foregroundStyle(Color.bossDanger)
        } else if let triggers {
          if triggers.isEmpty {
            Text("A trigger starts a session when an event arrives: an HTTP request signed with its secret, or a GitHub event on one of this organization’s repositories.")
              .foregroundStyle(Palette.secondary)
          }
          ForEach(triggers) { t in
            NavigationLink(value: t) { TriggerRow(trigger: t, eventNames: eventNames) }
          }
        } else {
          Text("Loading triggers…").foregroundStyle(Palette.secondary)
        }
      } header: {
        HStack {
          Text("Triggers")
          Spacer()
          Button("New Trigger…") { NSWorkspace.shared.open(orgWebURL(model, organizationID, "triggers/new")) }
            .linkButton()
        }
      }
    }
    .tokenForm()
    .navigationTitle("Triggers")
    .navigationDestination(for: OrgTrigger.self) { t in
      TriggerDetailPage(model: model, organizationID: organizationID, trigger: t, eventNames: eventNames) {
        Task { await reload() }
      }
    }
    .task { await reload() }
  }

  func reload() async {
    do {
      triggers = try await router.current.triggers(organizationID: organizationID)
      error = nil
    } catch let e as BackendError where e.kind == .forbidden {
      error = "Triggers need an active Bossanova Cloud plan."
    } catch {
      self.error = "The triggers could not be loaded. \(error.localizedDescription)"
    }
    eventNames = (try? await router.current.triggerEventNames()) ?? [:]
  }
}

struct TriggerRow: View {
  let trigger: OrgTrigger
  let eventNames: [String: String]

  var body: some View {
    HStack(spacing: 10) {
      Image(web: .bolt).foregroundStyle(Palette.secondary).frame(width: 18)
      VStack(alignment: .leading, spacing: 2) {
        Text(trigger.name)
        Text("\(Repository.key(originURL: trigger.repoOriginURL).split(separator: "/").last.map(String.init) ?? trigger.repoOriginURL) · \(trigger.firesOn(eventNames: eventNames))")
          .font(Typography.rowSecondary)
          .foregroundStyle(Palette.secondary)
          .lineLimit(1)
      }
      Spacer()
      StatusDot(text: trigger.isEnabled ? "Enabled" : "Disabled", intent: trigger.isEnabled ? .success : .muted)
    }
  }
}

/// A colored dot and a word, as the web's settings tables mark status.
struct StatusDot: View {
  let text: String
  let intent: DisplayIntent

  var body: some View {
    HStack(spacing: 5) {
      Circle().fill(intent.color).frame(width: 7, height: 7)
      Text(text).foregroundStyle(Palette.secondary)
    }
    .font(Typography.rowSecondary)
  }
}

struct TriggerDetailPage: View {
  let model: AppModel
  let organizationID: String
  @State var trigger: OrgTrigger
  let eventNames: [String: String]
  let changed: () -> Void
  @Dependency(\.backend) var router
  @Dependency(\.date.now) var now
  @Environment(\.dismiss) var dismiss
  @State var runs: [TriggerRun]?
  @State var secret: String?
  @State var error: String?
  @State var confirm: Action?

  enum Action: Identifiable { case rotate, delete; var id: Self { self } }

  init(model: AppModel, organizationID: String, trigger: OrgTrigger, eventNames: [String: String], changed: @escaping () -> Void) {
    self.model = model
    self.organizationID = organizationID
    _trigger = State(initialValue: trigger)
    self.eventNames = eventNames
    self.changed = changed
  }

  var body: some View {
    Form {
      Section {
        Toggle("Enabled", isOn: Binding(get: { trigger.isEnabled }, set: { setEnabled($0) }))
        LabeledContent("Type", value: trigger.typeLabel)
        LabeledContent("Repository", value: Repository.key(originURL: trigger.repoOriginURL))
        LabeledContent("Fires on", value: trigger.firesOn(eventNames: eventNames))
        if case .http(let path) = trigger.kind, !path.isEmpty {
          LabeledContent("Endpoint") { Text(path).font(Typography.mono).textSelection(.enabled) }
        }
        if !trigger.managedBy.isEmpty {
          LabeledContent("Managed by", value: trigger.managedBy)
        }
        if let error { Text(error).foregroundStyle(Color.bossDanger) }
      }
      if case .http = trigger.kind {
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
            Text("Copy it now: it is not shown again. Senders using the old secret are refused from now on.")
              .font(Typography.rowSecondary)
              .foregroundStyle(Palette.secondary)
          } else {
            Button("Rotate Secret…") { confirm = .rotate }
          }
        }
      }
      Section("Recent runs") {
        if let runs {
          if runs.isEmpty { Text("Nothing has fired it yet.").foregroundStyle(Palette.secondary) }
          ForEach(runs) { r in TriggerRunRow(run: r, eventNames: eventNames, now: now) }
        } else {
          Text("Loading runs…").foregroundStyle(Palette.secondary)
        }
      }
      Section {
        Button("Edit in Browser…") { NSWorkspace.shared.open(orgWebURL(model, organizationID, "triggers/\(trigger.id)")) }
        Button("Delete Trigger…", role: .destructive) { confirm = .delete }
      }
    }
    .tokenForm()
    .navigationTitle(trigger.name)
    .task { runs = (try? await router.current.triggerRuns(id: trigger.id)) ?? [] }
    .confirmationDialog(
      confirm == .delete ? "Delete “\(trigger.name)”?" : "Rotate the signing secret?",
      isPresented: Binding(get: { confirm != nil }, set: { if !$0 { confirm = nil } }),
      presenting: confirm
    ) { action in
      switch action {
      case .delete: Button("Delete", role: .destructive, action: delete)
      case .rotate: Button("Rotate", action: rotate)
      }
    } message: { action in
      switch action {
      case .delete: Text("Events stop starting sessions. Sessions it already started stay.")
      case .rotate: Text("Requests signed with the current secret are refused once the new one is made.")
      }
    }
  }

  func setEnabled(_ on: Bool) {
    let before = trigger.isEnabled
    trigger.isEnabled = on
    Task {
      do {
        try await router.current.setTriggerEnabled(id: trigger.id, on)
        error = nil
        changed()
      } catch {
        trigger.isEnabled = before
        self.error = error.localizedDescription
      }
    }
  }

  func rotate() {
    Task {
      do {
        secret = try await router.current.rotateTriggerSecret(id: trigger.id)
        error = nil
      } catch {
        self.error = error.localizedDescription
      }
    }
  }

  func delete() {
    Task {
      do {
        try await router.current.deleteTrigger(id: trigger.id)
        changed()
        dismiss()
      } catch {
        self.error = error.localizedDescription
      }
    }
  }
}

struct TriggerRunRow: View {
  let run: TriggerRun
  let eventNames: [String: String]
  let now: Date

  var body: some View {
    HStack(alignment: .firstTextBaseline) {
      VStack(alignment: .leading, spacing: 2) {
        HStack(spacing: 4) {
          StatusDot(text: run.status.label, intent: run.status.intent)
          if !run.eventType.isEmpty {
            Text("· \(eventNames[run.eventType] ?? run.eventType)").font(Typography.rowSecondary).foregroundStyle(Palette.secondary)
          }
        }
        if !run.reasonText.isEmpty {
          Text(run.reasonText).font(Typography.rowSecondary)
        }
        if !run.errorDetail.isEmpty {
          Text(run.errorDetail).font(Typography.rowSecondary).foregroundStyle(Color.bossDanger)
        }
      }
      Spacer()
      if let at = run.receivedAt {
        Text(RelativeTime.since(at, now: now) + " ago").font(Typography.rowSecondary).foregroundStyle(Palette.secondary)
          .help(at.formatted())
      }
    }
  }
}
