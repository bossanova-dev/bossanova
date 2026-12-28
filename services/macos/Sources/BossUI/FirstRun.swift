import AppKit
import BossApp
import BossClient
import BossCore
import Foundation
import Observation

/// Where the first run is, and what it has found on this Mac. It looks for agents and projects
/// while the person reads the welcome, so that a Mac with an agent already goes straight to its
/// projects.
@MainActor
@Observable
final class FirstRun {
  enum Step: Int, CaseIterable, Sendable {
    case welcome, recovery, agents, project, task
  }

  /// Where a project comes from, which decides how it is readied.
  enum Source: Equatable {
    /// A folder on this Mac.
    case folder(String)
    /// A folder to make, for something new.
    case new(String)
    /// One Bossanova already has on this Mac.
    case known(Repository)
    /// One only the person's other computers have.
    case remote(Repository)

    var id: String {
      switch self {
      case .folder(let path), .new(let path): path
      case .known(let r), .remote(let r): r.id
      }
    }
  }

  let model: AppModel
  let shelf: AgentShelf
  let tools: MacTools
  var step: Step
  /// Nil until this Mac has been looked through.
  var found: [FoundProject]?
  /// This Mac's own list of repositories, by the person's earlier use of Bossanova.
  private(set) var known: [Repository] = []
  /// Signing in for the first time leaves an account with no recovery phrase.
  private(set) var asksRecovery = false
  let recovery: RecoveryPhraseSetupModel
  /// Whether the agents step was called for; once shown it stays, so Back leads to it.
  private(set) var asksAgents = false

  private(set) var project: Repository?
  private(set) var isNew = false
  /// The agents that will not work in the project until the person says they trust it.
  private(set) var wantingTrust: Set<String> = []
  /// The agents that have worked in it.
  private(set) var agentsHere: [String] = []
  /// The project being readied, and why the last one was not.
  private(set) var readying: Source?
  private(set) var projectError: (source: Source, words: String)?
  /// A folder with no history of its own yet, which the person has to agree to start.
  var unversioned: String?

  var task = ""
  var agentID: String?
  var tellsMe = true
  private(set) var isStarting = false
  private(set) var startError: String?

  @ObservationIgnored let find: @Sendable () -> [FoundProject]
  /// Asks macOS whether Bossanova may send notifications.
  @ObservationIgnored let askToNotify: @MainActor () -> Void
  @ObservationIgnored private var hasLooked = false

  init(
    model: AppModel, step: Step = .welcome, tools: MacTools = MacTools(), shelf: AgentShelf? = nil,
    find: @escaping @Sendable () -> [FoundProject] = { ProjectFinder.find() },
    askToNotify: @escaping @MainActor () -> Void = { NotificationPermission.ask() }
  ) {
    self.model = model
    self.step = step
    self.tools = tools
    self.shelf = shelf ?? AgentShelf(tools: tools) { model.thisMacBackend }
    self.find = find
    self.askToNotify = askToNotify
    recovery = RecoveryPhraseSetupModel(machine: model.thisMachine)
    asksAgents = step == .agents
  }

  /// Stands a screenshot on its project, as if it had just been chosen.
  func preview(isNew: Bool) {
    self.isNew = isNew
    project = Repository(id: "github.com/ada/harbour", displayName: isNew ? "My website" : "harbour", originURL: "")
    if step == .task { task = suggestions[0].task }
  }

  // MARK: - Steps

  var steps: [Step] {
    if model.isCloudOnly { return [.welcome] }
    return Step.allCases.filter { s in
      switch s {
      case .recovery: asksRecovery
      case .agents: asksAgents
      default: true
      }
    }
  }

  /// Looks through this Mac once, while the person reads.
  func look() async {
    guard !hasLooked, !model.isCloudOnly else { return }
    hasLooked = true
    async let agents: Void = shelf.look()
    async let projects = Task.detached(priority: .userInitiated) { [find] in find() }.value
    found = await projects
    await agents
    // bossd answers by now.
    if let repositories = try? await model.thisMacBackend.repositories() { known = repositories }
  }

  /// Looks for the projects alone, to add another later.
  func lookForProjects() async {
    known = (try? await model.thisMacBackend.repositories()) ?? []
    found = await Task.detached(priority: .userInitiated) { [find] in find() }.value
  }

  /// Moves on from the welcome once it is known whether an agent has to be set up first.
  func begin(wait: Duration = .milliseconds(1200)) async {
    guard step == .welcome else { return }
    if model.isCloudOnly { return finish() }
    if model.account?.isSignedIn == true, (try? await model.thisMachine.recoveryPhraseNeeded()) == true {
      asksRecovery = true
      model.hasOfferedRecoveryPhrase = true
    }
    let end = ContinuousClock.now + wait
    while shelf.states == nil, ContinuousClock.now < end { try? await Task.sleep(for: .milliseconds(50)) }
    asksAgents = !shelf.isReady
    next()
  }

  func next() {
    guard let i = steps.firstIndex(of: step), i + 1 < steps.count else { return finish() }
    step = steps[i + 1]
  }

  func back() {
    guard let i = steps.firstIndex(of: step), i > 0 else { return }
    if step == .recovery { recovery.forget() }
    step = steps[i - 1]
  }

  /// Shows the agents again, from the line that says which are ready.
  func showAgents() {
    asksAgents = true
    step = .agents
  }

  func finish() {
    shelf.stop()
    recovery.forget()
    model.hasCompletedFirstRun = true
  }

  // MARK: - Projects

  /// Readies a project and moves on to its first task.
  func choose(_ source: Source, starting: Bool = false) async {
    guard readying == nil else { return }
    (readying, projectError, unversioned) = (source, nil, nil)
    defer { readying = nil }
    let mac = model.thisMacBackend
    do {
      switch source {
      case .folder(let path):
        if starting { try await tools.startHistory(in: path) }
        guard starting || isVersioned(path) else {
          unversioned = path
          return
        }
        project = try await register(path, on: mac)
      case .new(let path):
        try FileManager.default.createDirectory(atPath: path, withIntermediateDirectories: true)
        try await tools.startHistory(in: path)
        let made = try await register(path, on: mac)
        // The app made this folder, so nobody else's settings are in it.
        try? await (mac as? any RepositoryTrust)?.setTrusted(repositoryID: made.id, true)
        project = made
      case .known(let repository): project = repository
      case .remote(let repository):
        project = try await mac.cloneRepository(repository, to: RepoSetup(home: tools.home).path(for: repository))
      }
      isNew = if case .new = source { true } else { false }
      agentsHere = if case .folder(let path) = source { found?.first { $0.path == path }?.agents ?? [] } else { [] }
      if !isNew, let id = project?.machineRepoIDs.values.first, let trust = mac as? any RepositoryTrust {
        wantingTrust = (try? await trust.agentsWantingTrust(repoID: id)) ?? AgentTrust.wanting
      } else {
        wantingTrust = []
      }
      task = ""
      step = .task
    } catch {
      projectError = (source, error.localizedDescription)
    }
  }

  /// A repository Bossanova has already is used as it is: registering it twice is refused.
  private func register(_ path: String, on mac: any BossBackend) async throws -> Repository {
    do { return try await mac.registerRepository(path: path, name: (path as NSString).lastPathComponent) } catch {
      let origin = (try? await mac.checkRepository(path: path))?.originURL ?? ""
      let id = Repository.key(originURL: origin.isEmpty ? path : origin)
      guard let there = try? await mac.repositories().first(where: { $0.id == id }) else { throw error }
      return there
    }
  }

  func isVersioned(_ path: String) -> Bool {
    var at = URL(fileURLWithPath: path).standardizedFileURL
    while at.path.count > 1 {
      if FileManager.default.fileExists(atPath: at.appending(path: ".git").path) { return true }
      at.deleteLastPathComponent()
    }
    return false
  }

  /// Where something new goes: `~/Code/<name>`, with a number when that is taken.
  func newFolder(named typed: String) -> String {
    let name = typed.trimmingCharacters(in: .whitespacesAndNewlines).replacing(/[\/:\\]+/, with: "-")
    let base = "\(tools.home)/Code/\(name.isEmpty ? "My project" : name)"
    guard FileManager.default.fileExists(atPath: base) else { return base }
    return (2...).lazy.map { "\(base) \($0)" }.first { !FileManager.default.fileExists(atPath: $0) } ?? base
  }

  // MARK: - The first task

  struct Suggestion: Identifiable, Equatable {
    let title: String
    let task: String
    var id: String { title }
  }

  /// On a project of theirs nothing is changed unasked; something new starts with a question or two.
  var suggestions: [Suggestion] {
    isNew
      ? [
        Suggestion(title: "A personal website", task: "Build me a personal website. First ask me two quick questions about what it should say and how it should look. Then build it and open it in my browser."),
        Suggestion(title: "A small game", task: "Build a small game I can play in my browser. First ask me which kind I’d like. Then build it and open it."),
        Suggestion(title: "A budget tracker", task: "Build a simple page that tracks what I spend each month. First ask me two quick questions about how I’d use it. Then build it and open it in my browser."),
      ]
      : [
        Suggestion(title: "Show me around", task: "Show me around this project: what it does, how it’s put together and where to start reading. Don’t change anything."),
        Suggestion(title: "Find a bug", task: "Look for one real bug in this project. Show me where it is, why it’s wrong and how you’d fix it. Don’t change anything yet."),
        Suggestion(title: "Suggest what to do next", task: "Read this project and suggest three things worth doing next, the smallest first. Don’t change anything yet."),
      ]
  }

  var asksTrust: Bool { agent.map { wantingTrust.contains($0.id) } ?? false }

  /// The agent the task goes to: the one picked, else the one this project's own history names.
  var agent: AgentShelf.Agent? {
    let ready = shelf.ready
    return ready.first { $0.id == agentID } ?? ready.first { $0.id == agentsHere.first } ?? ready.first
  }

  /// Starts the first session and opens its chat, which is where the first run ends.
  func start() async {
    let words = task.trimmingCharacters(in: .whitespacesAndNewlines)
    guard let project, !words.isEmpty, !isStarting else { return }
    (isStarting, startError) = (true, nil)
    defer { isStarting = false }
    let mac = model.thisMacBackend
    var request = NewSession(kind: .quickChat, repository: project, machineID: project.machineRepoIDs.keys.first ?? "", baseBranch: project.defaultBranch, firstMessage: words)
    request.agent = AgentChoice(agent: agent?.id ?? "")
    do {
      if asksTrust {
        try await (mac as? any RepositoryTrust)?.setTrusted(repositoryID: project.id, true)
        wantingTrust = []
      }
      var session: Session?
      for try await event in mac.startSession(request) { if case .created(let made) = event { session = made } }
      guard let session else { throw BackendError(.failed, "The session didn’t start. Try again.") }
      do {
        let chat = try await mac.startFirstChat(sessionID: session.id, firstMessage: words, agent: request.agent)
        model.sidebarSelection = .view(.all)
        model.open(sessionID: session.id, tab: .chats, chatID: chat)
      } catch {
        // Pressing Start again would only make a second session.
        await model.openUnsent(sessionID: session.id, message: words, on: mac, because: error)
      }
      model.notifyWhenNeeded = tellsMe
      if tellsMe { askToNotify() }
      finish()
    } catch {
      startError = error.localizedDescription
    }
  }
}
