import AppKit
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  @MainActor
  @Suite struct LastMessageStaysTests {
    @Test func theLastMessageStaysOverTheReplyBoxAsAQuoteMakesItGrow() async throws {
      var world = FakeBackend.World.preview
      let said = (10..<60).map { ChatMessage(id: $0, role: $0 % 2 == 0 ? .user : .assistant, text: "Message \($0) says something on a line of its own.") }
      world.transcripts["c-q1"]?.messages.insert(contentsOf: said, at: 0)
      // Tall enough for the box to grow by all the lines under the open question: the two take no
      // more than half the page while the conversation can use the rest.
      try await SessionPageHost.open("s-question", height: 1000, world: world, { ChatsView(session: $0, model: $1) }) { page in
        let root = try #require(page.window.contentView)
        let scroller = try #require(LongChatScrollTests.transcriptScroller(in: root))
        // The page's length is partly estimated and moves by itself, so its foot is told by where the view ends.
        @MainActor func settled() async throws -> (foot: CGFloat, height: CGFloat) {
          try await Task.sleep(for: .milliseconds(600))
          return (scroller.documentVisibleRect.maxY, scroller.documentVisibleRect.height)
        }
        let before = try await settled()
        page.model.replyDrafts["c-q1"] = (0..<9).map { "> quoted line \($0)" }.joined(separator: "\n") + "\n\n"
        let grown = try await settled()
        #expect(grown.height < before.height - 100 && abs(grown.foot - before.foot) < 2)

        page.model.replyDrafts["c-q1"] = nil
        let after = try await settled()
        #expect(after.height == before.height && abs(after.foot - before.foot) < 2)
      }
    }
  }
}
