import BossClient
import BossCore
import BossUpdate
import Dependencies
import Sharing
import SwiftUI

/// The new-session window, as the web's composer lays it out: the name and the first message to
/// the agent, then the session's settings as pills, then Create more and Create session.
struct NewSessionView: View {
  let model: AppModel
  /// In its own window the title bar names it and closes it, so the dialog's heading goes.
  var isInWindow = false
  @Environment(\.dismiss) var dismiss

  var body: some View {
    if model.capabilities.contains(.machineContent) {
      NewSessionComposer(model: model, isInWindow: isInWindow)
    } else {
      VStack(alignment: .leading, spacing: 0) {
        if isInWindow {
          CloseOnEscape { dismiss() }
        } else {
          HStack {
            Text("New session").font(Typography.crumb).foregroundStyle(Palette.body)
            Spacer()
            Button { dismiss() } label: { Label("Close", web: .x) }
              .roundItem()
              .keyboardShortcut(.cancelAction)
              .help("Close")
          }
          .padding(.leading, 20)
          .padding(.trailing, 12)
          .padding(.top, 12)
        }
        DeviceNotVerifiedNotice(model: model)
      }
      .frame(width: 640, height: 320)
      .background(Palette.content)
    }
  }
}

/// How reading the pull requests or issues to choose from stands.
enum OptionsRead: Equatable {
  case loading, read
  case failed(String)

  var failure: String? { if case .failed(let reason) = self { reason } else { nil } }

  /// What an empty picker says, or nil when they were read and none matches.
  func words(_ noun: String) -> String? {
    switch self {
    case .loading: "Loading \(noun)…"
    case .read: nil
    case .failed(let reason): "The \(noun) couldn’t be loaded. \(reason)"
    }
  }
}

private struct NewSessionComposer: View {
  let model: AppModel
  @SharedReader(.repositories) var repositories
  @SharedReader(.machines) var machines
  @SharedReader(.sessions) var list
  @Dependency(\.backend) var router
  @Environment(\.dismiss) var dismiss
  var isInWindow = false

  /// A new session starts as a quick chat, as on the web and in the TUI.
  @State var kind: NewSession.Kind = .quickChat
  @State var repoID: String?
  @State var machineID: String?
  @State var baseBranch = ""
  @State var pullRequests: [PullRequestOption] = []
  @State var pullRequest: Int?
  @State var issueQuery = ""
  @State var issues: [IssueOption] = []
  @State var issue: IssueOption?
  @State var agent = AgentChoice()
  @State var agents: [String] = []
  @State var models: [AgentModel] = []
  @State var output: [String] = []
  @State var isCreating = false
  @State var error: String?
  @State var options = OptionsRead.loading
  @State var createMore = false
  @State var isBranchShown = false
  /// Whether another project is being added, to start in at once.
  @State var isAdding = false
  static let addProject = "add"
  /// The agents that will not work in this Mac's copy of the repository until it is trusted.
  @State var wantingTrust: Set<String> = []
  /// What the composer was opened for, whose machine picks the repository until one is chosen.
  @State var start: NewSessionStart?

  init(model: AppModel, isInWindow: Bool) {
    self.model = model
    self.isInWindow = isInWindow
    let start = model.newSessionStart
    _start = State(initialValue: start)
    _machineID = State(initialValue: start?.machineID)
    _agent = State(initialValue: AgentChoice(agent: start?.agent ?? ""))
  }

  var title: String { model[draft: .newSessionName] }
  var message: String { model[draft: .newSession] }

  var repo: Repository? {
    repositories.first { $0.id == repoID }
      ?? NewSessionDefaults.repository(NewSessionDefaults.offered(repositories, on: start), sessions: list.sessions, filteredTo: model.quick.repository)
  }
  var onlineMachines: [Machine] {
    machines.filter { m in m.isOnline && (repo?.machineRepoIDs[m.id] != nil || repo?.machineRepoIDs.isEmpty == true) }
  }
  var missing: MissingSetup? {
    .session(repositories: repositories, repository: repo, machines: machines, isRead: isRead)
  }
  var isRead: Bool {
    !$repositories.isLoading && $repositories.loadError == nil && !$machines.isLoading && $machines.loadError == nil
  }
  /// Until the repositories and computers are read, none is known to be offline.
  var noMachine: String { repo == nil || $machines.isLoading || $machines.loadError != nil ? "Computer" : "No computer online" }
  /// The picked machine while it still has the repository, else the first that does.
  var machine: String? {
    machineID.flatMap { id in onlineMachines.first { $0.id == id }?.id }
      ?? NewSessionDefaults.machine(onlineMachines.map(\.id), repository: repo, sessions: list.sessions)
  }

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      if isInWindow {
        CloseOnEscape { dismiss() }
      } else {
        HStack {
          Text("New session").font(Typography.crumb).foregroundStyle(Palette.body)
          Spacer()
          Button { dismiss() } label: { Label("Close", web: .x) }
            .roundItem()
            .keyboardShortcut(.cancelAction)
            .help("Close")
        }
        .padding(.leading, 20)
        .padding(.trailing, 12)
        .padding(.top, 12)
      }
      TextField("Session name", text: model.draft(.newSessionName), prompt: Text("Session name (optional)").foregroundStyle(Palette.tertiary))
        .textFieldStyle(.plain)
        .font(Typography.composeTitle)
        .foregroundStyle(Palette.title)
        .padding(.horizontal, 20)
        .padding(.top, 14)
      TextField(
        "First message to the agent", text: model.draft(.newSession),
        prompt: Text("First message to the agent (optional)").foregroundStyle(Palette.tertiary), axis: .vertical)
        .textFieldStyle(.plain)
        .font(.system(size: Scale.fsRegular))
        .foregroundStyle(Palette.body)
        .lineLimit(3...10)
        .frame(minHeight: 72, alignment: .topLeading)
        .padding(.horizontal, 20)
        .padding(.top, 10)
      if !output.isEmpty {
        ScrollView {
          Text(output.joined(separator: "\n")).font(Typography.mono).foregroundStyle(Palette.secondary)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(maxHeight: 120)
        .padding(.horizontal, 20)
      }
      if let error = error ?? options.failure {
        Text(error).foregroundStyle(Color.bossDanger).padding(.horizontal, 20).padding(.top, 6)
      }
      if let missing {
        MissingSetupNote(missing: missing, subject: "A session", model: model).padding(.horizontal, 20).padding(.top, 10)
      }
      FlowLayout(spacing: 8) { pills }
        .padding(.horizontal, 16)
        .padding(.top, 16)
      if asksTrust {
        Text(trustWords).font(.system(size: Scale.fsSmall)).foregroundStyle(Palette.secondary)
          .fixedSize(horizontal: false, vertical: true)
          .padding(.horizontal, 20)
          .padding(.top, 12)
      }
      HStack(spacing: 12) {
        Spacer()
        Toggle("Create more", isOn: $createMore)
          .toggleStyle(.switch)
          .controlSize(.small)
          .foregroundStyle(Palette.secondary)
          .help("Keep this window open for another session")
        Button(isCreating ? "Creating…" : asksTrust ? "Trust and create" : "Create session", action: create)
          .keyboardShortcut(.defaultAction)
          .primaryButton()
          .disabled(isCreating || repo == nil || machine == nil || missingPick)
      }
      .padding(16)
    }
    .frame(width: 640)
    .background(Palette.content)
    .task(id: "\(kind.rawValue)|\(repo?.id ?? "")|\(machine ?? "")|\(issueQuery)") { await loadOptions() }
    .onAppear { model.newSessionStart = nil }
    .tokenSheet(isPresented: $isAdding) {
      AddRepositorySheet(model: model) { project in
        // The cloud's own list can take a moment to name it.
        for _ in 0..<20 {
          try? await $repositories.load()
          if repositories.contains(where: { $0.id == project.id }) { break }
          try? await Task.sleep(for: .milliseconds(250))
        }
        (repoID, machineID) = (project.id, nil)
      }
    }
    // The window was open already.
    .onChange(of: model.newSessionStart) { _, start in
      guard let start else { return }
      (self.start, repoID, machineID, agent) = (start, nil, start.machineID, AgentChoice(agent: start.agent))
      model.newSessionStart = nil
    }
    // Read again when it is asked to start on an agent, which can have been added just now.
    .task(id: "\(machine ?? "")|\(start?.agent ?? "")") {
      guard let machine else { return }
      // Agents that could not be read are not agents the computer lacks: what was picked stays.
      guard let read = try? await router.current.agents(machineID: machine) else {
        if !Task.isCancelled { agents = agent.agent.isEmpty ? [] : [agent.agent] }
        return
      }
      agents = read
      if !agent.agent.isEmpty && !agents.contains(agent.agent) { agent = AgentChoice() }
    }
    .task(id: ownRepoID) {
      wantingTrust = []
      guard let ownRepoID else { return }
      wantingTrust = (try? await model.thisMachine.agentsWantingTrust(repoID: ownRepoID)) ?? []
    }
    // With no agent picked, the models are those of the agent the session starts on.
    .task(id: "\(machine ?? "")|\(agentName)") {
      guard let machine, !agentName.isEmpty else {
        models = []
        return
      }
      models = (try? await router.current.agentModels(machineID: machine, agent: agentName)) ?? []
    }
    .onChange(of: repo?.id) {
      // A PR or issue belongs to the repository it was picked from.
      pullRequest = nil
      pullRequests = []
      issue = nil
      issues = []
    }
  }

  /// The session's settings as the web's pills: type, repository, machine, then the branch, pull
  /// request or issue the type needs, then the agent, its model and its effort.
  @ViewBuilder var pills: some View {
    PillMenu(
      title: kind.label, icon: kind.icon, placeholder: "Session type…", selected: kind.rawValue,
      groups: { q in
        PickGroups.menu(NewSession.Kind.allCases.map { PickRow(value: $0.rawValue, label: $0.label, icon: $0.icon.rawValue) }, query: q)
      },
      pick: { kind = NewSession.Kind(rawValue: $0) ?? kind })
    PillMenu(
      title: repo?.displayName ?? "Repository", icon: .repo, placeholder: "Repository…", selected: repo?.id,
      groups: { q in
        PickGroups.menu(repositories.map { PickRow(value: $0.id, label: $0.displayName) }, query: q)
          + (model.isCloudOnly ? [] : [PickGroup(label: nil, rows: [PickRow(value: Self.addProject, label: "Add a project…", icon: WebIconName.plus.rawValue)])])
      },
      empty: repositories.isEmpty ? $repositories.emptyNote("No repositories yet").text : nil,
      pick: { if $0 == Self.addProject { isAdding = true } else { repoID = $0 } })
    PillMenu(
      title: onlineMachines.first { $0.id == machine }?.hostname ?? noMachine, icon: .computer, placeholder: "Computer…",
      selected: machine,
      groups: { q in PickGroups.menu(onlineMachines.map { PickRow(value: $0.id, label: $0.hostname) }, query: q) },
      pick: { machineID = $0 })
    switch kind {
    case .existingPullRequest:
      PillMenu(
        title: pullRequest.map { "#\($0)" } ?? "Choose a pull request", icon: .pr, placeholder: "Pull request…", isWide: true,
        selected: pullRequest.map(String.init),
        groups: { q in
          let rows = pullRequests.map { pr in
            PickRow(
              value: String(pr.number), label: "#\(pr.number) \(pr.title)", detail: pr.sessionID == nil ? "" : "Has a session",
              isEnabled: pr.sessionID == nil)
          }
          return PickGroups.menu(rows, query: q)
        },
        empty: emptyWords("pull requests"),
        pick: { pullRequest = Int($0) })
    case .issue:
      // The issues are looked up as the words change, so the menu shows them unfiltered.
      PillMenu(
        title: issue.map { "\($0.id) \($0.summary)" } ?? "Choose an issue", icon: .ticket, placeholder: "Find an issue…", isWide: true,
        selected: issue?.id,
        groups: { _ in
          issues.isEmpty ? [] : [PickGroup(label: nil, rows: issues.map(PickRow.init(issue:)))]
        },
        empty: emptyWords("issues"),
        pick: { id in issue = issues.first { $0.id == id } }, query: $issueQuery)
    default:
      Button { isBranchShown.toggle() } label: { Pill(title: baseBranch.isEmpty ? (repo?.defaultBranch ?? "main") : baseBranch, icon: .branch) }
        .buttonStyle(.plain)
        .help("Base branch")
        .menuPanel(isPresented: $isBranchShown) {
          BranchField(branch: $baseBranch, placeholder: repo?.defaultBranch ?? "main") { isBranchShown = false }
        }
    }
    AgentPills(choice: $agent, agents: agents, models: models, fallbackAgent: defaultAgent)
  }

  /// Nothing is read until a computer is chosen, so without one it is never "loading".
  func emptyWords(_ noun: String) -> String? {
    machine == nil && noMachine == "No computer online" ? "No computer with this repository is online." : options.words(noun)
  }

  var missingPick: Bool {
    (kind == .existingPullRequest && pullRequest == nil) || (kind == .issue && issue == nil)
  }

  /// The open PRs or matching issues for the chosen repository and machine.
  func loadOptions() async {
    guard let repo, let machine else { return }
    options = .loading
    do {
      switch kind {
      case .existingPullRequest: pullRequests = try await router.current.pullRequests(repo, machineID: machine)
      case .issue:
        try await Task.sleep(for: .milliseconds(250))
        issues = try await router.current.issues(repo, machineID: machine, query: issueQuery)
      default: break
      }
      options = .read
    } catch {
      if !Task.isCancelled { options = .failed(error.localizedDescription) }
    }
  }

  /// The agent the pill shows and the session runs until one is picked.
  var defaultAgent: String { NewSessionDefaults.agent(agents, repository: repo, sessions: list.sessions) ?? "" }
  var agentName: String { agent.agent.isEmpty ? defaultAgent : agent.agent }

  /// The picked computer's copy of the repository, as that computer names it.
  var ownRepoID: String? { machine.flatMap { repo?.machineRepoIDs[$0] } }
  var asksTrust: Bool { wantingTrust.contains(agentName) }

  /// A session on a pull request goes by its title until it is given a name.
  var pullRequestTitle: String { kind == .existingPullRequest ? pullRequests.first { $0.number == pullRequest }?.title ?? "" : "" }

  func create() {
    guard let repo, let machine else { return }
    var request = NewSession(
      kind: kind, repository: repo, machineID: machine,
      baseBranch: baseBranch.isEmpty ? repo.defaultBranch : baseBranch, title: title.isEmpty ? pullRequestTitle : title, firstMessage: message,
      pullRequest: kind == .existingPullRequest ? pullRequest : nil, issue: kind == .issue ? issue : nil)
    // The agent the pills show is the one the session starts on, never the daemon's guess.
    request.agent = agent.resolved(in: [defaultAgent])
    isCreating = true
    error = nil
    let backend = router.current
    let trust = asksTrust ? model.thisMachine : nil
    Task {
      do {
        if let trust {
          try await trust.setTrusted(repositoryID: repo.id, true)
          wantingTrust = []
        }
        var created: Session?
        for try await event in backend.startSession(request) {
          switch event {
          case .output(let line): output.append(line)
          case .created(let s):
            if !createMore {
              model.sidebarSelection = .view(.all)
              model.selectedSessionID = s.id
            }
            created = s
          }
        }
        // The stream's end, not its first `created`, means the session is ready for its chat.
        if let created {
          do {
            let chatID = try await backend.startFirstChat(
              sessionID: created.id, firstMessage: request.firstMessage, agent: request.agent)
            if !createMore {
              model.open(sessionID: created.id, tab: .chats, chatID: chatID)
            }
          } catch {
            await model.openUnsent(sessionID: created.id, message: request.firstMessage, on: backend, because: error)
          }
        }
        model.forget(.newSessionName, sent: request.title)
        model.forget(.newSession, sent: request.firstMessage)
        if createMore {
          output = []
        } else {
          dismiss()
        }
      } catch {
        self.error = error.localizedDescription
      }
      isCreating = false
    }
  }
}

/// ⌘K: navigation and the open session's actions, filtered as you type.
/// ⌘K, as the web's command menu (app/frame/CommandMenu.tsx): the open session's repository and
/// PR, a search field, then Navigation, the open session's actions and the view's, under their
/// headings. The arrow keys move through them and Return runs one.
struct CommandPalette: View {
  let model: AppModel
  @SharedReader(.sessions) var list
  @Environment(\.dismiss) var dismiss
  @Environment(\.openSettings) var openSettings
  @State var query = ""
  @State var highlight = 0
  @Environment(AppUpdater.self) var updater: AppUpdater?

  struct Command: Identifiable {
    let id: String
    let title: String
    var icon: WebIconName?
    /// A session result, which draws its state's glyph, its repository and its state.
    var found: Session?
    /// The key that runs it, where one does here.
    var key: String?
    let run: @MainActor () -> Void
  }

  var search: (hits: [Session], more: Int) { SessionSearch.results(query, in: list.sessions) }

  var session: Session? { list.sessions.first { $0.id == model.selectedSessionID } }

  /// The web's groups (app/frame/commands.ts), narrowed to those whose words hold the query, then
  /// the sessions it finds.
  var groups: [(String, [Command])] {
    var navigation: [Command] = []
    if model.capabilities.contains(.machineContent) {
      navigation.append(Command(id: "new", title: "New session", icon: .plus, key: model.selectedSessionID == nil ? "n" : "c") { model.isNewSessionShown = true })
    }
    navigation += [
      Command(id: "sessions", title: "Go to Sessions", icon: .sessions, key: "⌘1") { model.show(.view(.all)) },
      Command(id: "needs", title: "Sessions that need you", icon: .bolt, key: "⌘2") { model.show(.view(.needs)) },
      Command(id: "catchup", title: "Catch up", icon: .check) { model.beginCatchUp(model.waitingIDs(list.sessions)) },
      Command(id: "settings", title: "Open settings", icon: .gear, key: "⌘,") { openSettings() },
      Command(id: "scheduler", title: "Open Scheduler", icon: .clock) {
        model.opensSchedulerInSettings = true
        openSettings()
      },
    ]
    if let updater, updater.isRelease {
      navigation.append(Command(id: "updates", title: "Check for updates", icon: .undo) {
        updater.check()
        model.requestedSettingsPage = .updates
        openSettings()
      })
    }
    let sessionCommands = session.map { s in
      SessionAction.allCases.filter { model.applies($0, to: s) }.map { action in
        Command(id: "session-\(action.id)", title: action.label(for: s), icon: action.webIcon(for: s), key: action.key.isEmpty ? nil : action.key) { model.act(action, on: s) }
      }
    } ?? []
    var view: [Command] = []
    if model.selectedSessionID == nil {
      view += [
        Command(id: "find", title: "Search sessions", icon: .search, key: "⌘F") { model.find() },
        Command(id: "filter", title: "Add a filter", icon: .filter, key: "f") { model.isFilterMenuShown = true },
      ]
    }
    view.append(Command(id: "newview", title: "Save as a new view", icon: .layers) {
      model.selectedSessionID = nil
      model.isNamingView = true
    })
    let needle = query.trimmingCharacters(in: .whitespaces).lowercased()
    let sessions = search.hits.map { s in
      Command(id: "open-\(s.id)", title: s.displayTitle, found: s) { model.openFound(s) }
    }
    return ([("Navigation", navigation), ("Session", sessionCommands), ("View", view)]
      .map { ($0.0, needle.isEmpty ? $0.1 : $0.1.filter { $0.title.lowercased().contains(needle) }) }
      + [("Sessions", sessions)])
      .filter { !$0.1.isEmpty }
  }

  var body: some View {
    let shown = groups
    let flat = shown.flatMap(\.1)
    let more = search.more
    VStack(alignment: .leading, spacing: 0) {
      if let s = session {
        Text(verbatim: s.prNumber.map { "\(s.repoDisplayName) #\($0)" } ?? s.repoDisplayName)
          .font(.system(size: Scale.fsMini))
          .foregroundStyle(Palette.body)
          .padding(.horizontal, Scale.sp8)
          .frame(height: Scale.hCtlXs)
          .background(RoundedRectangle(cornerRadius: Scale.rSm).fill(Token.bg3))
          .padding(.top, Scale.sp12)
          .padding(.horizontal, Scale.sp14)
      }
      TextField("Type a command or search", text: $query, prompt: Text("Type a command or search…").foregroundStyle(Palette.secondary))
        .textFieldStyle(.plain)
        .font(.system(size: Scale.fsSmall))
        .foregroundStyle(Token.text)
        .padding(.horizontal, Scale.sp12)
        .frame(height: 40)
        .padding(.horizontal, Scale.sp6)
        .padding(.top, Scale.sp6)
        .onChange(of: query) { highlight = 0 }
        .onKeyPress(.downArrow) { step(1, count: flat.count) }
        .onKeyPress(.upArrow) { step(-1, count: flat.count) }
        .onSubmit { if flat.indices.contains(highlight) { perform(flat[highlight]) } }
      ScrollViewReader { scroll in
      ScrollView {
        VStack(alignment: .leading, spacing: 0) {
          ForEach(shown, id: \.0) { label, commands in
            Text(label)
              .font(.system(size: Scale.fsMini, weight: .medium))
              .foregroundStyle(Palette.secondary)
              .padding(.vertical, Scale.sp8)
              .padding(.horizontal, Scale.sp12)
            ForEach(commands) { c in
              let at = flat.firstIndex { $0.id == c.id } ?? -1
              Button { perform(c) } label: {
                row(c, isHighlighted: at == highlight)
                .font(.system(size: Scale.fsSmall))
                .padding(.horizontal, Scale.sp12)
                .frame(height: 46)
                .background(RoundedRectangle(cornerRadius: Scale.rControl).fill(at == highlight ? Palette.menuHover : .clear))
                .contentShape(Rectangle())
              }
              .buttonStyle(.plain)
              .onHover { if $0 { highlight = at } }
            }
          }
          if more > 0 {
            Text("\(more) more. Keep typing to narrow.")
              .font(.system(size: Scale.fsMini))
              .foregroundStyle(Palette.secondary)
              .padding(.vertical, Scale.sp8)
              .padding(.horizontal, Scale.sp12)
          }
        }
        .padding(.vertical, Scale.sp6)
        .padding(.leading, Scale.sp6)
        .padding(.trailing, Scale.sp5)
      }
      .frame(maxHeight: 404)
      // The arrows walk past what the list shows, so the list follows them.
      .onChange(of: highlight) { if flat.indices.contains(highlight) { scroll.scrollTo(flat[highlight].id) } }
      }
    }
    .frame(width: 720)
    .background(Palette.menu)
  }

  @ViewBuilder
  func row(_ c: Command, isHighlighted: Bool) -> some View {
    let words = isHighlighted ? Token.text : Palette.body
    HStack(spacing: Scale.sp8) {
      if let s = c.found {
        StatusGlyph(kind: s.need?.glyph ?? (s.hasActiveChat && !s.snoozedUntilChange ? .working : .idle))
        Text(c.title).foregroundStyle(words).lineLimit(1)
        Spacer(minLength: Scale.sp8)
        Text(s.repoDisplayName).foregroundStyle(Palette.secondary).lineLimit(1)
        Text(s.searchState).font(.system(size: Scale.fsMini)).foregroundStyle(Palette.secondary).fixedSize()
      } else {
        if let icon = c.icon {
          Image(web: icon, size: Scale.iconLg).foregroundStyle(isHighlighted ? Token.text : Palette.secondary)
        }
        Text(c.title).foregroundStyle(words).lineLimit(1)
        Spacer(minLength: 0)
        if let key = c.key { KeyChip(key: key) }
      }
    }
  }

  func step(_ by: Int, count: Int) -> KeyPress.Result {
    guard count > 0 else { return .ignored }
    highlight = (highlight + by + count) % count
    return .handled
  }

  func perform(_ c: Command) {
    dismiss()
    c.run()
  }
}

/// `?`: every shortcut, grouped as on the web, each key in a chip. Shortcuts live here, and beside
/// ⋯'s rows, not inline.
struct ShortcutsView: View {
  @Environment(\.dismiss) var dismiss

  /// One shortcut: the keys any of which run it, and what it does.
  typealias Row = (keys: [String], label: String)

  /// The web's list (shared/lib/shortcuts.ts), plus the Mac's own menu shortcuts. The open
  /// session's keys are its actions' own, as the key handler reads them.
  static let groups: [(String, [Row])] = [
    ("General", [
      (["⌘K"], "Command menu"), (["Esc"], "Close, or go back"), (["?"], "Keyboard shortcuts"), (["⌘,"], "Settings"),
    ]),
    ("Sessions", [
      (["n", "c"], "New session"), (["f"], "Add a filter"), (["⌘F"], "Search this view"), (["↑", "↓", "j", "k"], "Move selection"),
      (["←", "→"], "Board: move between columns"), (["←", "→"], "List: fold or unfold a parent"), (["↩", "→"], "Open selected"), (["⌘1", "⌘2", "⌘3"], "All sessions, Needs you, Working"),
    ]),
    ("Views", [
      ([AppModel.viewTabsKey], "Go to the view tabs"), (["←", "→"], "Move between views"), (["↩"], "Open view"),
      (["Esc", "↓"], "Back to sessions"),
    ]),
    ("Session",
      SessionAction.allCases.filter { !$0.key.isEmpty }.map { ([$0.key], $0.label) } + [
        ([AppModel.verifyAgainKey], "Verify again"), (["n"], "New chat"), (["c"], "New session"), (["Esc", "←"], "Back to sessions"), (["⌥⌘I"], "Show or hide details"),
        (["j", "k", "⌥⌘↓", "⌥⌘↑"], "Next or previous that needs you"), (["⇧⌘M"], "Merge"), (["⌘⌫"], "Archive, outside a text box"), (["⌘Z"], "Undo the last action"),
      ]),
    ("Chat", [(["↩"], "Send message"), (["⌥↩"], "New line")]),
  ]

  var body: some View {
    VStack(alignment: .leading, spacing: 16) {
      Text("Keyboard shortcuts").font(.title2.bold())
      // Taller than a small window, so the list scrolls between the title and Done.
      ScrollView {
        VStack(alignment: .leading, spacing: 16) {
          ForEach(Self.groups, id: \.0) { g in
            VStack(alignment: .leading, spacing: 6) {
              Text(g.0).font(Typography.groupTitle).foregroundStyle(Palette.secondary)
              ForEach(g.1, id: \.label) { row in
                HStack(spacing: Scale.sp4) {
                  Text(row.label)
                  Spacer()
                  ForEach(row.keys, id: \.self) { KeyChip(key: $0) }
                }
                .frame(height: Metrics.sidebarRowHeight)
              }
            }
          }
        }
      }
      .frame(maxHeight: 520)
      HStack {
        Spacer()
        Button("Done") { dismiss() }.keyboardShortcut(.defaultAction)
      }
    }
    .padding(24)
    .frame(width: 440)
  }
}

/// The agent, its model and its effort as pills, for a new session or a new chat. The agent pill
/// shows only where the machine offers more than one.
struct AgentPills: View {
  @Binding var choice: AgentChoice
  let agents: [String]
  let models: [AgentModel]
  /// The agent a choice with none picked runs.
  var fallbackAgent = ""
  /// A narrow row drops effort first, then the model, as the web's replies pane does.
  var showsModel = true
  var showsEffort = true

  var agentName: String { choice.agent.isEmpty ? (fallbackAgent.isEmpty ? (agents.first ?? "") : fallbackAgent) : choice.agent }

  var body: some View {
    HStack(spacing: 8) {
      if agents.count > 1 {
        PillMenu(
          title: AgentChoice.agentLabel(agentName), icon: .sparkle, placeholder: "Agent…", selected: agentName,
          groups: { q in
            PickGroups.menu(
              agents.map { PickRow(value: $0, label: AgentChoice.agentLabel($0), icon: WebIconName.sparkle.rawValue) }.sortedByName(\.label),
              query: q)
          },
          pick: { choice = AgentChoice(agent: $0) })
      }
      if showsModel, !models.isEmpty {
        PillMenu(
          title: AgentChoice.modelLabel(models, choice.model), icon: .layers, placeholder: "Search or type a model id…", isWide: true,
          selected: choice.model,
          groups: { q in PickGroups.models(agent: agentName, models, query: q) },
          pick: { choice = choice.with(model: $0, from: models) })
        let e = AgentChoice.efforts(models, model: choice.model)
        if showsEffort, !e.efforts.isEmpty {
          PillMenu(
            title: AgentChoice.effortLabel(choice.effort), icon: .bolt, placeholder: "Reasoning effort…", selected: choice.effort,
            groups: { q in PickGroups.efforts(e.efforts, defaultEffort: e.defaultEffort, query: q) },
            pick: { choice.effort = $0 })
        }
      }
    }
  }
}

/// One of the composers' chips (composer/ComposerChips.css `.compose-chip`): a 24pt pill on the
/// chip fill under the menu button's ring and shadow, its icon in `--text-3` and its 12pt words
/// in `--text-2`.
struct Pill: View {
  let title: String
  let icon: WebIconName

  var body: some View {
    // One under half the height: a radius of exactly half leaves slivers at the ends.
    let shape = RoundedRectangle(cornerRadius: Scale.hCtlSm / 2 - 1)
    HStack(spacing: Scale.sp4) {
      Image(web: icon, size: Scale.iconMd).foregroundStyle(Palette.secondary)
      Text(title).foregroundStyle(Palette.body).lineLimit(1)
    }
    .font(.system(size: Scale.fsMini))
    .padding(.leading, Scale.sp6)
    .padding(.trailing, Scale.sp8)
    .frame(height: Scale.hCtlSm)
    .background(shape.fill(Token.chipFill).shadow(color: Palette.cardShadow, radius: 1, y: 0.5))
    .overlay(shape.strokeBorder(Token.ringMenu, lineWidth: Scale.strokeHair))
    .contentShape(shape)
    .fixedSize()
  }
}

/// Lays its children out in rows, wrapping to the next row when one is full, as the web's pills
/// wrap.
struct FlowLayout: Layout {
  var spacing: CGFloat = 8

  /// A view wider than the whole row is held to it, so its words wrap or end in an ellipsis.
  private func offer(for view: LayoutSubview, width: CGFloat) -> ProposedViewSize {
    view.sizeThatFits(.unspecified).width > width ? ProposedViewSize(width: width, height: nil) : .unspecified
  }

  func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
    let rows = arrange(width: proposal.width ?? .infinity, subviews: subviews)
    let height = rows.map(\.height).reduce(0, +) + spacing * CGFloat(max(rows.count - 1, 0))
    return CGSize(width: proposal.width ?? rows.map(\.width).max() ?? 0, height: height)
  }

  func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
    var y = bounds.minY
    for row in arrange(width: bounds.width, subviews: subviews) {
      var x = bounds.minX
      for i in row.indices {
        let offered = offer(for: subviews[i], width: bounds.width)
        let size = subviews[i].sizeThatFits(offered)
        subviews[i].place(at: CGPoint(x: x, y: y), proposal: offered)
        x += size.width + spacing
      }
      y += row.height + spacing
    }
  }

  struct Row {
    var indices: [Int] = []
    var width: CGFloat = 0
    var height: CGFloat = 0
  }

  func arrange(width: CGFloat, subviews: Subviews) -> [Row] {
    var rows: [Row] = [Row()]
    for (i, view) in subviews.enumerated() {
      let size = view.sizeThatFits(offer(for: view, width: width))
      if !rows[rows.count - 1].indices.isEmpty, rows[rows.count - 1].width + spacing + size.width > width {
        rows.append(Row())
      }
      let gap = rows[rows.count - 1].indices.isEmpty ? 0 : spacing
      rows[rows.count - 1].indices.append(i)
      rows[rows.count - 1].width += gap + size.width
      rows[rows.count - 1].height = max(rows[rows.count - 1].height, size.height)
    }
    return rows
  }
}

extension NewSession.Kind {
  /// The web's icon for the session type.
  var icon: WebIconName {
    switch self {
    case .issue: .ticket
    case .quickChat: .chat
    case .newPullRequest, .existingPullRequest: .pr
    }
  }
}

/// The base branch pill's panel: the branch to start from, typed into the menu's field, which
/// Return closes.
struct BranchField: View {
  @Binding var branch: String
  let placeholder: String
  let done: () -> Void
  @FocusState var isFocused: Bool

  var body: some View {
    FilterSearchField(placeholder: placeholder, label: "Base branch", text: $branch, hasRule: false)
      .focused($isFocused)
      .onSubmit(done)
      .frame(width: 240)
      .onAppear { isFocused = true }
  }
}
