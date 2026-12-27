import BossCore
import Foundation
import Testing

@testable import BossUI

@MainActor
@Suite struct LookedAtTests {
  @Test func aSessionIsNewUntilItIsLookedAtAndNothingIsOnTheFirstDay() throws {
    let defaults = try #require(UserDefaults(suiteName: "looks-\(UUID().uuidString)"))
    let looks = LookedAt(defaults)
    let old = Session(id: "old", title: "Old", updatedAt: Date(timeIntervalSinceNow: -60))
    var changed = Session(id: "a", title: "A", updatedAt: Date(timeIntervalSinceNow: 60))
    #expect(!looks.hasNews(old), "from before this Mac kept count")
    #expect(looks.hasNews(changed))

    looks.look("a", Date(timeIntervalSinceNow: 61))
    #expect(!looks.hasNews(changed))
    #expect(!LookedAt(defaults).hasNews(changed), "kept over a relaunch")

    changed.agentActiveAt = Date(timeIntervalSinceNow: 120)
    #expect(looks.hasNews(changed))
    changed.hasActiveChat = true
    #expect(!looks.hasNews(changed), "still working")
  }

  @Test func theLineStandsOverTheFirstThingTheAgentSaidSince() {
    func said(_ id: Int, _ role: ChatMessage.Role, _ time: String) -> ChatMessage {
      ChatMessage(id: id, role: role, text: "\(id)", timestamp: "2026-01-02T\(time):00Z")
    }
    let blocks = TranscriptFolding.blocks(
      [said(0, .user, "09:00"), said(1, .assistant, "09:01"), said(2, .user, "10:00"), said(3, .assistant, "10:01")], role: .person)
    let since = TranscriptFolding.time("2026-01-02T09:30:00Z")
    #expect(TranscriptFolding.firstNew(blocks, since: since) == "prose-2026-01-02T10:01:00Z")
    #expect(TranscriptFolding.firstNew(blocks, since: nil) == nil)
  }
}
