import BossClient
import BossCore
import BossProto
import Foundation

/// Adding agents to this Mac's own bossd, over its socket.
extension LocalDaemonBackend {
  public func addableAgents(machineID: String) async throws -> [AddableAgent] {
    try call(await client.listAddableAgents(request: .init(), headers: [:])).agents.map(AddableAgent.init)
  }

  public func saveAgent(machineID: String, _ change: AgentChange) async throws -> String {
    var req = Bossanova_V1_SaveAgentRequest()
    switch change {
    case .install(let name): (req.name, req.isFromRegistry) = (name, true)
    case .command(let name, let command): (req.name, req.command) = (name, command)
    case .key(let name, let variable, let value): (req.name, req.variableName, req.variableValue) = (name, variable, value)
    }
    return try call(await client.saveAgent(request: req, headers: [:])).name
  }

  public func removeAgent(machineID: String, name: String) async throws {
    var req = Bossanova_V1_RemoveAgentRequest()
    req.name = name
    _ = try call(await client.removeAgent(request: req, headers: [:]))
  }

  /// The agents a person added: the settings entries that say how to run one.
  static func addedAgents(_ g: Bossanova_V1_GlobalSettings) -> [AddedAgent] {
    struct Agent: Decodable { var display_name: String? }
    return g.agents.compactMap { a in
      guard let config = a.config["agent"] else { return nil }
      let title = (try? JSONDecoder().decode(Agent.self, from: Data(config.utf8)))?.display_name
      return AddedAgent(name: a.name, title: title ?? "")
    }
  }
}
