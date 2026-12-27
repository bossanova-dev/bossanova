import BossCore
import BossProto
import Foundation

/// Adding agents to a machine, as the web's Add agent dialogs do (services/web/src/features/
/// daemons/hooks/useAddableAgents.ts).
extension CloudBackend {
  static let unsealedAgentKeyMessage =
    "This key was not sent, because it could not be encrypted on this device. Turn on Encryption required for the computer in its settings, then try again."

  public func addableAgents(machineID: String) async throws -> [AddableAgent] {
    var req = Bossanova_V1_ProxyListAddableAgentsRequest()
    req.daemonID = machineID
    return try call(await client.proxyListAddableAgents(request: req, headers: [:])).agents.map(AddableAgent.init)
  }

  public func saveAgent(machineID: String, _ change: AgentChange) async throws -> String {
    var req = Bossanova_V1_ProxySaveAgentRequest()
    req.daemonID = machineID
    switch change {
    case .install(let name): (req.name, req.isFromRegistry) = (name, true)
    case .command(let name, let command): (req.name, req.command) = (name, command)
    case .key(let name, let variable, let value): (req.name, req.variableName, req.variableValue) = (name, variable, value)
    }
    let hasKey = !req.variableValue.isEmpty
    let (sealed, headers) = try await sealedAndSigned(req, for: .machine(machineID), arm: ViewerCommand.saveAgent)
    // The machine refuses a key that arrives in the clear; this keeps it from leaving.
    if hasKey, !sealed.hasSealedBody { throw BackendError(.failed, Self.unsealedAgentKeyMessage) }
    return try call(await client.proxySaveAgent(request: sealed, headers: headers)).name
  }

  public func removeAgent(machineID: String, name: String) async throws {
    var req = Bossanova_V1_ProxyRemoveAgentRequest()
    req.daemonID = machineID
    req.name = name
    let headers = try await signed(ViewerCommand.removeAgent(req), for: .machine(machineID))
    _ = try call(await client.proxyRemoveAgent(request: req, headers: headers))
  }
}

extension AddableAgent {
  public init(_ a: Bossanova_V1_AddableAgent) {
    let state: State
    switch a.state {
    case .installing: state = .installing(percent: Int(a.downloadPercent))
    case .added: state = .added
    case .failed: state = .failed(a.failure)
    case .commandOnly: state = .commandOnly
    default: state = .available
    }
    self.init(name: a.name, title: a.displayName, summary: a.description_p, version: a.version, state: state)
  }
}
