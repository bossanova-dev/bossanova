import BossCore
import BossProto
import Foundation

/// The Agent accounts page's calls, as the web's: each machine's accounts through the daemon it
/// is on, and the registry the caller's daemons share.
extension CloudBackend {
  public func agentAccounts(machineID: String, refresh: Bool) async throws -> [AgentAccountInfo] {
    var req = Bossanova_V1_ProxyManageListAgentAccountsRequest()
    req.daemonID = machineID
    req.shouldRefresh = refresh
    let r = try call(await client.proxyManageListAgentAccounts(request: req, headers: [:]))
    // An older bosso ignores the refresh and lists as usual, which must not pass for a refresh.
    if refresh && !r.hasRefreshed_p { throw BackendError(.unsupported, "This server cannot refresh account usage") }
    return r.accounts.map(AgentAccountInfo.init)
  }

  public func syncedAgentAccounts() async throws -> SyncedAccounts {
    SyncedAccounts(try call(await client.listSyncedAgentAccounts(request: .init(), headers: [:])))
  }

  public func addAgentAccount(machineID: String, provider: String, label: String, priority: Int, credential: Data) async throws {
    var req = Bossanova_V1_ProxyAddAgentAccountRequest()
    req.daemonID = machineID
    req.provider = provider
    req.label = label
    req.priority = Int32(clamping: priority)
    req.credential = credential
    let (sealed, headers) = try await sealedAndSigned(req, for: .machine(machineID), arm: ViewerCommand.addAccount)
    _ = try call(await client.proxyAddAgentAccount(request: sealed, headers: headers))
  }

  public func updateAgentAccount(machineID: String, id: String, _ edit: AgentAccountEdit) async throws {
    var req = Bossanova_V1_ProxyUpdateAgentAccountRequest()
    req.daemonID = machineID
    req.id = id
    if let label = edit.label { req.label = label }
    if let priority = edit.priority { req.priority = Int32(clamping: priority) }
    if let status = edit.status { req.status = status }
    req.allowedModels = edit.allowedModels
    let (sealed, headers) = try await sealedAndSigned(req, for: .machine(machineID), arm: ViewerCommand.updateAccount)
    _ = try call(await client.proxyUpdateAgentAccount(request: sealed, headers: headers))
  }

  public func removeAgentAccount(machineID: String, id: String) async throws {
    var req = Bossanova_V1_ProxyRemoveAgentAccountRequest()
    req.daemonID = machineID
    req.id = id
    let headers = try await signed(ViewerCommand.removeAccount(req), for: .machine(machineID))
    _ = try call(await client.proxyRemoveAgentAccount(request: req, headers: headers))
  }

  public func testAgentAccount(machineID: String, id: String) async throws -> AccountTestResult {
    var req = Bossanova_V1_ProxyTestAgentAccountRequest()
    req.daemonID = machineID
    req.id = id
    let headers = try await signed(ViewerCommand.testAccount(req), for: .machine(machineID))
    let r = try call(await client.proxyTestAgentAccount(request: req, headers: headers))
    return AccountTestResult(account: r.hasAccount ? AgentAccountInfo(r.account) : nil, liveSmokeRan: r.liveSmokeRan, detail: r.detail)
  }

  public func updateSyncedAgentAccount(_ account: SyncedAgentAccount, _ edit: SyncedAccountEdit) async throws -> SyncedAgentAccount? {
    var req = Bossanova_V1_UpdateSyncedAgentAccountRequest()
    req.id = account.id
    req.expectedVersion = account.version
    req.desiredStatus = edit.status
    req.priority = Int32(clamping: edit.priority)
    req.syncScope = edit.scope
    req.selectedDaemonIds = Array(Set(edit.selected)).sorted()
    req.shouldReplaceSelection = true
    let r = await client.updateSyncedAgentAccount(request: req, headers: [:])
    // Another change got there first: the edit is not replayed over it, but brought back to review.
    if case .failure(let e) = r.result, e.code == .aborted {
      return try Self.current(account.id, in: await syncedAgentAccounts())
    }
    _ = try call(r)
    return nil
  }

  static func current(_ id: String, in registry: SyncedAccounts) throws -> SyncedAgentAccount {
    guard let a = registry.accounts.first(where: { $0.id == id }) else {
      throw BackendError(.notFound, "This synced account no longer exists")
    }
    return a
  }

  public func linkSyncedAgentAccounts(keepID: String, mergeID: String) async throws {
    var req = Bossanova_V1_LinkSyncedAgentAccountsRequest()
    req.keepID = keepID
    req.mergeID = mergeID
    _ = try call(await client.linkSyncedAgentAccounts(request: req, headers: [:]))
  }

  public func separateSyncedAgentAccounts(firstID: String, secondID: String) async throws {
    var req = Bossanova_V1_SeparateSyncedAgentAccountsRequest()
    req.firstID = firstID
    req.secondID = secondID
    _ = try call(await client.separateSyncedAgentAccounts(request: req, headers: [:]))
  }
}
