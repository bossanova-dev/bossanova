/// An agent a person added to a machine: the name it runs under, and the one it calls itself.
public struct AddedAgent: Sendable, Equatable, Hashable, Identifiable, Codable {
  public var id: String { name }
  public var name: String
  public var title: String

  public init(name: String, title: String = "") {
    self.name = name
    self.title = title.isEmpty ? AgentChoice.agentLabel(name) : title
  }
}

/// An agent of the Agent Client Protocol's public registry, and where one machine stands with it.
public struct AddableAgent: Sendable, Equatable, Identifiable {
  public enum State: Sendable, Equatable {
    case available
    /// Downloading, with how much has arrived, 0 to 100.
    case installing(percent: Int)
    case added
    case failed(String)
    /// The registry gives no download that can be checked, so it runs from a command on the machine.
    case commandOnly
  }

  public var id: String { name }
  public var name: String
  public var title: String
  public var summary: String
  public var version: String
  public var state: State

  public init(name: String, title: String, summary: String = "", version: String = "", state: State = .available) {
    self.name = name
    self.title = title
    self.summary = summary
    self.version = version
    self.state = state
  }

  public func matches(_ query: String) -> Bool {
    let q = query.split(whereSeparator: \.isWhitespace).joined(separator: " ").lowercased()
    return q.isEmpty || "\(title) \(name) \(summary)".lowercased().contains(q)
  }
}

/// What a person does to a machine's added agents, short of removing one.
public enum AgentChange: Sendable, Equatable {
  /// Downloads it from the registry.
  case install(name: String)
  /// Runs one already on the machine.
  case command(name: String, command: String)
  /// Gives one a key, kept on the machine and never shown again.
  case key(name: String, variable: String, value: String)
}

extension MachineSettings {
  /// Takes over which agents the machine has from a fresh read, leaving every other edit alone. A
  /// default agent that is gone takes the machine's new one.
  public mutating func adoptAgents(of fresh: MachineSettings) {
    let gone = Set(addedAgents.map(\.name)).subtracting(fresh.addedAgents.map(\.name))
    if gone.contains(defaultAgent) { defaultAgent = fresh.defaultAgent }
    addedAgents = fresh.addedAgents
  }

  /// How an agent reads on this machine's page: an added one says its own name.
  public func title(ofAgent name: String) -> String {
    addedAgents.first { $0.name == name }?.title ?? AgentChoice.agentLabel(name)
  }
}
