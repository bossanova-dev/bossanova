import BossCore
import Foundation
import Testing

@testable import BossClient

@Suite struct AccountsBackendTests {
  func fake() -> FakeBackend { FakeBackend(.preview) }

  /// A synced edit saved against a version another change replaced is not replayed: the account
  /// as it now stands comes back to review, and nothing is saved.
  @Test func aStaleSyncedEditComesBackForReviewAndSavesNothing() async throws {
    let fake = fake()
    var stale = try #require(fake.world.syncedAccounts?.accounts.first)
    let edit = SyncedAccountEdit(status: "active", priority: 5, scope: stale.syncScope, selected: [])
    #expect(try await fake.updateSyncedAgentAccount(stale, edit) == nil)
    let saved = try #require(fake.world.syncedAccounts?.accounts.first)
    #expect(saved.priority == 5 && saved.version == stale.version + 1)

    stale.priority = 9
    let current = try await fake.updateSyncedAgentAccount(stale, SyncedAccountEdit(status: "disabled", priority: 1, scope: stale.syncScope, selected: []))
    #expect(current == saved)
    #expect(fake.world.syncedAccounts?.accounts.first == saved)
  }

  @Test func linkingFoldsTheMergedAccountsMembersInAndDropsTheSuggestion() async throws {
    let fake = fake()
    try await fake.linkSyncedAgentAccounts(keepID: "sa-team", mergeID: "sa-team-laptop")
    let registry = try #require(fake.world.syncedAccounts)
    #expect(registry.accounts.map(\.id) == ["sa-work", "sa-team"])
    #expect(registry.accounts[1].members.map(\.machineID) == ["d-studio", "d-laptop"])
    #expect(registry.suggestions.isEmpty)
  }

  @Test func keepingSeparateDropsOnlyTheSuggestion() async throws {
    let fake = fake()
    try await fake.separateSyncedAgentAccounts(firstID: "sa-team-laptop", secondID: "sa-team")
    #expect(fake.world.syncedAccounts?.suggestions.isEmpty == true)
    #expect(fake.world.syncedAccounts?.accounts.count == 3)
  }

  /// The credential reaches the backend and goes no further: nothing records it.
  @Test func addingAnAccountNeverRecordsItsCredential() async throws {
    let fake = fake()
    try await fake.addAgentAccount(machineID: "d-studio", provider: "claude", label: "new", priority: 2, credential: Data("sk-secret".utf8))
    #expect(fake.world.agentAccounts["d-studio"]?.last?.label == "new")
    #expect(!fake.calls.joined().contains("sk-secret"))
  }

  @Test func aBackendWithoutARegistrySaysSo() async throws {
    var w = FakeBackend.World.preview
    w.syncedAccounts = nil
    await #expect(throws: BackendError.self) { try await FakeBackend(w).syncedAgentAccounts() }
    await #expect(throws: BackendError.self) { try await UnconfiguredBackend().syncedAgentAccounts() }
  }

  @Test func theCloudReviewsTheAccountAsItNowStandsOrSaysItIsGone() throws {
    let registry = FakeBackend.World.preview.syncedAccounts!
    #expect(try CloudBackend.current("sa-work", in: registry).id == "sa-work")
    #expect(throws: BackendError.self) { try CloudBackend.current("gone", in: registry) }
  }
}
