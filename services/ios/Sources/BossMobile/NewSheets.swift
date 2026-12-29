import BossApp
import BossClient
import BossCore
import Sharing
import SwiftUI

/// The new-chat composer: the first message, the agent, its model and effort, and where it runs.
struct NewChatSheet: View {
  let session: Session
  let model: AppModel
  @SharedReader(.machines) var machines
  @State private var agent = AgentChoice()
  @State private var options = AgentOptions()
  @FocusState private var isFocused: Bool
  @Environment(\.dismiss) private var dismiss

  var message: String { model[draft: .newChat(session.id)] }
  var machineName: String { machines.first { $0.id == session.daemonID }?.hostname ?? "its computer" }
  var agentName: String {
    AgentChoice.agentLabel(agent.agent.isEmpty ? (session.agentName.isEmpty ? (options.agents.first ?? "") : session.agentName) : agent.agent)
  }

  var body: some View {
    SheetFrame(title: "New chat") {
      ScrollView {
        VStack(alignment: .leading, spacing: Scale.sp16) {
          MessageField(title: "First message to the agent", prompt: "Ask \(agentName) to…", text: model.draft(.newChat(session.id)), focus: $isFocused)
          Flow(spacing: Scale.sp8) { AgentPills(choice: $agent, options: options, fallbackAgent: session.agentName) }
          Text("Runs in this session’s own copy of the repository on \(machineName), on its branch.").font(Face.small).foregroundStyle(Palette.secondary)
        }
        .padding(Phone.gutter)
      }
      .safeAreaBar(edge: .bottom) {
        Button("Start chat") {
          model.newChat(session, message: message.trimmingCharacters(in: .whitespacesAndNewlines), agent: agent)
          dismiss()
        }
        .buttonStyle(.widePrimary)
        .padding(.horizontal, Phone.gutter)
        .padding(.bottom, Scale.sp10)
      }
      .closesKeyboard()
    }
    .task {
      isFocused = true
      await options.load(session: session, choice: $agent, backend: model.router.current)
    }
    .task(id: agent.agent) { await options.loadModels(session: session, choice: agent, backend: model.router.current) }
  }
}

/// The new-session composer: the first message, which names the session, then the session's
/// settings as two rows of pills that scroll sideways, so the keyboard hides none of them.
struct NewSessionSheet: View {
  let model: AppModel
  /// The machine and agent it was opened for.
  var start: NewSessionStart?

  var body: some View {
    SheetFrame(title: "New session") {
      if model.capabilities.contains(.machineContent) { NewSessionComposer(model: model, start: start) } else { NotVerifiedNote(model: model) }
    }
  }
}

private struct NewSessionComposer: View {
  let model: AppModel
  @SharedReader(.repositories) var repositories
  @SharedReader(.machines) var machines
  @SharedReader(.sessions) var list
  @Environment(\.dismiss) private var dismiss
  @State private var kind: NewSession.Kind = .quickChat
  @State private var repoID: String?
  @AppStorage(LastRepository.key) private var lastRepository = ""
  @State private var machineID: String?
  @State private var baseBranch = ""
  /// The name as typed; nil while it follows the message.
  @State private var typedName: String?
  @FocusState private var focus: Field?
  @State private var pullRequests: [PullRequestOption] = []
  @State private var pullRequest: Int?
  @State private var issueQuery = ""
  @State private var issues: [IssueOption] = []
  @State private var issue: IssueOption?
  @State private var agent = AgentChoice()
  @State private var options = AgentOptions()
  /// The agent account to run on; nil leaves it to the machine.
  @State private var accountID: String?
  @State private var output: [String] = []
  @State private var isCreating = false
  @State private var error: String?
  @State private var createMore = false
  @State private var isBranchShown = false
  /// What the composer was opened for, whose machine picks the repository until one is chosen.
  private let start: NewSessionStart?

  init(model: AppModel, start: NewSessionStart?) {
    self.model = model
    self.start = start
    _machineID = State(initialValue: start?.machineID)
    _agent = State(initialValue: AgentChoice(agent: start?.agent ?? ""))
  }

  enum Field { case message, name }

  /// A draft, as the typed name is: both outlive the sheet until the session starts.
  var message: String { model[draft: .newSession] }

  /// A pull request or an issue brings its own name, so only a typed one replaces it.
  var bringsName: Bool { kind == .existingPullRequest || kind == .issue }
  var name: String { typedName ?? (bringsName ? "" : SessionName.from(message)) }
  var accounts: [AgentAccountInfo] { AgentAccountInfo.choices(options.accounts, agent: agentName) }

  var repo: Repository? {
    repositories.first { $0.id == repoID }
      ?? NewSessionDefaults.repository(NewSessionDefaults.offered(repositories, on: start), sessions: list.sessions, filteredTo: model.quick.repository, lastUsed: lastRepository)
  }
  var onlineMachines: [Machine] {
    machines.filter { m in m.isOnline && (repo?.machineRepoIDs[m.id] != nil || repo?.machineRepoIDs.isEmpty == true) }
  }
  /// The picked machine while it still has the repository, else the first that does.
  var machine: String? {
    machineID.flatMap { id in onlineMachines.first { $0.id == id }?.id }
      ?? NewSessionDefaults.machine(onlineMachines.map(\.id), repository: repo, sessions: list.sessions)
  }
  var defaultAgent: String { NewSessionDefaults.agent(options.agents, repository: repo, sessions: list.sessions) ?? "" }
  var agentName: String { agent.agent.isEmpty ? defaultAgent : agent.agent }
  var missingPick: Bool { (kind == .existingPullRequest && pullRequest == nil) || (kind == .issue && issue == nil) }

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: Scale.sp16) {
        VStack(alignment: .leading, spacing: 0) {
          TextField(
            "First message to the agent", text: model.draft(.newSession), prompt: Text("What should the agent do?").foregroundStyle(Palette.tertiary), axis: .vertical
          )
          .font(.body).foregroundStyle(Palette.title).lineLimit(4...12)
          .focused($focus, equals: .message)
          .padding(.vertical, Scale.sp16)
          Rectangle().fill(Palette.hairline).frame(height: 1)
          HStack(spacing: Scale.sp8) {
            Image(web: .tag, size: Scale.iconLg)
            Text("Name")
            TextField(
              "Session name", text: Binding(get: { name }, set: { typedName = $0 }),
              prompt: Text(bringsName ? "Keeps its own title" : "Taken from your message").foregroundStyle(Palette.tertiary)
            )
            .foregroundStyle(Palette.title)
            .focused($focus, equals: .name)
            .submitLabel(.done)
            .accessibilityLabel("Session name")
          }
          .font(Face.body)
          .foregroundStyle(Palette.secondary)
          .frame(minHeight: Phone.target + Scale.sp4)
        }
        .padding(.horizontal, Scale.sp16)
        .card()
        // A name emptied by hand follows the message again.
        .onChange(of: focus) { if focus != .name, typedName?.trimmingCharacters(in: .whitespaces).isEmpty == true { typedName = nil } }
        VStack(spacing: Scale.sp8) {
          PillRow { pills }
          PillRow {
            AgentPills(choice: $agent, options: options, fallbackAgent: defaultAgent) {
              if !accounts.isEmpty, let on = onlineMachines.first(where: { $0.id == machine }) {
                AccountPill(accountID: $accountID, accounts: accounts, machine: on)
              }
            }
          }
        }
        .padding(.horizontal, -Phone.gutter)
        if !output.isEmpty {
          Text(output.suffix(40).joined(separator: "\n")).font(Face.monoMini).foregroundStyle(Palette.secondary)
            .frame(maxWidth: .infinity, alignment: .leading).padding(Scale.sp12)
            .codeBox()
        }
        if let error { ErrorNote(error) }
      }
      .padding(Phone.gutter)
    }
    .scrollDismissesKeyboard(.interactively)
    .safeAreaBar(edge: .bottom) {
      VStack(spacing: Scale.sp10) {
        Toggle("Create more", isOn: $createMore).font(Face.body).foregroundStyle(Palette.secondary).tint(Token.accent)
          .padding(.horizontal, Scale.sp8)
        Button(action: create) {
          HStack(spacing: Scale.sp8) {
            if isCreating { Spinner(color: Token.onAccent) }
            Text(isCreating ? "Creating…" : "Create session")
          }
        }
        .buttonStyle(.widePrimary)
        .disabled(isCreating || repo == nil || machine == nil || missingPick)
      }
      .padding(.horizontal, Phone.gutter)
      .padding(.vertical, Scale.sp10)
    }
    .closesKeyboard()
    .interactiveDismissDisabled(isCreating)
    .task(id: "\(kind.rawValue)|\(repo?.id ?? "")|\(machine ?? "")|\(issueQuery)") { await loadOptions() }
    .task(id: machine) {
      // Account ids are each machine's own.
      (accountID, options.accounts) = (nil, [])
      guard let machine else { return }
      let backend = model.router.current
      async let accounts = backend.agentAccounts(machineID: machine, refresh: false)
      options.agents = (try? await backend.agents(machineID: machine)) ?? []
      options.accounts = (try? await accounts) ?? []
      if !agent.agent.isEmpty, !options.agents.contains(agent.agent) { agent = AgentChoice() }
    }
    // With no agent picked, the models are those of the agent the session starts on.
    .task(id: "\(machine ?? "")|\(agentName)") {
      guard let machine, !agentName.isEmpty else { return options.models = [] }
      options.models = (try? await model.router.current.agentModels(machineID: machine, agent: agentName)) ?? []
    }
    .onChange(of: agentName) { if !accounts.contains(where: { $0.id == accountID }) { accountID = nil } }
    .onAppear {
      focus = .message
      let kept = model[draft: .newSessionName]
      if !kept.isEmpty { typedName = kept }
    }
    .onChange(of: typedName) { model[draft: .newSessionName] = typedName ?? "" }
    .onChange(of: repo?.id) {
      // A PR or issue belongs to the repository it was picked from.
      (pullRequest, pullRequests, issue, issues) = (nil, [], nil, [])
    }
    .alert("Base branch", isPresented: $isBranchShown) {
      TextField(repo?.defaultBranch ?? "main", text: $baseBranch).autocorrectionDisabled().textInputAutocapitalization(.never)
      Button("Done") {}.keyboardShortcut(.defaultAction)
    }
  }

  @ViewBuilder var pills: some View {
    PickPill(
      title: kind.label, icon: kind.icon, heading: "Session type", selected: kind.rawValue,
      groups: { q in PickGroups.menu(NewSession.Kind.allCases.map { PickRow(value: $0.rawValue, label: $0.label) }, query: q) },
      pick: { kind = NewSession.Kind(rawValue: $0) ?? kind })
    PickPill(
      title: repo?.displayName ?? "Repository", icon: .repo, heading: "Repository", selected: repo?.id,
      groups: { q in PickGroups.menu(repositories.map { PickRow(value: $0.id, label: $0.displayName) }, query: q) }, pick: { repoID = $0 })
    PickPill(
      title: onlineMachines.first { $0.id == machine }?.hostname ?? "No computer online", icon: .computer, heading: "Computer", selected: machine,
      groups: { q in PickGroups.menu(onlineMachines.map { PickRow(value: $0.id, label: $0.hostname) }, query: q) }, pick: { machineID = $0 })
    switch kind {
    case .existingPullRequest:
      PickPill(
        title: pullRequest.map { "#\($0)" } ?? "Choose a pull request", icon: .pr, heading: "Pull request", selected: pullRequest.map(String.init),
        groups: { q in
          PickGroups.menu(
            pullRequests.map {
              PickRow(value: String($0.number), label: "#\($0.number) \($0.title)", detail: $0.sessionID == nil ? "" : "Has a session", isEnabled: $0.sessionID == nil)
            }, query: q)
        }, pick: { pullRequest = Int($0) })
    case .issue:
      // The issues are looked up as the words change, so the list shows them unfiltered.
      PickPill(
        title: issue.map { "\($0.id) \($0.summary)" } ?? "Choose an issue", icon: .ticket, heading: "Issue", prompt: "Find an issue…",
        selected: issue?.id,
        groups: { _ in issues.isEmpty ? [] : [PickGroup(label: nil, rows: issues.map(PickRow.init(issue:)))] },
        pick: { id in issue = issues.first { $0.id == id } }, query: $issueQuery)
    default:
      Button { isBranchShown = true } label: {
        PillLabel(title: baseBranch.isEmpty ? (repo?.defaultBranch ?? "main") : baseBranch, icon: .branch)
      }
      .buttonStyle(.pill)
      .accessibilityLabel("Base branch")
    }
  }

  func loadOptions() async {
    guard let repo, let machine else { return }
    do {
      switch kind {
      case .existingPullRequest: pullRequests = try await model.router.current.pullRequests(repo, machineID: machine)
      case .issue:
        try await Task.sleep(for: .milliseconds(250))
        issues = try await model.router.current.issues(repo, machineID: machine, query: issueQuery)
      default: break
      }
    } catch is CancellationError {
    } catch {
      self.error = error.localizedDescription
    }
  }

  /// A session on a pull request goes by its title until it is given a name.
  var pullRequestTitle: String { kind == .existingPullRequest ? pullRequests.first { $0.number == pullRequest }?.title ?? "" : "" }

  func create() {
    guard let repo, let machine else { return }
    var request = NewSession(
      kind: kind, repository: repo, machineID: machine, baseBranch: baseBranch.isEmpty ? repo.defaultBranch : baseBranch,
      title: name.isEmpty ? pullRequestTitle : name, firstMessage: message, pullRequest: kind == .existingPullRequest ? pullRequest : nil,
      issue: kind == .issue ? issue : nil)
    // The agent the pills show is the one the session starts on, never the daemon's guess.
    request.agent = agent.resolved(in: [defaultAgent])
    request.accountID = accountID
    isCreating = true
    error = nil
    let backend = model.router.current
    Task {
      do {
        var created: Session?
        for try await event in backend.startSession(request) {
          switch event {
          case .output(let line): output.append(line)
          case .created(let s): created = s
          }
        }
        lastRepository = Repository.key(originURL: repo.originURL)
        // The session has these words now; one that failed to start leaves them to send again.
        model[draft: .newSession] = ""
        typedName = nil
        // The stream's end, not its first `created`, means the session is ready for its chat.
        if let created {
          do {
            let chatID = try await backend.startFirstChat(sessionID: created.id, firstMessage: request.firstMessage, agent: request.agent)
            if !createMore {
              model.sidebarSelection = .view(.all)
              model.open(sessionID: created.id, tab: .chats, chatID: chatID)
            }
          } catch {
            await model.openUnsent(sessionID: created.id, message: request.firstMessage, on: backend, because: error)
          }
        }
        if createMore {
          output = []
          focus = .message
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

/// The repository the last session started here was in.
enum LastRepository {
  static let key = "newSession.repository"
  static func clear() { UserDefaults.standard.removeObject(forKey: key) }
}

extension NewSession.Kind {
  var icon: WebIconName {
    switch self {
    case .issue: .ticket
    case .quickChat: .chat
    case .newPullRequest, .existingPullRequest: .pr
    }
  }
}

/// One row of pills, scrolling sideways past both edges of the page.
struct PillRow<Pills: View>: View {
  @ViewBuilder let pills: Pills

  var body: some View {
    ScrollView(.horizontal) {
      HStack(spacing: Scale.sp8) { pills }.padding(.horizontal, Phone.gutter)
    }
    .scrollIndicators(.hidden)
    .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
  }
}
