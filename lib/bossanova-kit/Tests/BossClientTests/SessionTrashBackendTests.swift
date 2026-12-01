import BossCore
import Foundation
import Testing

@testable import BossClient

@Suite struct SessionTrashBackendTests {
  func world() -> FakeBackend.World {
    var w = FakeBackend.World()
    w.machines = [Machine(id: "own-mac", hostname: "own-mac", isOnline: true)]
    w.sessions = [Session(id: "live", title: "Live work", daemonID: "own-mac")]
    w.archivedSessions = [
      Session(id: "old", title: "Old work", daemonID: "own-mac", archivedAt: Date(timeIntervalSinceNow: -7200)),
      Session(id: "theirs", title: "Teammate work", daemonID: "teammate-mac", archivedAt: Date(timeIntervalSinceNow: -3600)),
    ]
    return w
  }

  @Test func anArchivedSessionLeavesTheListForTheTrashAndRestoresBackToIt() async throws {
    let fake = FakeBackend(world())
    try await fake.archiveSession(id: "live")
    #expect(try await fake.sessions().sessions.isEmpty)
    #expect(try await fake.trashedSessions().sessions.map(\.id) == ["live", "old"])

    let restored = try await fake.restoreSession(id: "live")
    #expect(restored.session.archivedAt == nil)
    #expect(try await fake.sessions().sessions.map(\.id) == ["live"])
    #expect(try await fake.trashedSessions().sessions.map(\.id) == ["old"])
  }

  @Test func deletingAndEmptyingReachOnlyTheCallersOwnMachines() async throws {
    let fake = FakeBackend(world())
    try await fake.deleteSession(id: "old")
    #expect(try await fake.trashedSessions().sessions.isEmpty)

    let other = FakeBackend(world())
    #expect(try await other.emptyTrash() == 1)
    #expect(other.world.archivedSessions.map(\.id) == ["theirs"])
  }
}
