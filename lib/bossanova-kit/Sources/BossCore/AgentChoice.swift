import Foundation

/// A model an agent can run, as its daemon lists it.
public struct AgentModel: Sendable, Equatable, Identifiable {
  public var id: String
  public var displayName: String
  public var detail: String
  public var supportedEfforts: [String]
  public var defaultEffort: String
  public var isDefault: Bool

  public init(
    id: String, displayName: String = "", detail: String = "", supportedEfforts: [String] = [], defaultEffort: String = "",
    isDefault: Bool = false
  ) {
    self.id = id
    self.displayName = displayName
    self.detail = detail
    self.supportedEfforts = supportedEfforts
    self.defaultEffort = defaultEffort
    self.isDefault = isDefault
  }
}

/// The agent a session or chat starts on, its model and its reasoning effort. An empty model or
/// effort is the agent's default. Mirrors the web's agent chips (features/sessions/lib/agentModels.ts).
public struct AgentChoice: Sendable, Equatable {
  public var agent: String
  public var model: String
  public var effort: String

  public init(agent: String = "", model: String = "", effort: String = "") {
    self.agent = agent
    self.model = model
    self.effort = effort
  }

  /// A machine's agents with the one it runs when none is chosen first, as the web's
  /// useDaemonAgents lists them; a default the machine does not have leaves the order alone.
  public static func defaultFirst(_ agents: [String], defaultAgent: String) -> [String] {
    guard agents.contains(defaultAgent) else { return agents }
    return [defaultAgent] + agents.filter { $0 != defaultAgent }
  }

  /// The agent a choice runs: the one chosen, else the machine's first, which is its default.
  public func resolved(in agents: [String]) -> AgentChoice {
    guard agent.isEmpty, let first = agents.first else { return self }
    return AgentChoice(agent: first, model: model, effort: effort)
  }

  /// The agents a machine's default can be set to: the built-in ones, any it was given besides,
  /// and the one it has now, which can be neither.
  public static func defaults(reported: [String], current: String) -> [String] {
    (builtIn + reported + [current]).reduce(into: []) { if !$0.contains($1) { $0.append($1) } }
  }

  static let builtIn = ["antigravity", "claude", "codex", "grok", "opencode"]
  /// Words an added agent's name is made of that are not plain title case.
  static let words = ["acp": "ACP", "ai": "AI", "cli": "CLI", "github": "GitHub"]

  /// How an agent's name reads (agents.ts agentDisplayName): as the agent spells itself, else in
  /// title case.
  public static func agentLabel(_ name: String) -> String {
    if name.isEmpty { return "Claude" }
    if name.lowercased() == "opencode" { return "opencode" }
    return name.split { $0 == "-" || $0 == "_" || $0.isWhitespace }
      .map { words[$0.lowercased()] ?? $0.prefix(1).uppercased() + $0.dropFirst() }
      .joined(separator: " ")
  }

  public static func modelLabel(_ models: [AgentModel], _ model: String) -> String {
    guard !model.isEmpty else { return "Default model" }
    let listed = models.first { $0.id == model }
    return listed.map { $0.displayName.isEmpty ? $0.id : $0.displayName } ?? model
  }

  /// The efforts the model takes, and the one a run gets with none chosen.
  public static func efforts(_ models: [AgentModel], model: String) -> (efforts: [String], defaultEffort: String) {
    let fallback = models.first(where: \.isDefault) ?? models.first
    let entry = (model.isEmpty ? fallback : models.first { $0.id == model }) ?? fallback
    return (entry?.supportedEfforts ?? [], entry?.defaultEffort ?? "")
  }

  public static func effortLabel(_ effort: String) -> String { effort.isEmpty ? "Default effort" : "\(effort) effort" }

  /// The choice once the model changes: an effort the new model does not take falls back to Default.
  public func with(model: String, from models: [AgentModel]) -> AgentChoice {
    let keep = !effort.isEmpty && Self.efforts(models, model: model).efforts.contains(effort)
    return AgentChoice(agent: agent, model: model, effort: keep ? effort : "")
  }
}
