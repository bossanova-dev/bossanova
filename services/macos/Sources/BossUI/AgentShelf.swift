import AppKit
import BossApp
import BossClient
import BossCore
import Foundation
import Observation

/// The agents on this Mac and how far each is from working: installed with its maker's own
/// installer, then signed in on its maker's own page, all from the first run.
@MainActor
@Observable
final class AgentShelf {
  struct Agent: Identifiable, Equatable, Sendable {
    /// As bossd names it.
    let id: String
    let label: String
    let maker: String
    let program: String
    /// The maker's install script, as its own site gives it.
    let installer: String
    let site: String
    /// What the person needs from its maker.
    let needs: String
    /// Shown only on a Mac that has it already.
    var isOffered = true
  }

  enum State: Equatable {
    case missing
    case installing
    case failed(String)
    case signedOut
    case ready
  }

  static let agents = [
    Agent(
      id: "claude", label: "Claude Code", maker: "Anthropic", program: "claude",
      installer: "https://claude.ai/install.sh", site: "https://claude.com/claude-code",
      needs: "Needs a paid Claude plan"),
    Agent(
      id: "codex", label: "Codex", maker: "OpenAI", program: "codex",
      installer: "https://chatgpt.com/codex/install.sh", site: "https://openai.com/codex",
      needs: "Works with your ChatGPT plan"),
    Agent(
      id: "antigravity", label: "Antigravity", maker: "Google", program: "agy",
      installer: "https://antigravity.google/cli/install.sh", site: "https://antigravity.google",
      needs: "Free with a Google account"),
    Agent(
      id: "grok", label: "Grok", maker: "xAI", program: "grok",
      installer: "https://x.ai/cli/install.sh", site: "https://x.ai",
      needs: "Works with your Grok plan", isOffered: false),
  ]

  /// Nil until the first look at this Mac.
  private(set) var states: [String: State]?
  /// Why bossd could not say who is signed in, while it starts.
  private(set) var isWaitingForService = false
  /// The agent being signed in to, whose steps show under its row.
  private(set) var signingIn: String?
  private(set) var signer: AgentSigner?

  @ObservationIgnored private(set) var tools: MacTools
  @ObservationIgnored let backend: @MainActor () -> any BossBackend
  @ObservationIgnored let install: @Sendable (Agent, MacTools) async throws -> Void
  @ObservationIgnored private let injectedFind: ((String) -> String?)?
  /// Opens a maker's sign-in page, with the code it asks for ready to paste.
  @ObservationIgnored let openPage: @MainActor (URL, String) -> Void
  @ObservationIgnored private var installs: [String: Task<Void, Never>] = [:]

  init(
    tools: MacTools = MacTools(), find: ((String) -> String?)? = nil,
    install: @escaping @Sendable (Agent, MacTools) async throws -> Void = AgentShelf.runInstaller,
    openPage: @escaping @MainActor (URL, String) -> Void = AgentShelf.showPage,
    backend: @escaping @MainActor () -> any BossBackend
  ) {
    self.tools = tools
    injectedFind = find
    self.install = install
    self.openPage = openPage
    self.backend = backend
  }

  /// The agents to show: those ready to work first.
  var shown: [Agent] {
    let agents = Self.agents.filter { $0.isOffered || (states?[$0.id] ?? .missing) != .missing }
    return agents.filter { states?[$0.id] == .ready } + agents.filter { states?[$0.id] != .ready }
  }
  var ready: [Agent] { Self.agents.filter { states?[$0.id] == .ready } }
  /// Whether nothing is left for the person to do before an agent can work.
  var isReady: Bool { !ready.isEmpty }

  func find(_ program: String) -> String? { injectedFind.map { $0(program) } ?? tools.find(program) }

  /// Looks at this Mac until bossd answers, which on a first launch takes a few seconds.
  func look(retry: Duration = .seconds(1), tries: Int = 60, installed: String? = nil) async {
    if injectedFind == nil, tools.nodeFolder == nil { tools.nodeFolder = await tools.askShellForNode() }
    for _ in 0..<tries {
      if await lookOnce(installed: installed) { return }
      isWaitingForService = true
      try? await Task.sleep(for: retry)
      if Task.isCancelled { return }
    }
  }

  @discardableResult
  func lookOnce(installed: String? = nil) async -> Bool {
    var found: [String: State] = [:]
    for agent in Self.agents where find(agent.program) == nil { found[agent.id] = .missing }
    var logins: [AgentLogin] = []
    if found.count < Self.agents.count, let check = backend() as? any AgentLoginCheck {
      guard let read = try? await check.agentLogins() else { return false }
      logins = read
    }
    for agent in Self.agents where found[agent.id] == nil {
      // One that can't say is taken to work: its own chat says so when it does not.
      found[agent.id] = logins.first { $0.agent == agent.id }?.state == .signedOut ? .signedOut : .ready
    }
    // An install in progress, and GitHub, which bossd is not asked about, keep what they were.
    for (id, state) in states ?? [:] where state == .installing && id != installed || id == Self.github.id { found[id] = state }
    states = found
    isWaitingForService = false
    return true
  }

  func set(_ state: State, for agent: Agent) {
    guard states?[agent.id] != .installing || state != .missing else { return }
    states = (states ?? [:]).merging([agent.id: state]) { $1 }
  }

  /// Installs an agent, then goes straight on to signing in.
  func setUp(_ agent: Agent) {
    guard installs[agent.id] == nil else { return }
    guard states?[agent.id] != .signedOut else { return signIn(agent) }
    states?[agent.id] = .installing
    installs[agent.id] = Task { [weak self, install, tools] in
      do {
        try await install(agent, tools)
        guard let self else { return }
        // The row says it is installing until its sign-in can open.
        if agent == Self.github { await self.lookForGitHub() } else { await self.look(installed: agent.id) }
        if self.states?[agent.id] == .missing { throw MacTools.Failure(words: "\(agent.label) isn’t where it should be. Try again.") }
        if self.states?[agent.id] == .signedOut, self.signingIn == nil { self.signIn(agent) }
      } catch {
        self?.states?[agent.id] = .failed(error.localizedDescription)
      }
      self?.installs[agent.id] = nil
    }
  }

  func signIn(_ agent: Agent) {
    stopSigningIn()
    let made = AgentSigner(backend: backend) { [weak self] _ in
      self?.states?[agent.id] = .ready
      self?.stopSigningIn()
      if agent != Self.github { Task { await self?.look(tries: 5) } }
    }
    (signingIn, signer) = (agent.id, made)
    // This Mac's own service: it needs no machine id.
    Task { await made.start(machineID: "", provider: agent.id) }
  }

  func stopSigningIn() {
    signer?.stop()
    (signingIn, signer) = (nil, nil)
  }

  func stop() {
    stopSigningIn()
  }

  static func showPage(_ page: URL, code: String) {
    if !code.isEmpty {
      NSPasteboard.general.clearContents()
      NSPasteboard.general.setString(code, forType: .string)
    }
    NSWorkspace.shared.open(page)
  }

  nonisolated static func runInstaller(_ agent: Agent, _ tools: MacTools) async throws {
    if agent == github { return try await installGitHub(tools) }
    guard let url = URL(string: agent.installer) else { return }
    guard let (script, response) = try? await URLSession.shared.download(from: url) else { throw unreached(agent) }
    defer { try? FileManager.default.removeItem(at: script) }
    guard (response as? HTTPURLResponse)?.statusCode == 200 else { throw unreached(agent) }
    do {
      // Codex’s installer otherwise ends by asking whether to start Codex.
      try await tools.run("/bin/bash", [script.path], extra: ["CODEX_NON_INTERACTIVE": "1"])
    } catch { throw installFailure(agent, said: error.localizedDescription) }
  }

  nonisolated static func unreached(_ agent: Agent) -> MacTools.Failure {
    MacTools.Failure(words: "\(agent.maker)’s site didn’t answer. Check your connection and try again.")
  }

  /// Why a maker’s installer stopped, from the last thing it printed.
  nonisolated static func installFailure(_ agent: Agent, said: String) -> MacTools.Failure {
    switch DownloadProblem(said) {
    case .offline: unreached(agent)
    case .other(let words): MacTools.Failure(words: "\(agent.maker)’s installer stopped: \(words)")
    default: MacTools.Failure(words: "\(agent.maker)’s installer stopped: \(said)")
    }
  }
}
