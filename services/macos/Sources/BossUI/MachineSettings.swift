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
    SettingsListPage("Daemons") {
      SettingsTools(placeholder: "Filter by name…", query: $query) { EmptyView() }
    } content: {
      if organizationID == nil, let d = model.daemon {
        SettingsSection("This Mac’s bossd") {
          SettingsRow("Status", description: d.isRunning ? nil : d.detail) {
            StatusDot(text: d.isRunning ? "Running" : "Not running", intent: d.isRunning ? .success : .warning)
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

  var body: some View {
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

/// The agent accounts on each online machine, as the web's Agent accounts page: one row per
/// account naming its plan and machine, with its status; each opens its usage of the 5-hour and
/// 7-day limits.
struct AgentAccountsPage: View {
  let model: AppModel
  @SharedReader(.machines) var machines
  @State var accounts: [String: [AgentAccountInfo]] = [:]
  @State var errors: [String: String] = [:]
  @Dependency(\.date.now) var now

  var online: [Machine] { machines.filter(\.isOnline) }

  var body: some View {
    SettingsPage("Agent accounts", lede: errors.isEmpty ? nil : online.compactMap { m in errors[m.id].map { "\(m.hostname): \($0)" } }.joined(separator: "\n")) {
      SettingsSection("Local to one daemon") {
        ForEach(online) { m in
          ForEach(accounts[m.id] ?? []) { a in
            SettingsNavLink(icon: .sparkle, title: Self.title(a), description: "Only on \(m.hostname)", status: status(a)) {
              AgentAccountPage(account: a, machine: m, now: now)
            }
          }
        }
        SettingsEmptyRow(note: emptyNote) {
          Button { Task { await reload() } } label: { ButtonLabel(title: "Refresh usage", icon: .history) }.ghostButton()
        }
      }
    }
    .task(id: machines.map(\.id)) { await reload() }
  }

  /// `name · plan`, as the web titles an account; one with no plan names its provider.
  static func title(_ a: AgentAccountInfo) -> String {
    "\(a.label) · \(a.tier.isEmpty ? a.provider.capitalized : a.tier)"
  }

  var emptyNote: String {
    if accounts.isEmpty && errors.isEmpty { return online.isEmpty ? "No daemon is online to read accounts from." : "Loading accounts" }
    return online.allSatisfy { accounts[$0.id]?.isEmpty ?? true } ? "No agent accounts. Add one with `boss account add`." : ""
  }

  func status(_ a: AgentAccountInfo) -> SettingsNavRowLabel.Status {
    let (text, intent): (String, DisplayIntent) =
      if let until = a.cooldownUntil, until > now {
        ("Rate limited · resets in \(RelativeTime.since(now, now: until))", .warning)
      } else if !a.health.isEmpty, a.health != "ok" {
        (a.health.capitalized, .danger)
      } else {
        ("Active", .success)
      }
    return SettingsNavRowLabel.Status(text: text, intent: intent)
  }

  func reload() async {
    for m in machines where m.isOnline {
      do {
        accounts[m.id] = try await model.router.current.agentAccounts(machineID: m.id)
        errors[m.id] = nil
      } catch {
        errors[m.id] = error.localizedDescription
      }
    }
  }
}

/// One agent account: its plan and machine, then how much of each limit it has used.
struct AgentAccountPage: View {
  let account: AgentAccountInfo
  let machine: Machine
  let now: Date

  var body: some View {
    SettingsPage(account.label) {
      SettingsSection("Account") {
        SettingsRow("Provider") { SettingsValue(text: account.provider.capitalized) }
        if !account.tier.isEmpty { SettingsRow("Plan") { SettingsValue(text: account.tier) } }
        SettingsRow("Daemon") { SettingsValue(text: machine.hostname) }
        if !account.health.isEmpty { SettingsRow("Health") { SettingsValue(text: account.health.capitalized) } }
        if let until = account.cooldownUntil, until > now {
          SettingsRow("Cooling down", description: "It takes no new sessions until then") {
            SettingsValue(text: "for \(RelativeTime.since(now, now: until))")
          }
        }
      }
      SettingsSection("Usage") {
        if let u = account.usage5h { UsageRow(label: "5 hours", value: u, reset: account.reset5h, now: now) }
        if let u = account.usage7d { UsageRow(label: "7 days", value: u, reset: account.reset7d, now: now) }
        if account.usage5h == nil && account.usage7d == nil { SettingsEmptyRow(note: "No usage reported yet.") }
      }
    }
    .settingsDrill(account.label)
  }
}

/// A limit's row: its window, a bar of how much is used, and when it resets.
struct UsageRow: View {
  let label: String
  let value: Double
  let reset: Date?
  let now: Date

  var percent: Int { Int((value * 100).rounded()) }

  var body: some View {
    SettingsRow(label, description: reset.flatMap { $0 > now ? "Resets in \(RelativeTime.since(now, now: $0))" : nil }) {
      HStack(spacing: Scale.sp8) {
        GeometryReader { g in
          ZStack(alignment: .leading) {
            Capsule().fill(Token.btnHover)
            Capsule()
              .fill(value >= 0.9 ? Color.bossDanger : value >= 0.7 ? Color.bossWarning : Color.bossAccent)
              .frame(width: g.size.width * min(max(value, 0), 1))
          }
        }
        .frame(width: 160, height: 6)
        .accessibilityElement()
        .accessibilityLabel("\(label): \(percent) percent used")
        Text("\(percent)%").font(.system(size: Scale.fsMini)).monospacedDigit().foregroundStyle(Palette.cardSecondary).frame(width: 38, alignment: .trailing)
      }
    }
  }
}
