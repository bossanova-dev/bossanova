import BossClient
import BossCore
import BossProto
import Foundation

/// This Mac's accounts over bossd's socket. bossd keeps no registry of the accounts other daemons
/// share, so the synced calls stay unsupported and every account is this Mac's own.
extension LocalDaemonBackend {
  public func agentAccounts(machineID: String, refresh: Bool) async throws -> [AgentAccountInfo] {
    var req = Bossanova_V1_ListAgentAccountsRequest()
    if refresh { req.refresh = true }
    let r = try call(await client.listAgentAccounts(request: req, headers: [:]))
    // An older bossd ignores the refresh and lists as usual, which must not pass for a refresh.
    if refresh && !r.hasRefreshed_p { throw BackendError(.unsupported, "This version of Bossanova can’t refresh account usage") }
    return r.accounts.map(AgentAccountInfo.init)
  }

  public func addAgentAccount(machineID: String, provider: String, label: String, priority: Int, credential: Data) async throws {
    var req = Bossanova_V1_AddAgentAccountRequest()
    req.provider = provider
    req.label = label
    req.priority = Int32(clamping: priority)
    req.credential = credential
    _ = try call(await client.addAgentAccount(request: req, headers: [:]))
  }

  public func updateAgentAccount(machineID: String, id: String, _ edit: AgentAccountEdit) async throws {
    var req = Bossanova_V1_UpdateAgentAccountRequest()
    req.id = id
    if let label = edit.label { req.label = label }
    if let priority = edit.priority { req.priority = Int32(clamping: priority) }
    if let status = edit.status { req.status = status }
    req.allowedModels = edit.allowedModels
    _ = try call(await client.updateAgentAccount(request: req, headers: [:]))
  }

  public func removeAgentAccount(machineID: String, id: String) async throws {
    var req = Bossanova_V1_RemoveAgentAccountRequest()
    req.id = id
    _ = try call(await client.removeAgentAccount(request: req, headers: [:]))
  }

  public func testAgentAccount(machineID: String, id: String) async throws -> AccountTestResult {
    var req = Bossanova_V1_TestAgentAccountRequest()
    req.id = id
    let r = try call(await client.testAgentAccount(request: req, headers: [:]))
    return AccountTestResult(account: r.hasAccount ? AgentAccountInfo(r.account) : nil, liveSmokeRan: r.liveSmokeRan, detail: r.detail)
  }
}
