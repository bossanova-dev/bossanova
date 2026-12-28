import BossClient
import BossCore
import Dependencies
import Foundation
import Testing

@testable import BossApp
@testable import BossUI

@MainActor
@Suite struct FirstRunTests {
  /// A run on a Mac whose programs are `programs`, with nothing real behind it.
  func firstRun(_ programs: [String], fake: FakeBackend, asked: @escaping @MainActor () -> Void = {}) -> FirstRun {
    withDependencies { $0.backend = BackendRouter(fake) } operation: {
      let model = AppModel(preferences: UserDefaults(suiteName: "first-run-\(UUID())")!)
      let installed = Installed(programs)
      let shelf = AgentShelf(
        find: { installed.has($0) ? "/bin/\($0)" : nil }, hasGit: true, install: { agent, _ in installed.add(agent.program) }, openPage: { _, _ in }
      ) { fake }
      return FirstRun(model: model, shelf: shelf, find: { [FoundProject(path: "/Users/me/Code/web")] }, askToNotify: asked)
    }
  }

  @Test("a Mac with an agent ready goes from the welcome straight to its projects @onboarding-auth.AC551601")
  func aReadyMacSkipsTheAgents() async {
    let run = firstRun(["claude", "codex"], fake: FakeBackend())
    await run.look()
    await run.begin()
    #expect(run.step == .project)
    #expect(run.shelf.ready.map(\.id) == ["claude"], "codex is there but signed out")
    #expect(run.steps == [.welcome, .project, .task])
  }

  @Test("a missing agent is installed, then signed in to on its maker's page @onboarding-auth.AC543003")
  func aMissingAgentIsSetUpInPlace() async throws {
    let fake = FakeBackend()
    fake.update { $0.agentLogins = [AgentLogin(agent: "codex", state: .signedOut)] }
    let run = firstRun([], fake: fake)
    await run.look()
    await run.begin()
    #expect(run.step == .agents)
    run.shelf.setUp(try #require(AgentShelf.agents.first { $0.id == "codex" }))
    for _ in 0..<200 where run.shelf.signer?.signIn == nil { try await Task.sleep(for: .milliseconds(10)) }
    #expect(run.shelf.states?["codex"] == .signedOut)
    #expect(run.shelf.signingIn == "codex")
    #expect(run.shelf.signer?.page != nil)
    #expect(!run.shelf.isReady)
  }

  @Test("macOS is asked about notifications as the first task starts, not before @onboarding-auth.AC551604")
  func notificationsAreAskedForAtTheFirstTask() async {
    var asks = 0
    let run = firstRun(["claude"], fake: FakeBackend(), asked: { asks += 1 })
    await run.look()
    await run.begin()
    await run.choose(.known(Repository(id: "github.com/acme/web", displayName: "web", originURL: "", machineRepoIDs: ["m": "r"])))
    run.task = "Show me around"
    #expect(asks == 0)
    await run.start()
    #expect(asks == 1)
  }

  @Test("GitHub is installed and signed in to the way an agent is @onboarding-auth.AC543003")
  func gitHubIsConnectedInPlace() async throws {
    let run = firstRun([], fake: FakeBackend())
    await run.shelf.lookForGitHub()
    #expect(run.shelf.states?["github"] == .missing)
    run.shelf.setUp(AgentShelf.github)
    for _ in 0..<200 where run.shelf.signingIn == nil { try await Task.sleep(for: .milliseconds(10)) }
    #expect(run.shelf.signingIn == "github")
    #expect(!run.shelf.isGitHubReady)
  }

  @Test("the first task starts a session on the chosen project and opens its chat @onboarding-auth.AC551603")
  func theFirstTaskOpensItsChat() async throws {
    let fake = FakeBackend()
    let run = firstRun(["claude"], fake: fake)
    await run.look()
    await run.begin()
    await run.choose(.known(Repository(id: "github.com/acme/web", displayName: "web", originURL: "", machineRepoIDs: ["m": "r"])))
    #expect(run.step == .task)
    #expect(run.asksTrust, "Claude Code has never worked there")
    run.task = "Show me around"
    await run.start()
    #expect(run.startError == nil)
    #expect(!run.asksTrust)
    #expect(run.model.hasCompletedFirstRun)
    #expect(run.model.selectedSessionID != nil)
    #expect(run.model.selectedChatID != nil)
  }

  /// A first launch reads the list before bossd is up, which used to look like a failure.
  @Test("a list read while bossd starts is getting ready, not failing @onboarding-auth.AC541203")
  func aListReadWhileBossdStartsIsGettingReady() {
    let router = BackendRouter(FakeBackend(crossesNetwork: false))
    withDependencies { $0.backend = router } operation: {
      let model = AppModel()
      let state = LoadErrorState(error: BackendError(.offline, "bossd is not responding"), model: model)
      #expect(!state.isStarting, "an app that starts no bossd has nothing to wait for")
      model.runBoss = { _ in }
      #expect(state.isStarting)
      model.daemon = AppModel.DaemonInfo(phase: .starting, isManagedByApp: true)
      #expect(state.isStarting)
      model.daemon = AppModel.DaemonInfo(phase: .running, isManagedByApp: true)
      #expect(!state.isStarting)
      model.daemon = AppModel.DaemonInfo(phase: .starting, isManagedByApp: true)
      router.set(FakeBackend(crossesNetwork: true))
      #expect(!state.isStarting, "the cloud does not wait for this Mac’s bossd")
    }
  }
}

/// The programs on a pretend Mac.
final class Installed: @unchecked Sendable {
  private let lock = NSLock()
  private var programs: Set<String>
  init(_ programs: [String]) { self.programs = Set(programs) }
  func has(_ program: String) -> Bool { lock.withLock { programs.contains(program) } }
  func add(_ program: String) { lock.withLock { _ = programs.insert(program) } }
}

@Suite struct ProjectFinderTests {
  /// A home with a checkout, a worktree of it that Claude Code worked in, scratch space, and a
  /// project in Documents, which must be offered without being looked into.
  @Test("projects come from agents' histories and code folders @onboarding-auth.AC551602") func findsProjectsFromHistoriesAndCodeFolders() throws {
    let fm = FileManager.default
    let home = fm.temporaryDirectory.appending(path: "finder-\(UUID())").resolvingSymlinksInPath()
    defer { try? fm.removeItem(at: home) }
    func folder(_ path: String) throws { try fm.createDirectory(at: home.appending(path: path), withIntermediateDirectories: true) }
    func ran(_ cwd: String, as name: String) throws {
      try folder(".claude/projects/\(name)")
      try Data("{\"type\":\"summary\"}\n{\"cwd\":\"\(home.path)/\(cwd)\"}\n".utf8).write(to: home.appending(path: ".claude/projects/\(name)/a.jsonl"))
    }
    try folder("Code/web/.git")
    try folder("Code/group/api/.git")
    try folder("Code/notes")
    try folder(".trees/web-1")
    try Data("gitdir: \(home.path)/Code/web/.git/worktrees/web-1\n".utf8).write(to: home.appending(path: ".trees/web-1/.git"))
    try ran(".trees/web-1", as: "one")
    try ran("gone/away", as: "two")
    try ran("Documents/thesis", as: "three")

    let found = ProjectFinder.find(home: home)
    #expect(Set(found.prefix(2).map(\.name)) == ["web", "thesis"], "what an agent worked on comes first")
    #expect(found.dropFirst(2).map(\.name) == ["api"])
    #expect(found.first { $0.name == "web" }?.agents == ["claude"])
  }
}

@MainActor
@Suite struct RepoSetupTests {
  let web = Repository(id: "github.com/acme/web", displayName: "web", originURL: "https://github.com/acme/web")
  let api = Repository(id: "github.com/acme/api", displayName: "api", originURL: "git@github.com:acme/api.git")
  let docs = Repository(id: "github.com/acme/docs", displayName: "docs", originURL: "")

  @Test func onlyTickedRepositoriesThisMacLacksCloneIntoCode() async {
    let mac = FakeBackend()
    let setup = RepoSetup(home: "/Users/me")
    setup.onThisMac = [web.id]
    setup.toggle(docs)
    #expect(await setup.run([web, api, docs], on: mac))
    #expect(mac.calls == ["clone github.com/acme/api /Users/me/Code/api"])
    #expect(setup.progress == [api.id: .done])
    #expect(setup.pending([web, api, docs]).isEmpty)
  }

  @Test func aFailedCloneStaysOnTheStepWithItsReason() async {
    let setup = RepoSetup(home: "/Users/me")
    #expect(await setup.run([api], on: UnconfiguredBackend()) == false)
    guard case .failed(let why) = setup.progress[api.id] else {
      Issue.record("expected a failure, got \(String(describing: setup.progress[api.id]))")
      return
    }
    #expect(!why.isEmpty)
    #expect(setup.pending([api]) == [api])
  }

  @Test func gitClonesTheRecordedOriginOrAnHTTPSURL() {
    #expect(web.cloneURL == "https://github.com/acme/web")
    #expect(api.cloneURL == "git@github.com:acme/api.git")
    #expect(docs.cloneURL == "https://github.com/acme/docs")
  }
}
