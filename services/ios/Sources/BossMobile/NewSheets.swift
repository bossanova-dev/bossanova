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
  @State private var message = ""
  @State private var agent = AgentChoice()
  @State private var options = AgentOptions()
  @FocusState private var isFocused: Bool
  @Environment(\.dismiss) private var dismiss

  var machineName: String { machines.first { $0.id == session.daemonID }?.hostname ?? "its machine" }
  var agentName: String {
    AgentChoice.agentLabel(agent.agent.isEmpty ? (session.agentName.isEmpty ? (options.agents.first ?? "") : session.agentName) : agent.agent)
  }

  var body: some View {
    SheetFrame(title: "New chat") {
      ScrollView {
        VStack(alignment: .leading, spacing: Scale.sp16) {
          TextField("First message to the agent", text: $message, prompt: Text("Ask \(agentName) to…").foregroundStyle(Palette.tertiary), axis: .vertical).accessibilityLabel("First message to the agent")
            .font(.body).foregroundStyle(Palette.title).lineLimit(5...14).focused($isFocused)
            .padding(Scale.sp16)
            .frame(maxWidth: .infinity, minHeight: 140, alignment: .topLeading)
            .card()
          AgentPills(choice: $agent, options: options, fallbackAgent: session.agentName)
          Text("Runs in this session’s worktree on \(machineName), on its branch.").font(Face.small).foregroundStyle(Palette.secondary)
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
    }
    .task {
      isFocused = true
      await options.load(session: session, choice: $agent, backend: model.router.current)
    }
    .task(id: agent.agent) { await options.loadModels(session: session, choice: agent, backend: model.router.current) }
  }
}

/// The new-session composer: the name and first message, then the session's settings as pills, as
/// the web's lays them out.
struct NewSessionSheet: View {
  let model: AppModel

  var body: some View {
    SheetFrame(title: "New session") {
      if model.capabilities.contains(.machineContent) { NewSessionComposer(model: model) } else { NotVerifiedNote(model: model) }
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
  @State private var machineID: String?
  @State private var baseBranch = ""
  @State private var title = ""
  @State private var message = ""
  @State private var pullRequests: [PullRequestOption] = []
  @State private var pullRequest: Int?
  @State private var issueQuery = ""
  @State private var issues: [IssueOption] = []
  @State private var issue: IssueOption?
  @State private var agent = AgentChoice()
  @State private var options = AgentOptions()
  @State private var output: [String] = []
  @State private var isCreating = false
  @State private var error: String?
  @State private var createMore = false
  @State private var isBranchShown = false

  var repo: Repository? {
    repositories.first { $0.id == repoID }
      ?? NewSessionDefaults.repository(repositories, sessions: list.sessions, filteredTo: model.quick.repository)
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
  /// A pull request or issue needs its picker's list.
  var kinds: [NewSession.Kind] {
    NewSession.Kind.allCases.filter { model.hasFullMachineContent || ($0 != .existingPullRequest && $0 != .issue) }
  }

  var body: some View {
    ScrollView {
      VStack(alignment: .leading, spacing: Scale.sp16) {
        VStack(alignment: .leading, spacing: Scale.sp12) {
          TextField("Session name", text: $title, prompt: Text("Session name").foregroundStyle(Palette.tertiary)).accessibilityLabel("Session name")
            .font(.title3.weight(.semibold)).foregroundStyle(Palette.title)
          Rectangle().fill(Palette.hairline).frame(height: 1)
          TextField(
            "First message to the agent", text: $message,
            prompt: Text("First message to the agent (optional)").foregroundStyle(Palette.tertiary), axis: .vertical
          )
          .font(.body).foregroundStyle(Palette.body).lineLimit(5...14)
        }
        .padding(Scale.sp16)
        .card()
        Flow(spacing: Scale.sp8) { pills }
        AgentPills(choice: $agent, options: options, fallbackAgent: defaultAgent)
        if !output.isEmpty {
          Text(output.suffix(40).joined(separator: "\n")).font(Face.monoMini).foregroundStyle(Palette.secondary)
            .frame(maxWidth: .infinity, alignment: .leading).padding(Scale.sp12)
            .background(RoundedRectangle(cornerRadius: Scale.rXl).fill(Token.codeBg))
        }
        if let error { Text(error).font(Face.small).foregroundStyle(Token.red) }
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
    .interactiveDismissDisabled(isCreating)
    .task(id: "\(kind.rawValue)|\(repo?.id ?? "")|\(machine ?? "")|\(issueQuery)") { await loadOptions() }
    .task(id: machine) {
      guard let machine else { return }
      options.agents = (try? await model.router.current.agents(machineID: machine)) ?? []
      if !agent.agent.isEmpty, !options.agents.contains(agent.agent) { agent = AgentChoice() }
    }
    // With no agent picked, the models are those of the agent the session starts on.
    .task(id: "\(machine ?? "")|\(agentName)") {
      guard let machine, !agentName.isEmpty else { return options.models = [] }
      options.models = (try? await model.router.current.agentModels(machineID: machine, agent: agentName)) ?? []
    }
    .onChange(of: repo?.id) {
      // A PR or issue belongs to the repository it was picked from.
      (pullRequest, pullRequests, issue, issues) = (nil, [], nil, [])
    }
    .alert("Base branch", isPresented: $isBranchShown) {
      TextField(repo?.defaultBranch ?? "main", text: $baseBranch).autocorrectionDisabled().textInputAutocapitalization(.never)
      Button("Done") {}
    }
  }

  @ViewBuilder var pills: some View {
    PickPill(
      title: kind.label, icon: kind.icon, heading: "Session type", selected: kind.rawValue,
      groups: { q in PickGroups.menu(kinds.map { PickRow(value: $0.rawValue, label: $0.label) }, query: q) },
      pick: { kind = NewSession.Kind(rawValue: $0) ?? kind })
    PickPill(
      title: repo?.displayName ?? "Repository", icon: .repo, heading: "Repository", selected: repo?.id,
      groups: { q in
        let marks = model.repoMarks(sessions: list.sessions, repositories: repositories)
        return PickGroups.menu(repositories.map { PickRow(value: $0.id, label: $0.displayName, mark: marks.mark($0)) }, query: q)
      }, pick: { repoID = $0 })
    PickPill(
      title: onlineMachines.first { $0.id == machine }?.hostname ?? "No daemon online", icon: .device, heading: "Daemon", selected: machine,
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
        HStack(spacing: Scale.sp6) {
          Image(web: .branch, size: Scale.iconLg).foregroundStyle(Palette.secondary)
          Text(baseBranch.isEmpty ? (repo?.defaultBranch ?? "main") : baseBranch)
        }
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

  func create() {
    guard let repo, let machine else { return }
    var request = NewSession(
      kind: kind, repository: repo, machineID: machine, baseBranch: baseBranch.isEmpty ? repo.defaultBranch : baseBranch,
      title: title, firstMessage: message, pullRequest: kind == .existingPullRequest ? pullRequest : nil,
      issue: kind == .issue ? issue : nil)
    // The agent the pills show is the one the session starts on, never the daemon's guess.
    request.agent = agent.resolved(in: [defaultAgent])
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
        // The stream's end, not its first `created`, means the session is ready for its chat.
        if let created {
          do {
            let chatID = try await backend.startFirstChat(sessionID: created.id, firstMessage: request.firstMessage, agent: request.agent)
            if !createMore {
              model.sidebarSelection = .view(.all)
              model.open(sessionID: created.id, tab: .chats, chatID: chatID)
            }
          } catch {
            model.banner = AppModel.Banner(text: "The session started, but its first chat did not: \(error.localizedDescription)", isError: true)
          }
        }
        if createMore { (title, message, output) = ("", "", []) } else { dismiss() }
      } catch {
        self.error = error.localizedDescription
      }
      isCreating = false
    }
  }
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
