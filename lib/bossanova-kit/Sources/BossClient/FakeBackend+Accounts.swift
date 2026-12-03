import BossCore
import Foundation

/// The fake's agent accounts: each machine's own, and the registry, which, as the real one does,
/// hears of a removal only when the daemon next reports.
extension FakeBackend {
  public func agentAccounts(machineID: String, refresh: Bool) async throws -> [AgentAccountInfo] {
    if refresh { record("refresh accounts \(machineID)") }
    return try read { $0.agentAccounts[machineID] ?? [] }
  }

  public func syncedAgentAccounts() async throws -> SyncedAccounts {
    guard let registry = try read(\.syncedAccounts) else { throw BackendError.unsupported("Synced accounts") }
    return registry
  }

  /// Records what was added, never the credential.
  public func addAgentAccount(machineID: String, provider: String, label: String, priority: Int, credential: Data) async throws {
    record("addAccount \(machineID) \(provider) \(label) \(priority)")
    update { $0.agentAccounts[machineID, default: []].append(AgentAccountInfo(id: "acct-\(label)", provider: provider, label: label, priority: priority)) }
  }

  public func updateAgentAccount(machineID: String, id: String, _ edit: AgentAccountEdit) async throws {
    record("updateAccount \(machineID) \(id)")
    update { w in
      guard let i = w.agentAccounts[machineID]?.firstIndex(where: { $0.id == id }) else { return }
      if let label = edit.label { w.agentAccounts[machineID]?[i].label = label }
      if let priority = edit.priority { w.agentAccounts[machineID]?[i].priority = priority }
      if let status = edit.status { w.agentAccounts[machineID]?[i].status = status }
      if !edit.allowedModels.isEmpty { w.agentAccounts[machineID]?[i].allowedModels = edit.allowedModels }
    }
  }

  public func removeAgentAccount(machineID: String, id: String) async throws {
    record("removeAccount \(machineID) \(id)")
    update { $0.agentAccounts[machineID]?.removeAll { $0.id == id } }
  }

  public func testAgentAccount(machineID: String, id: String) async throws -> AccountTestResult {
    record("testAccount \(machineID) \(id)")
    let account = try read { $0.agentAccounts[machineID]?.first { $0.id == id } }
    guard let account else { throw BackendError(.notFound, "account \(id) not found") }
    return AccountTestResult(account: account, liveSmokeRan: true, detail: "Account tested")
  }

  public func updateSyncedAgentAccount(_ account: SyncedAgentAccount, _ edit: SyncedAccountEdit) async throws -> SyncedAgentAccount? {
    record("updateSynced \(account.id) v\(account.version)")
    guard let current = try read({ $0.syncedAccounts?.accounts.first { $0.id == account.id } }) else {
      throw BackendError(.notFound, "This synced account no longer exists")
    }
    if current.version != account.version { return current }
    update { w in
      guard let i = w.syncedAccounts?.accounts.firstIndex(where: { $0.id == account.id }) else { return }
      var a = w.syncedAccounts!.accounts[i]
      a.desiredStatus = edit.status
      a.priority = edit.priority
      a.syncScope = edit.scope
      for j in a.members.indices { a.members[j].isSelected = edit.scope == SyncedAgentAccount.allDaemons || edit.selected.contains(a.members[j].machineID) }
      a.version += 1
      w.syncedAccounts?.accounts[i] = a
    }
    return nil
  }

  public func linkSyncedAgentAccounts(keepID: String, mergeID: String) async throws {
    record("link \(keepID) \(mergeID)")
    update { w in
      guard var r = w.syncedAccounts, let keep = r.accounts.firstIndex(where: { $0.id == keepID }),
        let merged = r.accounts.first(where: { $0.id == mergeID })
      else { return }
      r.accounts[keep].members += merged.members
      r.accounts.removeAll { $0.id == mergeID }
      r.suggestions.removeAll { Set([$0.firstID, $0.secondID]) == Set([keepID, mergeID]) }
      w.syncedAccounts = r
    }
  }

  public func separateSyncedAgentAccounts(firstID: String, secondID: String) async throws {
    record("separate \(firstID) \(secondID)")
    update { $0.syncedAccounts?.suggestions.removeAll { Set([$0.firstID, $0.secondID]) == Set([firstID, secondID]) } }
  }
}
