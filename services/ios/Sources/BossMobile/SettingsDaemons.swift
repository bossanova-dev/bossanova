import BossApp
import BossClient
import BossCore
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

  var machines: [Machine] {
    let listed = all.filter { organizationID == nil || $0.organizationID == organizationID }
    let ids = Set(all.map(\.id))
    let q = query.trimmingCharacters(in: .whitespaces).lowercased()
    return (listed + offline.filter { !ids.contains($0.id) }).filter { q.isEmpty || $0.hostname.lowercased().contains(q) }
  }

  var body: some View {
    if model.capabilities.contains(.machineContent) { list } else { NotVerifiedNote(model: model).navigationTitle("Daemons") }
  }

  var list: some View {
    SettingsForm("Daemons") {
      let online = machines.filter(\.isOnline)
      let away = machines.filter { !$0.isOnline }
      if machines.isEmpty { ListNote(text: query.isEmpty ? "No daemon runs this account’s repositories." : "No daemons match.") }
      if !online.isEmpty {
        Section("Online") {
          ForEach(online) { m in
            NavigationLink { MachinePage(model: model, machine: m) } label: {
              SetRow(m.hostname, detail(m)) { StatusDot(text: "", intent: .success) }
            }
          }
        }
      }
      if !away.isEmpty || isOfflineUnread {
        Section("Offline") {
          ForEach(away) { m in
            let isRegisteredOnly = !all.contains { $0.id == m.id }
            SetRow(m.hostname, isRegisteredOnly ? m.lastConnectedAt.map { "Last connected \(Day.short($0))" } : detail(m)) {
              if isRegisteredOnly { Button("Remove…") { removing = m }.buttonStyle(.pill) }
            }
          }
          if isOfflineUnread { ListNote(text: "Offline machines couldn’t be read.") }
        }
      }
    }
    .searchable(text: $query, prompt: "Filter by name…")
    .task { await readOffline() }
    .refreshable {
      try? await $all.load()
      await readOffline()
    }
    .confirmationDialog(
      "Remove \(removing?.hostname ?? "")?", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
      titleVisibility: .visible, presenting: removing
    ) { m in
      Button("Remove daemon", role: .destructive) {
        model.write("Removed \(m.hostname)") {
          try await $0.removeMachine(id: m.id)
          await readOffline()
        }
      }
    } message: { _ in
      Text("It is signed out of the cloud; work on it keeps running. Run `boss login` on it to add it again.")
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

  static let agents = ["antigravity", "claude", "codex", "opencode"]

  var body: some View {
    if model.hasFullMachineContent { form } else { NotVerifiedNote(model: model).navigationTitle(machine.hostname) }
  }

  var form: some View {
    SettingsForm(machine.hostname) {
      if let error { Text(error).font(Face.small).foregroundStyle(Token.red) }
      if let s = Binding($settings) { sections(s) } else if error == nil { ListNote(text: "Loading…") }
    }
    .toolbar { SaveItem(isChanged: settings != saved, isSaving: isSaving, save: save) }
    .task(id: machine.id) { await load() }
  }

  @ViewBuilder func sections(_ s: Binding<MachineSettings>) -> some View {
    Section("General") {
      if let name = Binding(s.name) { FieldRow(title: "Name", text: name) }
      FieldRow(title: "Worktree folder", text: s.worktreeBaseDir, isMono: true)
      Stepper(value: s.pollIntervalSeconds, in: 10...600, step: 10) {
        RowWords(title: "Poll every \(s.wrappedValue.pollIntervalSeconds) seconds", detail: "How often it checks pull requests and checks")
      }
      if let on = Binding(s.isNotificationsEnabled) { SetToggle("Desktop notifications", isOn: on) }
      if let c = s.wrappedValue.cloudControl { SetRow("Cloud control", "Set on the machine itself") { SetValue(text: c) } }
      encryption(s)
    }
    Section("Agents") {
      Picker("Default agent", selection: s.defaultAgent) {
        let current = s.wrappedValue.defaultAgent
        ForEach(Self.agents + (Self.agents.contains(current) ? [] : [current]), id: \.self) {
          Text($0.isEmpty ? "Choose…" : AgentChoice.agentLabel($0)).tag($0)
        }
      }
      if let on = Binding(s.isAccountRotationEnabled) { SetToggle("Rotate accounts", isOn: on) }
    }
    if let on = Binding(s.isProofPagesEnabled) { Section("Review pages") { SetToggle("Publish review pages", isOn: on) } }
    Section("Diagnostics") {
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

/// Save, shown once something changed.
struct SaveItem: ToolbarContent {
  let isChanged: Bool
  let isSaving: Bool
  let save: () -> Void

  var body: some ToolbarContent {
    ToolbarItem(placement: .confirmationAction) {
      if isChanged || isSaving {
        Button(isSaving ? "Saving…" : "Save", action: save).buttonStyle(.glassProminent).tint(Token.accent).disabled(isSaving)
      }
    }
  }
}

struct FieldRow: View {
  let title: String
  var detail: String?
  @Binding var text: String
  var isMono = false
  var prompt = ""

  var body: some View {
    VStack(alignment: .leading, spacing: Scale.sp4) {
      Text(title).font(Face.mini).foregroundStyle(Palette.secondary)
      TextField(title, text: $text, prompt: Text(prompt), axis: .vertical)
        .font(isMono ? Face.mono : Face.body)
        .autocorrectionDisabled()
        .textInputAutocapitalization(.never)
      if let detail { Text(detail).font(Face.mini).foregroundStyle(Palette.tertiary) }
    }
    .padding(.vertical, Scale.sp3)
  }
}

struct RepositoriesPage: View {
  let model: AppModel
  var organizationID: String?
  @SharedReader(.repositories) var all
  @SharedReader(.machines) var machines
  @SharedReader(.sessions) var list
  @State private var query = ""

  var shown: [Repository] {
    let q = query.trimmingCharacters(in: .whitespaces).lowercased()
    return all.filter { (organizationID == nil || $0.organizationID == organizationID) && (q.isEmpty || "\($0.displayName) \($0.id)".lowercased().contains(q)) }
  }

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      SettingsForm("Repositories") {
        Section {
          if shown.isEmpty { ListNote(text: query.isEmpty ? "No repositories are registered. Run `boss repo add` in one." : "No repositories match.") }
          let marks = model.repoMarks(sessions: list.sessions, repositories: all)
          ForEach(shown) { r in
            let on = machines.filter { r.machineRepoIDs[$0.id] != nil }
            NavigationLink { RepositoryPage(model: model, repo: r, machines: on) } label: {
              HStack(spacing: Scale.sp10) {
                RepoMarkView(mark: marks.mark(r))
                RowWords(title: r.displayName, detail: ([r.defaultBranch] + on.map(\.hostname).sorted()).filter { !$0.isEmpty }.joined(separator: " · "))
              }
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
  @SharedReader(.sessions) var list
  @State private var machineID: String?
  @State private var settings: RepoSettings?
  @State private var saved: RepoSettings?
  @State private var error: String?
  @State private var isSaving = false

  var current: String? { machineID ?? machines.first?.id ?? repo.machineRepoIDs.keys.sorted().first }

  var body: some View {
    if model.hasFullMachineContent { form } else { NotVerifiedNote(model: model).navigationTitle(repo.displayName) }
  }

  var form: some View {
    SettingsForm(repo.displayName) {
      if machines.count > 1 {
        Section {
          Picker("Daemon", selection: Binding(get: { current }, set: { machineID = $0 })) {
            ForEach(machines) { Text($0.hostname).tag(Optional($0.id)) }
          }
        } footer: { FootNote("Each daemon keeps its own settings for the repository.") }
      }
      if let error { Text(error).font(Face.small).foregroundStyle(Token.red) }
      if let s = Binding($settings) { sections(s) } else if error == nil { ListNote(text: "Loading…") }
    }
    .toolbar { SaveItem(isChanged: settings != saved, isSaving: isSaving, save: save) }
    .task(id: current) { await load() }
  }

  @ViewBuilder func sections(_ s: Binding<RepoSettings>) -> some View {
    let isSealed = s.wrappedValue.hasSealedScripts
    Section("General") {
      FieldRow(title: "Display name", text: s.displayName)
      RepoMarkRows(
        originURL: repo.originURL, settings: s,
        knownMark: model.repoMarks(sessions: list.sessions, repositories: [repo]).mark(repo))
      SetRow("Origin") { SetValue(text: repo.originURL).font(Face.mini) }
      SetRow("Trusted repository") { SetValue(text: s.wrappedValue.isTrusted ? "Yes" : "No") }
    }
    Section("Commands") {
      FieldRow(title: "Setup", detail: "Runs in each new worktree", text: s.setupScript, isMono: true, prompt: isSealed ? "Encrypted" : "")
      FieldRow(title: "Serve", detail: "Starts the app for a session", text: s.serveScript, isMono: true, prompt: isSealed ? "Encrypted" : "")
    }
    .disabled(isSealed)
    Section("Pull requests") {
      Picker("Merge strategy", selection: s.mergeStrategy) { ForEach(RepoSettings.MergeStrategy.allCases, id: \.self) { Text($0.label).tag($0) } }
      SetToggle("Mark ready and merge when checks pass", isOn: s.canAutoMerge)
      SetToggle("Merge Dependabot updates", isOn: s.canAutoMergeDependabot)
      SetToggle("Repair automatically", isOn: s.canAutoRepair)
      SetToggle("Keep branches current", isOn: s.shouldKeepBranchesCurrent)
    }
    Section("After merge") {
      SetToggle("Archive the session", "Once its pull request merges, unless it has work that is not in git", isOn: s.shouldArchiveSessionsAfterMerge)
      SetToggle("Delete its branches", isOn: s.canAutoDeleteBranches)
    }
    Section {
      SetToggle("Archive after a closed pull request", "A day after it closes without merging", isOn: s.shouldArchiveSessionsAfterPrClose)
      SetToggle("Archive idle sessions", "Sessions with no pull request, after 7 idle days", isOn: s.shouldArchiveIdleSessions)
    } header: {
      Text("Automatic archiving")
    } footer: { FootNote(AutoArchiveReason.settingsNote) }
    Section("Agents") { SetToggle("Rotate accounts", isOn: s.canAutoRotate) }
  }

  func load() async {
    guard let m = current else { return }
    do {
      let s = try await model.router.current.repoSettings(repo, machineID: m)
      (settings, saved, error) = (s, s, nil)
      model.noteRepoMark(s, for: repo)
    } catch { self.error = error.localizedDescription }
  }

  func save() {
    guard let m = current, let s = settings else { return }
    isSaving = true
    let change = s.leavingMark(of: saved)
    let hostname = machines.first { $0.id == m }?.hostname ?? "The daemon"
    Task {
      do {
        try await model.router.current.updateRepoSettings(repo, machineID: m, change)
        await load()
        model.banner =
          change.isMarkIgnored(by: settings)
          ? AppModel.Banner(text: "\(hostname) did not keep the color and icon. Update Bossanova there to set them.", isError: true)
          : AppModel.Banner(text: "Saved \(s.displayName)", isError: false)
      } catch { self.error = error.localizedDescription }
      isSaving = false
    }
  }
}

/// The rows that pick a repository's mark: each choice drawn as the mark it would give, ringed when
/// it is the one in use.
private struct RepoMarkRows: View {
  let originURL: String
  @Binding var settings: RepoSettings
  /// The mark the repository's sessions show, drawn where the settings came sealed.
  let knownMark: RepoMark

  var choice: RepoMarkChoice { RepoMarkChoice(color: settings.markColor ?? "", icon: settings.markIcon ?? "") }
  /// A sealed mark this phone has not opened is not edited blind.
  var isLocked: Bool { settings.hasSealedScripts }
  var mark: RepoMark { isLocked ? knownMark : RepoMark(originURL: originURL, displayName: settings.displayName, choice: choice) }

  var body: some View {
    row("Color", "Shown before this repository’s name") {
      ForEach(RepoMark.Tint.allCases, id: \.self) { color in
        swatch(RepoMark(color: color, icon: mark.icon), name: color.label, isChosen: color == mark.color) { settings.markColor = color.rawValue }
      }
    }
    row("Icon", "Shown inside the color") {
      ForEach(RepoMark.Icon.allCases, id: \.self) { icon in
        swatch(RepoMark(color: mark.color, icon: icon), name: icon.label, isChosen: icon == mark.icon) { settings.markIcon = icon.rawValue }
      }
    }
    if !choice.isEmpty, !isLocked {
      Button("Use the default color and icon") { (settings.markColor, settings.markIcon) = ("", "") }.foregroundStyle(Token.link)
    }
  }

  func row(_ title: String, _ detail: String, @ViewBuilder choices: () -> some View) -> some View {
    VStack(alignment: .leading, spacing: Scale.sp4) {
      RowWords(title: title, detail: detail)
      LazyVGrid(columns: [GridItem(.adaptive(minimum: Phone.target), spacing: 0)], alignment: .leading, spacing: 0) { choices() }
        .padding(.leading, -Scale.sp10)
    }
    .accessibilityElement(children: .contain)
    .accessibilityLabel(title)
  }

  func swatch(_ mark: RepoMark, name: String, isChosen: Bool, choose: @escaping () -> Void) -> some View {
    Button(action: choose) {
      RepoMarkView(mark: mark)
        .scaleEffect(1.4)
        .frame(width: Phone.target, height: Phone.target)
        .overlay(RoundedRectangle(cornerRadius: Scale.rControl).strokeBorder(isChosen ? Palette.secondary : .clear, lineWidth: 1.5).padding(Scale.sp3))
        .contentShape(Rectangle())
    }
    .buttonStyle(.plain)
    .disabled(isLocked)
    .opacity(isLocked ? 0.5 : 1)
    .accessibilityLabel(name)
    .accessibilityAddTraits(isChosen ? .isSelected : [])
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
      if shown.isEmpty { ListNote(text: $all.loadError?.localizedDescription ?? (query.isEmpty ? "No scheduled jobs yet." : "No schedules match.")) }
      ForEach([("Running", shown.filter(\.isEnabled)), ("Paused", shown.filter { !$0.isEnabled })], id: \.0) { title, jobs in
        if !jobs.isEmpty { Section(title) { ForEach(jobs) { row($0) } } }
      }
    }
    .searchable(text: $query, prompt: "Filter by name…")
    .refreshable { try? await $all.load() }
    .toolbar {
      ToolbarItem(placement: .primaryAction) {
        Button { editing = Editing() } label: { Image(web: .plus, size: Scale.iconXl) }.accessibilityLabel("New schedule")
      }
    }
    .phoneSheet(item: $editing, detents: [.large]) { e in JobSheet(model: model, job: e.job) { reload() } }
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
        }
        .contentShape(Rectangle())
      }
      .buttonStyle(.plain)
      Menu {
        Button("Run now") { act { await model.runScheduleNow(job) } }
        Button(job.isEnabled ? "Pause" : "Resume") { act { await model.setScheduleEnabled(job, !job.isEnabled) } }
      } label: { Image(web: .more, size: Scale.iconXl).foregroundStyle(Palette.secondary).frame(width: 36, height: Phone.target) }
        .accessibilityLabel("Actions for \(job.name)")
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
