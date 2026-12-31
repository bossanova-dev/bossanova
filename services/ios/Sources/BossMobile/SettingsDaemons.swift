import BossApp
import BossClient
import BossCore
import Dependencies
import Sharing
import SwiftUI

/// The daemons, online first; an offline one that is only registered can be removed.
struct DaemonsPage: View {
  let model: AppModel
  var organizationID: String?
  @SharedReader(.machines) var all
  @State private var query = ""
  @State private var offline: [Machine] = []
  @State private var isOfflineUnread = false
  @State private var removing: Machine?
  @State private var opened: Machine?

  var machines: [Machine] {
    let listed = all.filter { organizationID == nil || $0.organizationID == organizationID }
    let ids = Set(all.map(\.id))
    let q = query.trimmingCharacters(in: .whitespaces).lowercased()
    return (listed + offline.filter { !ids.contains($0.id) }).filter { q.isEmpty || $0.hostname.lowercased().contains(q) }
  }

  var body: some View {
    if model.capabilities.contains(.machineContent) { list } else { NotVerifiedNote(model: model).navigationTitle("Computers") }
  }

  var list: some View {
    SettingsForm("Computers") {
      let online = machines.filter(\.isOnline)
      let away = machines.filter { !$0.isOnline }
      if machines.isEmpty { NoRows($all, query.isEmpty ? "No computer runs this account’s repositories." : "No computers match.", model: model) }
      if !online.isEmpty {
        Section(titled: "Online") {
          ForEach(online) { m in
            Button { opened = m } label: {
              SetRow(m.hostname, detail(m)) {
                StatusDot(text: "", intent: .success)
                Image(systemName: "chevron.forward").font(Face.mini.weight(.semibold)).foregroundStyle(Palette.tertiary)
              }
              .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
          }
        }
      }
      // One failure is enough when neither list could be read.
      let isOfflineUnread = isOfflineUnread && $all.loadError == nil
      if !away.isEmpty || isOfflineUnread {
        Section(titled: "Offline") {
          ForEach(away) { m in
            let isRegisteredOnly = !all.contains { $0.id == m.id }
            SetRow(m.hostname, isRegisteredOnly ? m.lastConnectedAt.map { "Last connected \(Day.short($0))" } : detail(m)) {
              if isRegisteredOnly { Button("Remove…") { removing = m }.buttonStyle(.pill) } else { StatusDot(text: "", intent: .muted) }
            }
            .swipeActions(allowsFullSwipe: false) {
              if isRegisteredOnly { Button { removing = m } label: { Label(menu: "Remove…", .x) }.tint(Token.redFill) }
            }
          }
          if isOfflineUnread { ErrorNote("Your offline computers couldn’t be read.") { Task { await readOffline() } } }
        }
      }
    }
    .searchable(text: $query, prompt: "Filter by name…")
    // Apart from its row, which goes while the computer restarts from its own page.
    .navigationDestination(isPresented: Binding(get: { opened != nil }, set: { if !$0 { opened = nil } })) {
      if let opened { MachinePage(model: model, machine: opened) }
    }
    .task { await readOffline() }
    .refreshable {
      try? await $all.load()
      await readOffline()
    }
    .confirmationDialog(
      "Remove \(removing?.hostname ?? "")?", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
      titleVisibility: .visible, presenting: removing
    ) { m in
      Button("Remove computer", role: .destructive) {
        model.write("Removed \(m.hostname)") {
          try await $0.removeMachine(id: m.id)
          await readOffline()
        }
      }
    } message: { _ in
      Text("It is signed out of Bossanova Cloud, and work on it keeps running. To add it again, sign in with Bossanova on that computer.")
    }
  }

  func detail(_ m: Machine) -> String {
    let sessions = m.activeSessions == 1 ? "1 active session" : "\(m.activeSessions) active sessions"
    return m.isEncryptionRequired == true ? "\(sessions) · Encrypted" : sessions
  }

  func readOffline() async {
    guard organizationID == nil else { return }
    do {
      offline = try await model.router.current.offlineMachines()
      isOfflineUnread = false
    } catch { isOfflineUnread = true }
  }
}

/// One daemon's settings. A setting its daemon does not report is left out.
struct MachinePage: View {
  let model: AppModel
  let machine: Machine
  @State private var settings: MachineSettings?
  @State private var saved: MachineSettings?
  @State private var error: String?
  @State private var isSaving = false
  @State private var isAskingEncryption = false

  @State private var agents: [String] = []
  @State private var adder: AgentAdder?
  @State private var removing: AddedAgent?
  /// Set as the agent's sheet closes, and opened once it has.
  @State private var start: NewSessionStart?
  @State private var isNewSessionShown = false

  var body: some View {
    if model.capabilities.contains(.machineContent) { form } else { NotVerifiedNote(model: model).navigationTitle(machine.hostname) }
  }

  var form: some View {
    SettingsForm(machine.hostname) {
      if let error { ErrorNote(error, retry: settings == nil ? { Task { await load() } } : nil) }
      if let s = Binding($settings) { sections(s) } else if error == nil { LoadingNote() }
      if machine.isOnline { SoftwareSection(model: model, machine: machine) }
    }
    .toolbar { SaveButton(isShown: settings != saved, isBusy: isSaving, action: save) }
    .asksBeforeLeaving(settings != saved) { settings = saved }
    .onChange(of: machine.id, initial: true) { makeAdder() }
    .task(id: machine.id) { await load() }
    .phoneSheet(
      isPresented: Binding(get: { adder?.step != nil }, set: { if !$0 { adder?.step = nil } }), detents: [.large],
      onDismiss: { isNewSessionShown = start != nil }
    ) {
      if let adder { AddAgentSheet(adder: adder, machine: machine.hostname, startSession: startSession) }
    }
    .phoneSheet(isPresented: $isNewSessionShown, detents: [.large]) { NewSessionSheet(model: model, start: start).onDisappear { start = nil } }
    .confirmationDialog(
      "Remove \(removing?.title ?? "")?", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
      titleVisibility: .visible, presenting: removing
    ) { a in
      Button("Remove agent", role: .destructive) { remove(a) }
    } message: { Text(AgentAdder.removalWarning($0, machine: machine.hostname)) }
  }

  func startSession(_ agent: AddedAgent) {
    start = NewSessionStart(machineID: machine.id, agent: agent.name)
    adder?.step = nil
  }

  func remove(_ agent: AddedAgent) {
    Task {
      do {
        try await adder?.remove(agent)
        model.banner = AppModel.Banner(text: "Removed \(agent.title)", isError: false)
      } catch { model.banner = AppModel.Banner(text: error.localizedDescription, isError: true) }
    }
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

  @ViewBuilder func sections(_ s: Binding<MachineSettings>) -> some View {
    Section(titled: "General") {
      if let name = Binding(s.name) { FieldRow(title: "Name", text: name) }
      FieldRow(title: "Folder for session copies", text: s.worktreeBaseDir, isMono: true)
      Stepper(value: s.pollIntervalSeconds, in: 10...600, step: 10) {
        RowWords(title: "Poll every \(s.wrappedValue.pollIntervalSeconds) seconds", detail: "How often it checks pull requests and checks")
      }
      if let on = Binding(s.isNotificationsEnabled) { SetToggle("Desktop notifications", isOn: on) }
      if let c = s.wrappedValue.cloudControl { SetRow("Cloud control", "Set on the computer itself") { SetValue(text: c) } }
      encryption(s)
    }
    Section(titled: "Agents") {
      SetPicker(
        "Default agent", selection: s.defaultAgent,
        options: AgentChoice.defaults(reported: agents, current: s.wrappedValue.defaultAgent).map { ($0, $0.isEmpty ? "Choose…" : s.wrappedValue.title(ofAgent: $0)) })
      ForEach(s.wrappedValue.addedAgents) { a in
        Button { adder?.show(.key(a)) } label: {
          SetRow(a.title, "Swipe to remove") { Image(systemName: "chevron.forward").font(Face.micro.weight(.semibold)).foregroundStyle(Palette.tertiary) }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityHint("Gives it an API key")
        .accessibilityAction(named: "Remove") { removing = a }
        .swipeActions(allowsFullSwipe: false) { Button { removing = a } label: { Label(menu: "Remove…", .x) }.tint(Token.redFill) }
      }
      RowButton("Add agent…") { adder?.show(.list) }
      if let on = Binding(s.isAccountRotationEnabled) { SetToggle("Rotate accounts", isOn: on) }
    }
    if let left = Binding(s.planLeft) { PlanLeftSection(value: left) }
    if let on = Binding(s.isProofPagesEnabled) { Section(titled: "Review pages") { SetToggle("Publish review pages", isOn: on) } }
    Section(titled: "Diagnostics") {
      SetToggle("Error reports", isOn: s.isErrorTrackingEnabled)
      SetToggle("Usage analytics", isOn: s.isEventTracingEnabled)
    }
  }

  /// From here encryption can only be turned on; the machine itself turns it off.
  @ViewBuilder func encryption(_ s: Binding<MachineSettings>) -> some View {
    if let state = MachineEncryptionState.resolve(
      capabilities: model.capabilities, isEncryptionRequired: s.wrappedValue.isEncryptionRequired, machineName: machine.hostname)
    {
      SetRow("Encryption required", state.description) {
        switch state.control {
        case .turnOnButton(let label): Button(label) { isAskingEncryption = true }.buttonStyle(.pill)
        case .readOnly(let text): SetValue(text: text)
        case .toggle(let isOn): SetValue(text: isOn ? "On" : "Off")
        }
      }
      .confirmationDialog(state.confirmation?.title ?? "", isPresented: $isAskingEncryption, titleVisibility: .visible, presenting: state.confirmation) { c in
        Button(c.confirmLabel) { requireEncryption(c.targetValue) }
      } message: { Text($0.message) }
    }
  }

  func requireEncryption(_ on: Bool) {
    Task {
      do {
        let returned = try await model.router.current.setEncryptionRequired(machineID: machine.id, on)
        guard var now = settings else { return }
        error = MachineEncryptionState.applyResponse(
          requestedOn: on, returned: returned, machineName: machine.hostname, settings: &now, saved: &saved)
        settings = now
      } catch { self.error = MachineEncryptionState.errorMessage(for: error) }
    }
  }

  func load() async {
    do {
      let s = try await model.router.current.machineSettings(machineID: machine.id)
      (settings, saved, error) = (s, s, nil)
      agents = (try? await model.router.current.agents(machineID: machine.id)) ?? []
    } catch { self.error = error.localizedDescription }
  }

  func save() {
    guard let s = settings else { return }
    isSaving = true
    Task {
      do {
        try await model.router.current.updateMachineSettings(machineID: machine.id, s)
        await load()
        model.banner = AppModel.Banner(text: "Saved \(machine.hostname)", isError: false)
      } catch { self.error = error.localizedDescription }
      isSaving = false
    }
  }
}

struct RepositoriesPage: View {
  let model: AppModel
  var organizationID: String?
  @SharedReader(.repositories) var all
  @SharedReader(.machines) var machines
  @State private var query = ""

  var shown: [Repository] {
    let q = query.trimmingCharacters(in: .whitespaces).lowercased()
    return all.filter { (organizationID == nil || $0.organizationID == organizationID) && (q.isEmpty || "\($0.displayName) \($0.id)".lowercased().contains(q)) }
  }

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      SettingsForm("Repositories") {
        Section {
          if shown.isEmpty { NoRows($all, query.isEmpty ? "No repositories yet." : "No repositories match.", model: model) }
          ForEach(shown) { r in
            let on = machines.filter { r.machineRepoIDs[$0.id] != nil }
            NavigationLink { RepositoryPage(model: model, repo: r, machines: on) } label: {
              RowWords(title: r.displayName, detail: ([r.defaultBranch] + on.map(\.hostname).sorted()).filter { !$0.isEmpty }.joined(separator: " · "))
            }
          }
        }
      }
      .searchable(text: $query, prompt: "Filter by name…")
    } else {
      NotVerifiedNote(model: model).navigationTitle("Repositories")
    }
  }
}

/// One repository's settings on one daemon. A save names the version it edited, so a concurrent
/// change is refused rather than overwritten.
private struct RepositoryPage: View {
  let model: AppModel
  let repo: Repository
  let machines: [Machine]
  @State private var machineID: String?
  @State private var settings: RepoSettings?
  @State private var saved: RepoSettings?
  @State private var error: String?
  @State private var isSaving = false

  @Dependency(\.date.now) private var now

  var current: String? { machineID ?? machines.first?.id ?? repo.machineRepoIDs.keys.sorted().first }

  var body: some View {
    if model.capabilities.contains(.machineContent) { form } else { NotVerifiedNote(model: model).navigationTitle(repo.displayName) }
  }

  var form: some View {
    SettingsForm(repo.displayName) {
      if machines.count > 1 {
        Section {
          SetPicker("Computer", selection: Binding(get: { current }, set: { machineID = $0 }), options: machines.map { (Optional($0.id), $0.hostname) })
            // The other daemon's settings would take the place of these.
            .disabled(settings != saved)
        } footer: { FootNote(settings == saved ? "Each computer keeps its own settings for the repository." : "Save your changes to see another computer’s settings.") }
      }
      if let error { ErrorNote(error, retry: settings == nil ? { Task { await load() } } : nil) }
      if let s = Binding($settings) { sections(s) } else if error == nil { LoadingNote() }
    }
    .toolbar { SaveButton(isShown: settings != saved, isBusy: isSaving, action: save) }
    .asksBeforeLeaving(settings != saved) { settings = saved }
    .task(id: current) { await load() }
  }

  @ViewBuilder func sections(_ s: Binding<RepoSettings>) -> some View {
    let isSealed = s.wrappedValue.hasSealedScripts
    Section(titled: "General") {
      FieldRow(title: "Display name", text: s.displayName)
      SetRow("Origin") { SetValue(text: repo.originURL).font(Face.mini) }
      GitHubUpdatesRows(model: model, repo: repo)
      SetRow("Trusted repository") { SetValue(text: s.wrappedValue.isTrusted ? "Yes" : "No") }
    }
    Section(titled: "Commands") {
      FieldRow(title: "Setup", detail: "Runs in each new session’s copy", text: s.setupScript, isMono: true, prompt: isSealed ? "Encrypted" : "None")
      FieldRow(title: "Serve", detail: "Starts the app for a session", text: s.serveScript, isMono: true, prompt: isSealed ? "Encrypted" : "None")
    }
    .disabled(isSealed)
    Section(titled: "New sessions") {
      SetToggle("Copy private settings", "Gives new sessions your .env files that aren’t in git. Their agents can read them.", isOn: s.shouldCopyEnvFiles)
    }
    Section(titled: "Pull requests") {
      SetPicker("Merge strategy", selection: s.mergeStrategy, options: RepoSettings.MergeStrategy.allCases.map { ($0, $0.label) })
      SetToggle("Mark ready when checks pass", "While off, it stays a draft until you or its agent says it’s ready", isOn: s.canAutoMerge)
      SetToggle("Repair automatically", isOn: s.canAutoRepair)
      SetToggle("Keep branches current", isOn: s.shouldKeepBranchesCurrent)
      if let stacks = Binding(s.shouldStackSameCode) {
        SetToggle("Stack sessions that change the same code", "Leaves reviewed ones, and sessions you started yourself, where they are", isOn: stacks)
      }
    }
    MergeRulesSection(settings: s, now: now, openSession: { model.open(sessionID: $0) }, change: changeRules)
    if let lookAfter = Binding(s.lookAfter) { LookAfterSection(value: lookAfter) }
    Section(titled: "After merge") {
      SetToggle("Archive the session", "Once its pull request merges, unless it has uncommitted work. Files git ignores are deleted", isOn: s.shouldArchiveSessionsAfterMerge)
      SetToggle("Delete its branches", isOn: s.canAutoDeleteBranches)
    }
    Section {
      SetToggle("Archive after a closed pull request", "A day after it closes without merging", isOn: s.shouldArchiveSessionsAfterPrClose)
      SetToggle("Archive idle sessions", "Sessions with no pull request, after 7 idle days", isOn: s.shouldArchiveIdleSessions)
    } header: {
      CardTitle("Automatic archiving")
    } footer: { FootNote(AutoArchiveReason.settingsNote) }
    Section(titled: "Agents") { SetToggle("Rotate accounts", isOn: s.canAutoRotate) }
  }

  func load() async {
    guard let m = current else { return }
    do {
      let s = try await model.router.current.repoSettings(repo, machineID: m)
      (settings, saved, error) = (s, s, nil)
    } catch { self.error = error.localizedDescription }
  }

  /// The rules alone changed, so what is typed elsewhere on the page stays.
  func changeRules(_ change: MergeRuleChange) {
    guard let m = current else { return }
    Task {
      guard await model.changeMergeRules(repo, machineID: m, change),
        let fresh = try? await model.router.current.repoSettings(repo, machineID: m), m == current
      else { return }
      settings?.adoptMergeRules(of: fresh)
      saved?.adoptMergeRules(of: fresh)
    }
  }

  func save() {
    guard let m = current, let s = settings else { return }
    isSaving = true
    Task {
      do {
        try await model.router.current.updateRepoSettings(repo, machineID: m, s)
        await load()
        model.banner = AppModel.Banner(text: "Saved \(s.displayName)", isError: false)
      } catch { self.error = error.localizedDescription }
      isSaving = false
    }
  }
}

/// Scheduled jobs, running then paused; a tap edits one, its menu runs or pauses it.
struct SchedulerPage: View {
  let model: AppModel
  var organizationID: String?
  @SharedReader(.scheduledJobs) var all
  @SharedReader(.repositories) var repositories
  @State private var query = ""
  @State private var editing: Editing?
  @State private var deleting: ScheduledJob?

  struct Editing: Identifiable {
    var job: ScheduledJob?
    var id: String { job?.id ?? "new" }
  }

  var shown: [ScheduledJob] {
    let owned = repositories.filter { $0.organizationID == organizationID }
    let q = query.trimmingCharacters(in: .whitespaces).lowercased()
    return all
      .filter { j in organizationID == nil || owned.contains { $0.machineRepoIDs[j.machineID] == j.repoID } }
      .filter { q.isEmpty || "\($0.name) \($0.skill) \(repoName($0))".lowercased().contains(q) }
      .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
  }

  var body: some View {
    if model.capabilities.contains(.machineContent) { list } else { NotVerifiedNote(model: model).navigationTitle("Scheduler") }
  }

  var list: some View {
    SettingsForm("Scheduler") {
      if shown.isEmpty { NoRows($all, query.isEmpty ? "No scheduled jobs yet." : "No schedules match.", model: model) }
      ForEach([("Running", shown.filter(\.isEnabled)), ("Paused", shown.filter { !$0.isEnabled })], id: \.0) { title, jobs in
        if !jobs.isEmpty { Section(titled: title) { ForEach(jobs) { row($0) } } }
      }
    }
    .searchable(text: $query, prompt: "Filter by name…")
    .refreshable { try? await $all.load() }
    .toolbar {
      AddButton(label: "New schedule") { editing = Editing() }
    }
    .phoneSheet(item: $editing, detents: [.large]) { e in JobSheet(model: model, job: e.job) { reload() } }
    .asksToDelete($deleting, name: \.name, says: { $0.storedTargetChatID.isEmpty ? ScheduleWords.deleteSessionSchedule : ScheduleWords.deleteChatSchedule }) { job in
      model.write("Deleted “\(job.name)”") {
        try await $0.deleteJob(job)
        try? await $all.load()
      }
    }
  }

  func row(_ job: ScheduledJob) -> some View {
    HStack(spacing: Scale.sp8) {
      Button { editing = Editing(job: job) } label: {
        HStack {
          RowWords(
            title: job.name,
            detail: [ScheduleWords.startingWords(ScheduleDescription.describe(job.schedule, timezone: job.timezone)), repoName(job), job.machineName]
              .filter { !$0.isEmpty }.joined(separator: " · "))
          Spacer(minLength: 0)
          if job.lastRun == .failed { StatusDot(text: "Failed", intent: .danger) }
          if job.lastRun == .waiting { StatusDot(text: ScheduleWords.waiting, intent: .warning) }
        }
        .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      MoreMenu("Actions for \(job.name)") {
        Button("Run now") { act { await model.runScheduleNow(job) } }
        Button(job.isEnabled ? "Pause" : "Resume") { act { await model.setScheduleEnabled(job, !job.isEnabled) } }
      }
    }
    // A stray swipe must not start an agent, so Run now takes a tap.
    .swipeActions(edge: .leading, allowsFullSwipe: false) {
      Button { act { await model.runScheduleNow(job) } } label: { Label(menu: "Run now", .play) }.tint(Token.green)
    }
    .swipeActions(edge: .trailing, allowsFullSwipe: false) {
      if !job.isProjectFile { Button { deleting = job } label: { Label(menu: "Delete…", .trash) }.tint(Token.redFill) }
      TurnButton(isOn: job.isEnabled, on: "Resume", off: "Pause") { on in act { await model.setScheduleEnabled(job, on) } }
    }
  }

  func repoName(_ job: ScheduledJob) -> String {
    repositories.first { $0.machineRepoIDs[job.machineID] == job.repoID }?.displayName ?? job.repoID
  }

  func act(_ body: @escaping @MainActor () async -> Void) {
    Task {
      await body()
      reload()
    }
  }

  func reload() { Task { try? await $all.load() } }
}
