import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// An organization's triggers, as the web's Triggers page lists them. Turning one on or off,
/// its recent runs, rotating an HTTP trigger's secret and deleting it are native; the trigger
/// form itself, with its filters and launch settings, opens on the web.
struct TriggersPage: View {
  let model: AppModel
  let organizationID: String
  @Dependency(\.backend) var router
  @SharedReader(.repositories) var repositories
  @SharedReader(.sessions) var list
  @State var triggers: [OrgTrigger]?
  @State var eventNames: [String: String] = [:]
  @State var error: String?
  @State var query = ""
  @State var opened: OrgTrigger?

  static let explanation =
    "A trigger starts a session when an event arrives: an HTTP request signed with its secret, or a GitHub event on one of this organization’s repositories."
  static let columns = [
    SettingsColumn(title: "Name", weight: 2.4), SettingsColumn(title: "Type"), SettingsColumn(title: "Repository"),
    SettingsColumn(title: "Fires on", weight: 1.4), SettingsColumn(title: "Status"),
  ]

  var shown: [OrgTrigger] {
    let q = query.trimmingCharacters(in: .whitespaces).lowercased()
    return (triggers ?? []).filter { q.isEmpty || $0.name.lowercased().contains(q) }
      .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
  }

  var body: some View {
    SettingsListPage("Triggers") {
      SettingsTools(placeholder: "Filter by name…", query: $query) {
        Button("New trigger") { NSWorkspace.shared.open(orgWebURL(model, organizationID, "triggers/new")) }.pillButton(.accent)
      }
    } content: {
      if let error {
        SettingsListEmpty(text: error)
      } else if let triggers {
        if triggers.isEmpty {
          SettingsListEmpty(text: Self.explanation)
        } else if shown.isEmpty {
          SettingsListEmpty(text: "No triggers match the filter.")
        } else {
          SettingsTable(columns: Self.columns, bands: [SettingsBand(label: "Triggers", rows: shown)], open: { opened = $0 }) { t in
            SettingsNameCell(avatar: .icon(.bolt), title: t.name, sub: t.id)
            SettingsCell(text: t.typeLabel)
            SettingsCell(text: Self.repoName(t.repoOriginURL), mark: repoMark(t.repoOriginURL))
            SettingsCell(text: t.firesOn(eventNames: eventNames))
            StatusDot(text: t.isEnabled ? "Enabled" : "Disabled", intent: t.isEnabled ? .success : .muted)
          }
        }
      } else {
        SettingsListEmpty(text: "Loading triggers…")
      }
    }
    .navigationDestination(item: $opened) { t in
      TriggerDetailPage(model: model, organizationID: organizationID, trigger: t, eventNames: eventNames) {
        Task { await reload() }
      }
    }
    .task { await reload() }
  }

  /// The repository's last path segment, as the web names one it has no display name for.
  static func repoName(_ originURL: String) -> String {
    Repository.key(originURL: originURL).split(separator: "/").last.map(String.init) ?? originURL
  }

  func repoMark(_ originURL: String) -> RepoMark? {
    guard !originURL.isEmpty else { return nil }
    return model.repoMarks(sessions: list.sessions, repositories: repositories)
      .mark(originURL: originURL, displayName: Self.repoName(originURL))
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
    SettingsPage(trigger.name, lede: error) {
      SettingsSection("General") {
        SettingsRow("Enabled", description: "Turned off, events no longer start sessions") {
          SettingsToggle(label: "Enabled", isOn: Binding(get: { trigger.isEnabled }, set: { setEnabled($0) }))
        }
        SettingsRow("Type") { SettingsValue(text: trigger.typeLabel) }
        SettingsRow("Repository") { SettingsValue(text: Repository.key(originURL: trigger.repoOriginURL)) }
        SettingsRow("Fires on") { SettingsValue(text: trigger.firesOn(eventNames: eventNames)) }
        if case .http(let path) = trigger.kind, !path.isEmpty {
          SettingsRow("Endpoint") { SettingsCode(text: path).frame(maxWidth: 360) }
        }
        if !trigger.managedBy.isEmpty {
          SettingsRow("Managed by") { SettingsValue(text: trigger.managedBy) }
        }
      }
      if case .http = trigger.kind {
        SettingsSection("Signing secret") {
          if let secret {
            SettingsSecretRow(
              title: "New secret", description: "Copy it now: it is not shown again. Senders using the old secret are refused from now on.",
              value: secret
            ) { self.secret = nil }
          } else {
            SettingsRow("Rotate the secret", description: "Requests signed with the current secret are refused once the new one is made") {
              Button("Rotate…") { confirm = .rotate }.pillButton(small: true)
            }
          }
        }
      }
      SettingsSection("Recent runs") {
        if let runs {
          if runs.isEmpty { SettingsEmptyRow(note: "Nothing has fired it yet.") }
          ForEach(runs) { r in TriggerRunRow(run: r, eventNames: eventNames, now: now) }
        } else {
          SettingsEmptyRow(note: "Loading runs…")
        }
      }
      SettingsSection("Danger zone") {
        SettingsRow("Edit the trigger", description: "Its filters and launch settings are edited on the web") {
          Button { NSWorkspace.shared.open(orgWebURL(model, organizationID, "triggers/\(trigger.id)")) } label: {
            Text("Edit in Browser")
            Image(web: .ext, size: Scale.iconMd)
          }
          .ghostButton()
        }
        SettingsRow("Delete trigger", description: "Events stop starting sessions. Sessions it already started stay") {
          Button("Delete…", role: .destructive) { confirm = .delete }.pillButton(.danger, small: true)
        }
      }
    }
    .settingsDrill(trigger.name)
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

/// One run: its outcome and the event that fired it, why, and how long ago.
struct TriggerRunRow: View {
  let run: TriggerRun
  let eventNames: [String: String]
  let now: Date

  var body: some View {
    SettingsRow(description: [run.reasonText, run.errorDetail].filter { !$0.isEmpty }.joined(separator: " · ")) {
      HStack(spacing: Scale.sp6) {
        StatusDot(text: run.status.label, intent: run.status.intent)
        if !run.eventType.isEmpty {
          Text("· \(eventNames[run.eventType] ?? run.eventType)").font(.system(size: Scale.fsMini)).foregroundStyle(Palette.cardSecondary)
        }
      }
    } control: {
      if let at = run.receivedAt {
        SettingsValue(text: RelativeTime.since(at, now: now) + " ago").help(at.formatted())
      }
    }
  }
}
