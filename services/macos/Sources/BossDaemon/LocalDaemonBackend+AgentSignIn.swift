import BossClient
import BossCore
import BossProto

/// Signing in to an agent on this Mac's own bossd, over its socket.
extension LocalDaemonBackend {
  public func startAgentSignIn(machineID: String, provider: String, accountID: String) async throws -> AgentSignIn {
    var req = Bossanova_V1_StartAgentSignInRequest()
    (req.provider, req.accountID) = (provider, accountID)
    return AgentSignIn(try call(await client.startAgentSignIn(request: req, headers: [:])).signIn)
  }

  public func agentSignIn(machineID: String, id: String) async throws -> AgentSignIn {
    var req = Bossanova_V1_GetAgentSignInRequest()
    req.id = id
    return AgentSignIn(try call(await client.getAgentSignIn(request: req, headers: [:])).signIn)
  }

  public func submitAgentSignInCode(machineID: String, id: String, code: String) async throws -> AgentSignIn {
    var req = Bossanova_V1_SubmitAgentSignInCodeRequest()
    (req.id, req.code) = (id, code)
    return AgentSignIn(try call(await client.submitAgentSignInCode(request: req, headers: [:])).signIn)
  }

  public func cancelAgentSignIn(machineID: String, id: String) async throws {
    var req = Bossanova_V1_CancelAgentSignInRequest()
    req.id = id
    _ = try call(await client.cancelAgentSignIn(request: req, headers: [:]))
  }
}
