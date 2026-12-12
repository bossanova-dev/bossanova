import AppKit
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The daemons, as the web's Daemons list: a search over each machine, its active sessions and
/// whether it is online; an online one opens its settings. Outside an organization it opens on
/// this Mac's own bossd.
struct MachinesPage: View {
  let model: AppModel
  /// Set on an organization's Daemons page, which lists only its machines.
  var organizationID: String?
  @SharedReader(.machines) var allMachines
  @State var query = ""
  @State var opened: String?

  static let columns = [SettingsColumn(title: "Name", weight: 3), SettingsColumn(title: "Sessions"), SettingsColumn(title: "Status")]

  var machines: [Machine] { allMachines.filter { organizationID == nil || $0.organizationID == organizationID } }
  var shown: [Machine] {
    let q = query.trimmingCharacters(in: .whitespaces).lowercased()
    return machines.filter { q.isEmpty || $0.hostname.lowercased().contains(q) }
  }

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      contentBody
    } else {
      DeviceNotVerifiedNotice(
        model: model,
        webPath: organizationID.map { "\($0)/settings/daemons" } ?? "settings/daemons"
      )
      .navigationTitle("Daemons")
    }
  }

  var contentBody: some View {
    SettingsListPage("Daemons") {
      SettingsTools(placeholder: "Filter by name…", query: $query) { EmptyView() }
    } content: {
      if organizationID == nil, let d = model.daemon {
        SettingsSection("This Mac’s bossd") {
          SettingsRow("Status", description: d.phase.whyStopped) {
            StatusDot(text: d.phase.status, intent: d.phase == .running ? .success : .warning)
          }
          SettingsRow("Kept running by") { SettingsValue(text: d.isManagedByApp ? "This app" : "The boss CLI (Homebrew)") }
        }
        .frame(maxWidth: SettingsMetrics.column)
      }
      if machines.isEmpty {
        SettingsListEmpty(text: "No daemon runs this account’s repositories.")
      } else if shown.isEmpty {
        SettingsListEmpty(text: "No daemons match.")
      } else {
        SettingsTable(
          columns: Self.columns,
          bands: [SettingsBand(label: "Online", rows: shown.filter(\.isOnline)), SettingsBand(label: "Offline", rows: shown.filter { !$0.isOnline })],
          open: { m in if m.isOnline { opened = m.id } }
        ) { m in
          SettingsNameCell(avatar: .icon(.device), title: m.hostname, sub: m.id)
          SettingsCell(text: m.activeSessions == 1 ? "1 active session" : "\(m.activeSessions) active sessions")
          StatusDot(text: m.isOnline ? "Online" : "Offline", intent: m.isOnline ? .success : .muted)
        }
      }
    }
    .navigationDestination(item: $opened) { id in
      if let m = machines.first(where: { $0.id == id }) { MachineSettingsPage(model: model, machine: m) }
    }
  }
}

/// The repositories, as the web's Repositories list: a search over each repository, the daemons
/// that check it out and its default branch; each opens its settings.
struct RepositoriesPage: View {
  let model: AppModel
  /// Set on an organization's Repositories page, which lists only its repositories.
  var organizationID: String?
  @SharedReader(.repositories) var allRepositories
  @SharedReader(.machines) var machines
  @State var query = ""
  @State var opened: String?

  static let columns = [SettingsColumn(title: "Name", weight: 3), SettingsColumn(title: "Daemons", weight: 1.5), SettingsColumn(title: "Default branch")]

  var repositories: [Repository] {
    allRepositories.filter { organizationID == nil || $0.organizationID == organizationID }
  }
  var shown: [Repository] {
    let q = query.trimmingCharacters(in: .whitespaces).lowercased()
    return repositories.filter { q.isEmpty || "\($0.displayName) \($0.id)".lowercased().contains(q) }
  }

  static func webPath(organizationID: String?) -> String {
    organizationID.map { "\($0)/settings/repositories" } ?? "settings/repos"
  }

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      contentBody
    } else {
      DeviceNotVerifiedNotice(
        model: model,
        webPath: Self.webPath(organizationID: organizationID)
      )
      .navigationTitle("Repositories")
    }
  }

  var contentBody: some View {
    SettingsListPage("Repositories") {
      SettingsTools(placeholder: "Filter by name…", query: $query) { EmptyView() }
    } content: {
      if repositories.isEmpty {
        SettingsListEmpty(text: "No repositories are registered. Run `boss repo add` in one.")
      } else if shown.isEmpty {
        SettingsListEmpty(text: "No repositories match.")
      } else {
        SettingsTable(columns: Self.columns, bands: [SettingsBand(label: "Repositories", rows: shown)], open: { opened = $0.id }) { r in
          SettingsNameCell(avatar: .icon(.repo), title: r.displayName, sub: r.id)
          SettingsCell(text: daemons(r))
          SettingsCell(text: r.defaultBranch, isMono: true)
        }
      }
    }
    .navigationDestination(item: $opened) { id in
      if let r = repositories.first(where: { $0.id == id }) {
        RepoSettingsPage(model: model, repo: r, machines: machines.filter { r.machineRepoIDs[$0.id] != nil })
      }
    }
  }

  func daemons(_ r: Repository) -> String {
    r.machineRepoIDs.keys.compactMap { id in machines.first { $0.id == id }?.hostname }.sorted().joined(separator: ", ")
  }
}

/// One repository's settings on one machine: its name, commands, pull request automations and
/// what happens after a merge. A save names the version it edited, so a concurrent change is
/// refused rather than overwritten.
struct RepoSettingsPage: View {
  let model: AppModel
  let repo: Repository
  let machines: [Machine]
  @State var machineID: String?
  @State var settings: RepoSettings?
  @State var saved: RepoSettings?
  @State var error: String?
  @State var isSaving = false

  var currentMachine: String? { machineID ?? machines.first?.id ?? repo.machineRepoIDs.keys.sorted().first }

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      contentBody
    } else {
      DeviceNotVerifiedNotice(
        model: model,
        webPath: RepositoriesPage.webPath(organizationID: repo.organizationID.isEmpty ? nil : repo.organizationID)
      )
      .settingsDrill(repo.displayName)
    }
  }

  var contentBody: some View {
    SettingsPage(repo.displayName) {
      if machines.count > 1 {
        SettingsGroup {
          SettingsRow("Daemon", description: "Each daemon keeps its own settings for the repository") {
            SettingsSelect(
              label: "Daemon", selection: Binding(get: { currentMachine }, set: { machineID = $0 }),
              options: machines.map { (Optional($0.id), $0.hostname) })
          }
        }
      }
      if let b = Binding($settings) {
        RepoSettingsSections(repo: repo, settings: b)
        SettingsFormButtons(error: error) {
          Button("Revert") { settings = saved }.pillButton().disabled(settings == saved)
          Button(isSaving ? "Saving…" : "Save", action: save)
            .pillButton(.accent)
            .keyboardShortcut(.defaultAction)
            .disabled(settings == saved || isSaving)
        }
      } else if let error {
        SettingsGroup { SettingsEmptyRow(note: error) }
      } else {
        SettingsGroup { SettingsEmptyRow(note: "Loading…") }
      }
    }
    .settingsDrill(repo.displayName)
    .task(id: currentMachine) { await load() }
  }

  func load() async {
    guard let m = currentMachine else { return }
    do {
      let s = try await model.router.current.repoSettings(repo, machineID: m)
      settings = s
      saved = s
      error = nil
    } catch {
      self.error = error.localizedDescription
    }
  }

  func save() {
    guard let m = currentMachine, let s = settings else { return }
    isSaving = true
    let backend = model.router.current
    Task {
      do {
        try await backend.updateRepoSettings(repo, machineID: m, s)
        await load()
        model.banner = AppModel.Banner(text: "Saved \(s.displayName)", isError: false)
      } catch {
        self.error = error.localizedDescription
      }
      isSaving = false
    }
  }
}

/// A repository's settings, card by card.
struct RepoSettingsSections: View {
  let repo: Repository
  @Binding var settings: RepoSettings

  var body: some View {
    SettingsSection("General") {
      SettingsRow("Display name") { TextField("Display name", text: $settings.displayName).labelsHidden().accessibilityLabel("Display name").settingsField() }
      SettingsRow("Origin") { SettingsValue(text: repo.originURL) }
      SettingsRow("Trusted repository") { SettingsValue(text: settings.isTrusted ? "Yes" : "No") }
    }
    SettingsSection("Commands") {
      SettingsRow("Setup", description: "Runs in each new worktree") {
        TextField("Setup", text: $settings.setupScript).labelsHidden().accessibilityLabel("Setup").font(.system(size: Scale.fsSmall, design: .monospaced)).settingsField()
      }
      SettingsRow("Serve", description: "Starts the app for a session") {
        TextField("Serve", text: $settings.serveScript).labelsHidden().accessibilityLabel("Serve").font(.system(size: Scale.fsSmall, design: .monospaced)).settingsField()
      }
    }
    SettingsSection("Pull requests") {
      SettingsRow("Merge strategy") {
        SettingsSelect(label: "Merge strategy", selection: $settings.mergeStrategy, options: RepoSettings.MergeStrategy.allCases.map { ($0, $0.label) })
      }
      toggle("Mark ready and merge when checks pass", $settings.canAutoMerge)
      toggle("Merge Dependabot updates", $settings.canAutoMergeDependabot)
      toggle("Repair automatically", $settings.canAutoRepair)
      toggle("Keep branches current", $settings.shouldKeepBranchesCurrent)
    }
    SettingsSection("After merge") {
      toggle("Archive the session", $settings.shouldArchiveSessionsAfterMerge)
      toggle("Delete its branches", $settings.canAutoDeleteBranches)
    }
    SettingsSection("Agents") {
      toggle("Rotate accounts", $settings.canAutoRotate)
    }
  }

  func toggle(_ title: String, _ on: Binding<Bool>) -> some View {
    SettingsRow(title) { SettingsToggle(label: title, isOn: on) }
  }
}

/// One machine's daemon settings: name, worktrees, polling, default agent, notifications,
/// account rotation, review pages and diagnostics. Cloud control is shown, not edited: the
/// machine sets it.
struct MachineSettingsPage: View {
  let model: AppModel
  let machine: Machine
  @State var settings: MachineSettings?
  @State var saved: MachineSettings?
  @State var error: String?
  @State var isSaving = false

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      contentBody
    } else {
      DeviceNotVerifiedNotice(model: model, webPath: "settings/daemons")
        .settingsDrill(machine.hostname)
    }
  }

  var contentBody: some View {
    SettingsPage(machine.hostname) {
      if let b = Binding($settings) {
        MachineSettingsSections(settings: b)
        SettingsFormButtons(error: error) {
          Button("Revert") { settings = saved }.pillButton().disabled(settings == saved)
          Button(isSaving ? "Saving…" : "Save", action: save)
            .pillButton(.accent)
            .keyboardShortcut(.defaultAction)
            .disabled(settings == saved || isSaving)
        }
      } else if let error {
        SettingsGroup { SettingsEmptyRow(note: error) }
      } else {
        SettingsGroup { SettingsEmptyRow(note: "Loading…") }
      }
    }
    .settingsDrill(machine.hostname)
    .task(id: machine.id) { await load() }
  }

  func load() async {
    do {
      let s = try await model.router.current.machineSettings(machineID: machine.id)
      settings = s
      saved = s
      error = nil
    } catch {
      self.error = error.localizedDescription
    }
  }

  func save() {
    guard let s = settings else { return }
    isSaving = true
    let backend = model.router.current
    Task {
      do {
        try await backend.updateMachineSettings(machineID: machine.id, s)
        await load()
        model.banner = AppModel.Banner(text: "Saved \(machine.hostname)", isError: false)
      } catch {
        self.error = error.localizedDescription
      }
      isSaving = false
    }
  }
}

/// A machine's settings, card by card; a setting its daemon does not report is left out.
struct MachineSettingsSections: View {
  @Binding var settings: MachineSettings

  static let agents = ["antigravity", "claude", "codex", "opencode"]

  var body: some View {
    SettingsSection("General") {
      if settings.name != nil {
        SettingsRow("Name") {
          TextField("Name", text: Binding(get: { settings.name ?? "" }, set: { settings.name = $0 })).labelsHidden().accessibilityLabel("Name").settingsField()
        }
      }
      SettingsRow("Worktree folder", description: "Where each session's worktree is made") {
        TextField("Worktree folder", text: $settings.worktreeBaseDir).labelsHidden().accessibilityLabel("Worktree folder").font(.system(size: Scale.fsSmall, design: .monospaced)).settingsField()
      }
      SettingsRow("Poll every", description: "How often it checks pull requests and checks") {
        HStack(spacing: Scale.sp6) {
          SettingsValue(text: "\(settings.pollIntervalSeconds) seconds")
          Stepper("Poll every", value: $settings.pollIntervalSeconds, in: 10...600, step: 10).labelsHidden()
        }
      }
      if let n = settings.isNotificationsEnabled {
        optional("Desktop notifications", n) { settings.isNotificationsEnabled = $0 }
      }
      if let c = settings.cloudControl {
        SettingsRow("Cloud control", description: "Set on the machine itself") { SettingsValue(text: c) }
      }
    }
    SettingsSection("Agents") {
      SettingsRow("Default agent") {
        SettingsSelect(label: "Default agent", selection: $settings.defaultAgent, options: agentOptions)
      }
      if let r = settings.isAccountRotationEnabled {
        optional("Rotate accounts", r) { settings.isAccountRotationEnabled = $0 }
      }
    }
    if let p = settings.isProofPagesEnabled {
      SettingsSection("Review pages") {
        optional("Publish review pages", p) { settings.isProofPagesEnabled = $0 }
      }
    }
    SettingsSection("Diagnostics") {
      SettingsRow("Error reports") { SettingsToggle(label: "Error reports", isOn: $settings.isErrorTrackingEnabled) }
      SettingsRow("Usage analytics") { SettingsToggle(label: "Usage analytics", isOn: $settings.isEventTracingEnabled) }
    }
  }

  /// The four agents, and the machine's own default when it names another.
  var agentOptions: [(value: String, label: String)] {
    let known = Self.agents.map { ($0, AgentChoice.agentLabel($0)) }
    let current = settings.defaultAgent
    return (Self.agents + [""]).contains(current) ? known : known + [(current, current)]
  }

  func optional(_ title: String, _ on: Bool, set: @escaping (Bool) -> Void) -> some View {
    SettingsRow(title) { SettingsToggle(label: title, isOn: Binding(get: { on }, set: set)) }
  }
}
