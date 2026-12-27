import BossClient
import BossCore
import Foundation
import Observation

/// Adding an agent to one machine: the registry's list, a download followed about once a second,
/// and the key. It outlives its sheet, so a download goes on being followed after it closes.
@MainActor @Observable
public final class AgentAdder {
  /// What the sheet shows.
  public enum Step: Hashable, Sendable {
    case list
    case installing(String)
    /// A command, for the agent of this name if it has one.
    case command(String)
    case ready(AddedAgent)
    /// Another key for an agent added before.
    case key(AddedAgent)
  }

  /// Nil while no sheet is up.
  public var step: Step?
  /// The registry's agents, by name; nil until read.
  public private(set) var agents: [AddableAgent]?
  /// Why the list could not be read, or the last change was refused.
  public var error: String?
  public private(set) var isBusy = false

  @ObservationIgnored private var awaited: Set<String> = []
  /// What only this app knows of: installs the machine refused, or dropped, as when it restarts.
  @ObservationIgnored private var failures: [String: String] = [:]
  /// Reads that failed in a row while a download is followed.
  @ObservationIgnored private var unread = 0
  @ObservationIgnored private var following: Task<Void, Never>?
  @ObservationIgnored public let machineID: String
  @ObservationIgnored private let backend: @MainActor () -> any BossBackend
  /// The machine's agents changed, so its page reads them again.
  @ObservationIgnored private let changed: @MainActor () async -> Void
  /// A download ended after its sheet closed.
  @ObservationIgnored private let say: @MainActor (_ text: String, _ isError: Bool) -> Void
  @ObservationIgnored private let pause: Duration
  /// A machine that can't be reached is asked less and less often, and at last not at all.
  private static let mostUnread = 10

  public init(
    machineID: String, pause: Duration = .seconds(1), backend: @escaping @MainActor () -> any BossBackend,
    changed: @escaping @MainActor () async -> Void, say: @escaping @MainActor (_ text: String, _ isError: Bool) -> Void
  ) {
    self.machineID = machineID
    self.pause = pause
    self.backend = backend
    self.changed = changed
    self.say = say
  }

  public func agent(_ name: String) -> AddableAgent? { agents?.first { $0.name == name } }

  public func show(_ step: Step) {
    error = nil
    self.step = step
  }

  public func load() async {
    // An install that starts while this reads isn't one the machine dropped.
    let asked = awaited
    do {
      let read = try await backend().addableAgents(machineID: machineID).map { a in
        guard a.state == .available else { return a }
        if asked.contains(a.name) { failures[a.name] = "The download stopped. Try again." }
        guard let why = failures[a.name] else { return a }
        var failed = a
        failed.state = .failed(why)
        return failed
      }
      agents = read
      unread = 0
      if step == .list { error = nil }
      for a in read { await settle(a) }
      if !awaited.isEmpty { follow() }
    } catch is CancellationError {
    } catch {
      unread += 1
      if step == .list { self.error = error.localizedDescription }
      if unread >= Self.mostUnread { giveUp(error.localizedDescription) }
    }
  }

  private func giveUp(_ why: String) {
    for name in awaited { set(name, .failed(why)) }
    awaited = []
    unread = 0
  }

  /// What a tap on an agent of the list does.
  public func pick(_ agent: AddableAgent) async {
    switch agent.state {
    case .added: break
    case .commandOnly: show(.command(agent.name))
    case .installing: show(.installing(agent.name))
    case .available, .failed:
      show(.installing(agent.name))
      await install(agent.name)
    }
  }

  /// Starts a download. A refusal shows on the agent, as a failed download does.
  public func install(_ name: String) async {
    failures[name] = nil
    set(name, .installing(percent: 0))
    do {
      _ = try await backend().saveAgent(machineID: machineID, .install(name: name))
      awaited.insert(name)
      follow()
    } catch {
      failures[name] = error.localizedDescription
      set(name, .failed(error.localizedDescription))
    }
  }

  public func add(name: String, command: String) async {
    let (title, command) = (trim(name), trim(command))
    guard !title.isEmpty, !command.isEmpty else { return error = "Give the agent a name and a command." }
    guard let runsAs = await run(.command(name: title, command: command)) else { return }
    await changed()
    show(.ready(AddedAgent(name: runsAs, title: runsAs == title ? "" : title)))
  }

  /// Whether a key form can be sent as it is, so that it is emptied only then. Otherwise `error` says
  /// what is missing. A new agent can be given no key at all.
  public func accepts(variable: String, value: String, for agent: AddedAgent) -> Bool {
    let (variable, value) = (trim(variable), trim(value))
    if variable.isEmpty, value.isEmpty, step == .ready(agent) { return true }
    error = value.isEmpty ? "Paste the key." : variable.isEmpty ? "Say which variable the key goes in." : nil
    return error == nil
  }

  /// Saves a key, or nothing when a new agent was given none. True when there is nothing left to do.
  public func saveKey(for agent: AddedAgent, variable: String, value: String) async -> Bool {
    guard accepts(variable: variable, value: value, for: agent) else { return false }
    let (variable, value) = (trim(variable), trim(value))
    if value.isEmpty { return true }
    return await run(.key(name: agent.name, variable: variable, value: value)) != nil
  }

  public func remove(_ agent: AddedAgent) async throws {
    try await backend().removeAgent(machineID: machineID, name: agent.name)
    await changed()
  }

  /// Removing one, in the words every app asks with.
  public static func removalWarning(_ agent: AddedAgent, machine: String) -> String {
    "Any open \(agent.title) chats end, and their history stays on \(machine). The keys you gave it are deleted."
  }

  private func run(_ change: AgentChange) async -> String? {
    guard !isBusy else { return nil }
    (error, isBusy) = (nil, true)
    defer { isBusy = false }
    do { return try await backend().saveAgent(machineID: machineID, change) } catch {
      self.error = error.localizedDescription
      return nil
    }
  }

  private func follow() {
    guard following == nil else { return }
    following = Task {
      while !awaited.isEmpty {
        try? await Task.sleep(for: pause * (unread + 1))
        await load()
      }
      following = nil
    }
  }

  private func settle(_ agent: AddableAgent) async {
    if case .installing = agent.state {
      awaited.insert(agent.name)
      return
    }
    guard awaited.remove(agent.name) != nil else { return }
    let isShown = step == .installing(agent.name)
    if case .failed(let why) = agent.state {
      if !isShown { say("Could not add \(agent.title). \(why)", true) }
      return
    }
    guard agent.state == .added else { return }
    await changed()
    if isShown { show(.ready(AddedAgent(name: agent.name, title: agent.title))) } else { say("\(agent.title) is ready", false) }
  }

  private func set(_ name: String, _ state: AddableAgent.State) {
    guard let i = agents?.firstIndex(where: { $0.name == name }) else { return }
    agents?[i].state = state
  }

  private func trim(_ s: String) -> String { s.trimmingCharacters(in: .whitespacesAndNewlines) }
}
