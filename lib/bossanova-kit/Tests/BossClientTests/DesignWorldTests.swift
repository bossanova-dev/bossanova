import BossCore
import Foundation
import Testing

@testable import BossClient

@Suite struct DesignWorldTests {
  /// The recorded responses, read as plain JSON to count what the Mac should have decoded.
  func raw() throws -> [String: Any] {
    let url = try #require(DesignWorld.resourceURL)
    return try #require(try JSONSerialization.jsonObject(with: Data(contentsOf: url)) as? [String: Any])
  }

  @Test func everyRecordedSessionChatAndTranscriptDecodes() throws {
    let raw = try raw()
    let world = FakeBackend.design.world
    let sessions = ((raw["sessions"] as? [String: Any])?["sessions"] as? [Any])?.count ?? 0
    #expect(sessions > 0)
    #expect(world.sessions.count + world.archivedSessions.count == sessions)
    // The archived ones wait in the Trash, so its screen has rows.
    #expect(!world.archivedSessions.isEmpty)
    #expect(world.sessions.allSatisfy { $0.archivedAt == nil })
    #expect(world.machines.count == (((raw["daemons"] as? [String: Any])?["daemons"] as? [Any])?.count ?? 0))
    #expect(world.repositories.count == (((raw["repos"] as? [String: Any])?["repos"] as? [Any])?.count ?? 0))
    #expect(world.chats.count == (raw["chats"] as? [String: Any])?.count)
    #expect(world.transcripts.count == (raw["transcripts"] as? [String: Any])?.count)
    #expect(world.sessions.allSatisfy { !$0.title.isEmpty || !$0.id.isEmpty })
  }

  @Test func theClockIsTheOneTheWebFreezesItsPageAt() throws {
    let recorded = try #require(try raw()["now"] as? String)
    #expect(FakeBackend.designNow == DesignWorld.date(recorded))
    #expect(FakeBackend.designNow != FakeBackend.previewNow)
  }

  /// The design world draws the web fixture's invited member, quota and custom schedules.
  @Test func theOrganizationPagesDrawTheFixturesMembersQuotaAndSchedules() throws {
    let w = FakeBackend.design.world
    let org = try #require(w.organizations.first?.id)
    #expect(w.members[org]?.contains { $0.isRevocable } == true)
    #expect(w.noteQuotas[org]?.hourlyLimit ?? 0 > 0)
    #expect(w.jobs.contains { ScheduleDescription.describe($0.schedule) == "every 2 hours" })
  }

  /// The Agent accounts page draws the fixture's four accounts on its first daemon, each in the
  /// web's words, and the fixture's registry, which syncs none of them.
  @Test func theAccountsPageDrawsTheFixturesAccountsAndRegistry() throws {
    let w = FakeBackend.design.world
    let delta = try #require(w.machines.first { $0.isOnline })
    let rows = (w.agentAccounts[delta.id] ?? []).map { AccountRow(account: $0, machineID: delta.id, machineName: delta.hostname) }
    let display = AccountDisplayRow.merge(rows, registry: try #require(w.syncedAccounts))
    #expect(display.map(\.title) == ["work@anthropic.com · max", "personal · pro", "ops@anthropic.com · Claude", "saturated@anthropic.com · max"])
    #expect(display.map { $0.status(now: FakeBackend.designNow).text.prefix(7) } == ["Active", "Failed", "Unverif", "Rate li"])
    #expect(AccountGroups(display).synced.isEmpty)
  }

  /// The fixture registers no browser, as the web's page shows only its own unpaired one; this
  /// Mac's daemon can approve, with none waiting.
  @Test func theSecurityPageShowsThisMacReadyWithNoBrowserWaiting() async throws {
    let fake = FakeBackend.designed()
    #expect(fake.world.viewerDevices == [])
    #expect(try await fake.viewerDeviceStatus().isAvailable)
    #expect(try await ViewerDeviceActions.list(on: fake, account: fake).isEmpty)
  }
}
