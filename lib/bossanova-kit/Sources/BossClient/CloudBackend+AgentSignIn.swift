import BossCore
import BossProto

/// Signing in to an agent's provider on a machine, as the web does (services/web/src/features/
/// accounts/lib/useAgentSignIn.ts).
extension CloudBackend {
  public func startAgentSignIn(machineID: String, provider: String, accountID: String) async throws -> AgentSignIn {
    var req = Bossanova_V1_ProxyStartAgentSignInRequest()
    (req.daemonID, req.provider, req.accountID) = (machineID, provider, accountID)
    let headers = try await signed(ViewerCommand.startAgentSignIn(req), for: .machine(machineID))
    return AgentSignIn(try call(await client.proxyStartAgentSignIn(request: req, headers: headers)).signIn)
  }

  public func agentSignIn(machineID: String, id: String) async throws -> AgentSignIn {
    var req = Bossanova_V1_ProxyGetAgentSignInRequest()
    (req.daemonID, req.id) = (machineID, id)
    return AgentSignIn(try call(await client.proxyGetAgentSignIn(request: req, headers: [:])).signIn)
  }

  public func submitAgentSignInCode(machineID: String, id: String, code: String) async throws -> AgentSignIn {
    var req = Bossanova_V1_ProxySubmitAgentSignInCodeRequest()
    (req.daemonID, req.id, req.code) = (machineID, id, code)
    let headers = try await signed(ViewerCommand.submitAgentSignInCode(req), for: .machine(machineID))
    return AgentSignIn(try call(await client.proxySubmitAgentSignInCode(request: req, headers: headers)).signIn)
  }

  public func cancelAgentSignIn(machineID: String, id: String) async throws {
    var req = Bossanova_V1_ProxyCancelAgentSignInRequest()
    (req.daemonID, req.id) = (machineID, id)
    let headers = try await signed(ViewerCommand.cancelAgentSignIn(req), for: .machine(machineID))
    _ = try call(await client.proxyCancelAgentSignIn(request: req, headers: headers))
  }

  public func switchAccount(sessionID: String, chatID: String, accountID: String) async throws {
    var req = Bossanova_V1_ProxySwitchSessionAgentAccountRequest()
    (req.sessionID, req.agentSessionID, req.accountID, req.force) = (sessionID, chatID, accountID, true)
    let headers = try await signed(ViewerCommand.switchAccount(req), for: .session(sessionID))
    _ = try call(await client.proxySwitchSessionAgentAccount(request: req, headers: headers))
  }
}

extension AgentSignIn {
  public init(_ s: Bossanova_V1_AgentSignIn) {
    let state: State =
      switch s.state {
      case .waiting: .waiting
      case .checking: .checking
      case .done: .done
      case .failed: .failed(s.failure)
      default: .starting
      }
    self.init(id: s.id, provider: s.provider, state: state, link: Self.page(s.link), code: s.code, isCodeWanted: s.isCodeWanted, accountID: s.accountID)
  }
}
