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
}

