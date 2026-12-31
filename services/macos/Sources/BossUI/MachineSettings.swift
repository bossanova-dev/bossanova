import AppKit
import BossApp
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
  /// Why the cloud is refusing this Mac, while it is.
  @State var refusal: FreePlanRefusal?
  @State var isTakingPlace = false
  /// The registered machines that are not connected; listed outside an organization only, since
  /// a registration does not name one here.
  @State var offline: [Machine] = []
  @State var isOfflineUnread = false
  /// What the cloud may do on this Mac; nil until it is read.
  @State var cloudAccess: CloudAccess?
  @State var removing: Machine?

  static let columns = [
    SettingsColumn(title: "Name", weight: 3),
    SettingsColumn(title: "Sessions"),
    SettingsColumn(title: "Encryption"),
    SettingsColumn(title: "Status"),
  ]

  static func encryptionLabel(_ on: Bool?) -> String {
    guard let on else { return "" }
    return on ? "On" : "Off"
  }

  var machines: [Machine] {
    let listed = allMachines.filter { organizationID == nil || $0.organizationID == organizationID }
    let ids = Set(allMachines.map(\.id))
    return listed + offline.filter { !ids.contains($0.id) }
  }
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
      .navigationTitle("Computers")
    }
  }

  /// Re-reads while the page is open: bossd asks the cloud again every minute, so the refusal
  /// clears on its own, and a machine that went off line shows as such.
  func followMachineAdmission() async {
    while !Task.isCancelled {
      refusal = (try? await model.thisMachine.freePlanRefusal()) ?? nil
      await readOffline()
      try? await Task.sleep(for: .seconds(15))
    }
  }

  func takePlace() {
    isTakingPlace = true
    Task {
      do {
        try await model.thisMachine.takeFreePlace()
        refusal = nil
        model.banner = AppModel.Banner(text: "Your browser and phone show this Mac now", isError: false)
      } catch { model.banner = AppModel.Banner(text: error.localizedDescription, isError: true) }
      isTakingPlace = false
    }
  }

  func readOffline() async {
    guard organizationID == nil else { return }
    do {
      offline = try await model.router.current.offlineMachines()
      isOfflineUnread = false
    } catch {
      isOfflineUnread = true
    }
  }

  static func lastConnected(_ m: Machine) -> String {
    m.lastConnectedAt.map { "Last connected \(SettingsDate.monthDay($0, now: Date()))" } ?? m.id
  }

  /// A machine the list above has no row for is offline and only registered.
  func isRegisteredOnly(_ m: Machine) -> Bool { !allMachines.contains { $0.id == m.id } }

  var contentBody: some View {
    SettingsListPage("Computers") {
      SettingsTools(placeholder: "Filter by name…", query: $query) { EmptyView() }
    } content: {
      if organizationID == nil, let d = model.daemon {
        SettingsSection("This Mac") {
          SettingsRow("Status", description: d.phase.whyStopped) {
            StatusDot(text: d.phase.status, intent: d.phase == .running ? .success : .warning)
          }
          SettingsRow("Kept running by") { SettingsValue(text: d.isManagedByApp ? "This app" : "Homebrew") }
          if let refusal {
            SettingsRow(FreePlanRefusal.title, description: refusal.detail) {
              Button("Start Cloud") { model.openExternal(model.webURL("subscribe")) }.pillButton(small: true)
              Button("Use this Mac instead", action: takePlace).pillButton(.accent, small: true).disabled(isTakingPlace)
            }
          }
          if let setting = model.cloudAccess, let access = Binding($cloudAccess) {
            CloudAccessRow(setting: setting, access: access)
          }
          if model.runBoss != nil { GitHubSettingsRow(model: model) }
        }
        .frame(maxWidth: SettingsMetrics.column)
      }
      if machines.isEmpty {
        SettingsListEmpty($allMachines.emptyNote("No computers yet. Open Bossanova on one and sign in, and it shows here."), model: model)
      } else if shown.isEmpty {
        SettingsListEmpty(text: "No computers match.")
      } else {
        SettingsTable(
          columns: Self.columns,
          bands: [SettingsBand(label: "Online", rows: shown.filter(\.isOnline)), SettingsBand(label: "Offline", rows: shown.filter { !$0.isOnline })],
          open: { m in if m.isOnline { opened = m.id } }
        ) { m in
          let registeredOnly = isRegisteredOnly(m)
          SettingsNameCell(avatar: .icon(.computer), title: m.hostname, sub: registeredOnly ? Self.lastConnected(m) : m.id)
          SettingsCell(text: registeredOnly ? "" : m.activeSessions == 1 ? "1 active session" : "\(m.activeSessions) active sessions")
          SettingsCell(text: Self.encryptionLabel(m.isEncryptionRequired))
          HStack(spacing: Scale.sp10) {
            StatusDot(text: m.isOnline ? "Online" : "Offline", intent: m.isOnline ? .success : .muted)
            if registeredOnly {
              Button("Remove…") { removing = m }.pillButton(.danger, small: true)
            }
          }
        }
      }
      // One failure is enough when neither list could be read.
      if isOfflineUnread, $allMachines.loadError == nil {
        SettingsListEmpty(text: "Offline computers couldn’t be read.", retry: readOffline)
      }
    }
    .navigationDestination(item: $opened) { id in
      if let m = machines.first(where: { $0.id == id }) { MachineSettingsPage(model: model, machine: m) }
    }
    .task { cloudAccess = try? await model.cloudAccess?.read() }
    .task { await followMachineAdmission() }
    .tokenSheet(item: $removing) { m in
      SettingsConfirmSheet(
        title: "Remove \(m.hostname)?",
        message: "It is signed out of the cloud; work on it keeps running. To add it again, open Bossanova on it and sign in.",
        confirmLabel: "Remove computer"
      ) {
        try await model.router.current.removeMachine(id: m.id)
        await readOffline()
      }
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
  @State var isAdding = false

  static let columns = [SettingsColumn(title: "Name", weight: 3), SettingsColumn(title: "Computers", weight: 1.5), SettingsColumn(title: "Default branch")]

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
      SettingsTools(placeholder: "Filter by name…", query: $query) {
        // Only the computer that keeps a repository can add it, and a cloud-only app runs none.
        if !model.isCloudOnly { Button("Add repository") { isAdding = true }.pillButton(.accent) }
      }
    } content: {
      if repositories.isEmpty {
        SettingsListEmpty($allRepositories.emptyNote("No repositories yet."), model: model)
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
    .tokenSheet(isPresented: $isAdding) {
      AddRepositorySheet(model: model) { _ in try? await $allRepositories.load() }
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
  @Environment(\.openWindow) var openWindow
  /// Whether this Mac trusts the repository; nil when it does not have it.
  @State var isTrusted: Bool?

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
          SettingsRow("Computer", description: "Each computer keeps its own settings for the repository") {
            SettingsSelect(
              label: "Computer", selection: Binding(get: { currentMachine }, set: { machineID = $0 }),
              options: machines.map { (Optional($0.id), $0.hostname) })
          }
        }
      }
      if let b = Binding($settings) {
        RepoSettingsSections(
          repo: repo, settings: b, trust: trustRow, updates: AnyView(GitHubUpdatesRow(model: model, repo: repo)),
          openSession: {
            model.open(sessionID: $0)
            openWindow(id: "main")
          }, changeRules: changeRules)
        SettingsFormButtons(error: error) {
          Button("Revert") { settings = saved }.pillButton().disabled(settings == saved)
          Button(isSaving ? "Saving…" : "Save", action: save)
            .pillButton(.accent)
            .keyboardShortcut(.defaultAction)
            .disabled(settings == saved || isSaving)
        }
      } else {
        SettingsGroup { SettingsReadRow(loading: "Loading…", error: error, read: load) }
      }
    }
    .settingsDrill(repo.displayName)
    .task(id: currentMachine) { await load() }
    .task(id: repo.id) { isTrusted = (try? await model.thisMachine.isTrusted(repositoryID: repo.id)) ?? nil }
  }

  var trustRow: AnyView {
    guard let isTrusted = Binding($isTrusted) else { return AnyView(EmptyView()) }
    return AnyView(TrustedRepositoryRow(machine: model.thisMachine, repo: repo, isTrusted: isTrusted))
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

  /// The rules alone changed, so what is typed elsewhere on the page stays.
  func changeRules(_ change: MergeRuleChange) {
    guard let m = currentMachine else { return }
    Task {
      guard await model.changeMergeRules(repo, machineID: m, change),
        let fresh = try? await model.router.current.repoSettings(repo, machineID: m), m == currentMachine
      else { return }
      settings?.adoptMergeRules(of: fresh)
      saved?.adoptMergeRules(of: fresh)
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
  var trust = AnyView(EmptyView())
  var updates = AnyView(EmptyView())
  var openSession: (String) -> Void = { _ in }
  var changeRules: (MergeRuleChange) -> Void = { _ in }
  @Dependency(\.date.now) var now

  var body: some View {
    SettingsSection("General") {
      SettingsRow("Display name") { TextField("Display name", text: $settings.displayName).labelsHidden().accessibilityLabel("Display name").settingsField() }
      SettingsRow("Origin") { SettingsValue(text: repo.originURL) }
      updates
      trust
    }
    SettingsSection("Commands") {
      SettingsRow("Setup", description: "Runs in each new session’s copy of the project") {
        TextField(settings.hasSealedScripts ? "Encrypted" : "Setup", text: $settings.setupScript).labelsHidden().accessibilityLabel("Setup").font(.system(size: Scale.fsSmall, design: .monospaced)).settingsField()
          .disabled(settings.hasSealedScripts)
      }
      SettingsRow("Serve", description: "Starts the app for a session") {
        TextField(settings.hasSealedScripts ? "Encrypted" : "Serve", text: $settings.serveScript).labelsHidden().accessibilityLabel("Serve").font(.system(size: Scale.fsSmall, design: .monospaced)).settingsField()
          .disabled(settings.hasSealedScripts)
      }
    }
    SettingsSection("New sessions") {
      SettingsRow("Copy private settings", description: "Gives new sessions your .env files that aren’t in git. Their agents can read them.") {
        SettingsToggle(label: "Copy private settings", isOn: $settings.shouldCopyEnvFiles)
      }
    }
    SettingsSection("Pull requests") {
      SettingsRow("Merge strategy") {
        SettingsSelect(label: "Merge strategy", selection: $settings.mergeStrategy, options: RepoSettings.MergeStrategy.allCases.map { ($0, $0.label) })
      }
      SettingsRow("Mark ready when checks pass", description: "Moves a draft pull request to ready for review. While off, it stays a draft until you or its agent says it’s ready") {
        SettingsToggle(label: "Mark ready when checks pass", isOn: $settings.canAutoMerge)
      }
      toggle("Repair automatically", $settings.canAutoRepair)
      toggle("Keep branches current", $settings.shouldKeepBranchesCurrent)
      if let stacks = Binding($settings.shouldStackSameCode) {
        SettingsRow("Stack sessions that change the same code", description: "Puts the newer pull request on top of the older one, so the two don’t conflict. Leaves reviewed ones, and sessions you started yourself, where they are") {
          SettingsToggle(label: "Stack sessions that change the same code", isOn: stacks)
        }
      }
    }
    MergeRulesSection(settings: $settings, now: now, openSession: openSession, change: changeRules)
    if let lookAfter = Binding($settings.lookAfter) { LookAfterSection(value: lookAfter) }
    SettingsSection("After merge") {
      SettingsRow("Archive the session", description: "Once its pull request merges, unless it has uncommitted work. Files git ignores are deleted") {
        SettingsToggle(label: "Archive the session", isOn: $settings.shouldArchiveSessionsAfterMerge)
      }
      toggle("Delete its branches", $settings.canAutoDeleteBranches)
    }
    SettingsSection("Automatic archiving", note: AutoArchiveReason.settingsNote) {
      SettingsRow("Archive after a closed pull request", description: "A day after it closes without merging") {
        SettingsToggle(label: "Archive after a closed pull request", isOn: $settings.shouldArchiveSessionsAfterPrClose)
      }
      SettingsRow("Archive idle sessions", description: "Sessions with no pull request, after 7 idle days") {
        SettingsToggle(label: "Archive idle sessions", isOn: $settings.shouldArchiveIdleSessions)
      }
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
  @State var agents: [String] = []
  @State var error: String?
  @State var isSaving = false
  @State var adder: AgentAdder?
  @State var removing: AddedAgent?
  /// A restart takes the machine offline for a moment, and its section follows it back.
  @State var hasBeenOnline = false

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
        MachineSettingsSections(
          settings: b,
          capabilities: model.capabilities,
          machineName: machine.hostname,
          setEncryptionRequired: { on in
            try await model.router.current.setEncryptionRequired(machineID: machine.id, on)
          },
          saved: $saved,
          error: $error,
          agents: agents,
          adder: adder,
          removeAgent: { removing = $0 }
        )
        SettingsFormButtons(error: error) {
          Button("Revert") { settings = saved }.pillButton().disabled(settings == saved)
          Button(isSaving ? "Saving…" : "Save", action: save)
            .pillButton(.accent)
            .keyboardShortcut(.defaultAction)
            .disabled(settings == saved || isSaving)
        }
      } else {
        SettingsGroup { SettingsReadRow(loading: "Loading…", error: error, read: load) }
      }
      if hasBeenOnline { SoftwareSection(model: model, machine: machine, isChangeable: settings?.isChangeable ?? true) }
    }
    .settingsDrill(machine.hostname)
    .onChange(of: machine.id, initial: true) { makeAdder() }
    .onChange(of: machine.isOnline, initial: true) { if machine.isOnline { hasBeenOnline = true } }
    .task(id: machine.id) { await load() }
    .tokenSheet(isPresented: Binding(get: { adder?.step != nil }, set: { if !$0 { adder?.step = nil } })) {
      if let adder {
        AddAgentSheet(
          adder: adder, machine: machine.hostname, isLocal: model.router.current.capabilities.contains(.localSurface), startSession: startSession)
      }
    }
    .tokenSheet(item: $removing) { a in
      SettingsConfirmSheet(
        title: "Remove \(a.title)?", message: AgentAdder.removalWarning(a, machine: machine.hostname), confirmLabel: "Remove agent"
      ) {
        try await adder?.remove(a)
      }
    }
  }

  func startSession(_ agent: AddedAgent) {
    adder?.step = nil
    model.newSessionStart = NewSessionStart(machineID: machine.id, agent: agent.name)
    model.isNewSessionShown = true
  }

  /// Made here and not in init, where its callbacks would hold a page not yet on screen.
  func makeAdder() {
    guard adder?.machineID != machine.id else { return }
    adder = AgentAdder(
      machineID: machine.id, backend: { model.router.current }, changed: { await readAgents() },
      say: { model.banner = AppModel.Banner(text: $0, isError: $1) })
  }

  /// The agents alone changed, so what is typed elsewhere on the page stays.
  func readAgents() async {
    guard let fresh = try? await model.router.current.machineSettings(machineID: machine.id), adder?.machineID == machine.id else { return }
    settings?.adoptAgents(of: fresh)
    saved?.adoptAgents(of: fresh)
    agents = (try? await model.router.current.agents(machineID: machine.id)) ?? agents
  }

  func load() async {
    do {
      let s = try await model.router.current.machineSettings(machineID: machine.id)
      settings = s
      saved = s
      error = nil
      agents = (try? await model.router.current.agents(machineID: machine.id)) ?? []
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
  let capabilities: BackendCapabilities
  let machineName: String
  let setEncryptionRequired: (Bool) async throws -> MachineSettings
  @Binding var saved: MachineSettings?
  @Binding var error: String?

  var agents: [String] = []
  var adder: AgentAdder?
  var removeAgent: (AddedAgent) -> Void = { _ in }

  var body: some View {
    let isLocked = !settings.isChangeable
    if isLocked { SettingsGroup { SettingsEmptyRow(note: MachineSettings.readOnlyNote) } }
    SettingsSection("General") {
      if settings.name != nil {
        SettingsRow("Name") {
          TextField("Name", text: Binding(get: { settings.name ?? "" }, set: { settings.name = $0 })).labelsHidden().accessibilityLabel("Name").settingsField()
        }
        .disabled(isLocked)
      }
      SettingsRow("Folder for session copies", description: "Each new session gets its own copy of the project here") {
        TextField("Folder for session copies", text: $settings.worktreeBaseDir).labelsHidden().accessibilityLabel("Folder for session copies").font(.system(size: Scale.fsSmall, design: .monospaced)).settingsField()
      }
      .disabled(isLocked)
      SettingsRow("Poll every", description: "How often it checks pull requests and checks") {
        HStack(spacing: Scale.sp6) {
          SettingsValue(text: "\(settings.pollIntervalSeconds) seconds")
          Stepper("Poll every", value: $settings.pollIntervalSeconds, in: 10...600, step: 10).labelsHidden()
        }
      }
      .disabled(isLocked)
      if let n = settings.isNotificationsEnabled {
        optional("Desktop notifications", n) { settings.isNotificationsEnabled = $0 }.disabled(isLocked)
      }
      if let c = settings.cloudControl {
        SettingsRow("Cloud access", description: "Changed only on that computer, in Bossanova’s settings") { SettingsValue(text: c) }
      }
      if settings.isEncryptionRequired != nil {
        MachineEncryptionRow(
          settings: $settings,
          capabilities: capabilities,
          machineName: machineName,
          setEncryptionRequired: setEncryptionRequired,
          saved: $saved,
          error: $error
        )
      }
    }
    SettingsSection("Agents") {
      SettingsRow("Default agent") {
        SettingsSelect(label: "Default agent", selection: $settings.defaultAgent, options: agentOptions)
      }
      if let adder { AddedAgentRows(adder: adder, agents: settings.addedAgents, remove: removeAgent) }
      if let r = settings.isAccountRotationEnabled {
        optional("Rotate accounts", r) { settings.isAccountRotationEnabled = $0 }
      }
    }
    .disabled(isLocked)
    if let left = Binding($settings.planLeft) { PlanLeftSection(value: left).disabled(isLocked) }
    if let p = settings.isProofPagesEnabled {
      SettingsSection("Review pages") {
        optional("Publish review pages", p) { settings.isProofPagesEnabled = $0 }
      }
      .disabled(isLocked)
    }
    SettingsSection("Diagnostics") {
      SettingsRow("Error reports") { SettingsToggle(label: "Error reports", isOn: $settings.isErrorTrackingEnabled) }
      SettingsRow("Usage analytics") { SettingsToggle(label: "Usage analytics", isOn: $settings.isEventTracingEnabled) }
    }
    .disabled(isLocked)
  }

  var agentOptions: [(value: String, label: String)] {
    AgentChoice.defaults(reported: agents, current: settings.defaultAgent).filter { !$0.isEmpty }.map { ($0, settings.title(ofAgent: $0)) }
  }

  func optional(_ title: String, _ on: Bool, set: @escaping (Bool) -> Void) -> some View {
    SettingsRow(title) { SettingsToggle(label: title, isOn: Binding(get: { on }, set: set)) }
  }
}

struct MachineEncryptionRow: View {
  @Binding var settings: MachineSettings
  let capabilities: BackendCapabilities
  let machineName: String
  let setEncryptionRequired: (Bool) async throws -> MachineSettings
  @Binding var saved: MachineSettings?
  @Binding var error: String?
  @State var pendingConfirmation: MachineEncryptionState.Confirmation?
  @State var isBusy = false

  var body: some View {
    if let state = MachineEncryptionState.resolve(
      capabilities: capabilities,
      isEncryptionRequired: settings.isEncryptionRequired,
      machineName: machineName
    ) {
      SettingsRow("Encryption required", description: state.description) {
        switch state.control {
        case .toggle(let isOn):
          SettingsToggle(
            label: "Encryption required",
            isOn: Binding(
              get: { isOn },
              set: { next in
                guard !isBusy, next != isOn else { return }
                switch state.toggleAction(requestedOn: next) {
                case .apply(let value): apply(value)
                case .confirm(let confirm): pendingConfirmation = confirm
                }
              }
            )
          )
          .disabled(isBusy)
        case .turnOnButton(let label):
          Button(label) {
            pendingConfirmation = state.confirmation
          }
          .pillButton(small: true)
          .disabled(isBusy)
        case .readOnly(let text):
          SettingsValue(text: text)
        }
      }
      .alert(
        pendingConfirmation?.title ?? "",
        isPresented: Binding(
          get: { pendingConfirmation != nil },
          set: { if !$0 { pendingConfirmation = nil } }
        ),
        presenting: pendingConfirmation
      ) { confirm in
        Button(confirm.confirmLabel, role: confirm.isDestructive ? .destructive : nil) {
          apply(confirm.targetValue)
        }
        Button("Cancel", role: .cancel) {}
      } message: { confirm in
        Text(confirm.message)
      }
    }
  }

  func apply(_ target: Bool) {
    isBusy = true
    error = nil
    Task {
      do {
        let returned = try await setEncryptionRequired(target)
        error = MachineEncryptionState.applyResponse(
          requestedOn: target,
          returned: returned,
          machineName: machineName,
          settings: &settings,
          saved: &saved
        )
      } catch let thrown {
        error = MachineEncryptionState.errorMessage(for: thrown)
      }
      isBusy = false
    }
  }
}
