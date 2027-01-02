import AppKit
import BossClient
import BossCore
import SwiftUI
import Testing

@testable import BossApp
@testable import BossUI

extension KeyboardFocusTests {
  /// A coordinator's chat: two questions of the person's far apart, and a stretch between agents at
  /// its end.
  @MainActor
  @Suite struct AgentMessagesTests {
    static func at(_ minute: Int) -> String { Date(timeIntervalSince1970: 1_798_000_000 + Double(minute) * 60).ISO8601Format() }

    static func world() -> FakeBackend.World {
      var messages: [ChatMessage] = []
      func add(_ role: ChatMessage.Role, _ text: String) {
        messages.append(ChatMessage(id: messages.count, role: role, text: text, timestamp: at(messages.count), kind: "text"))
      }
      add(.user, "First question")
      for n in 0..<100 { add(.assistant, "Answer \(n). " + String(repeating: "More about it. ", count: 20)) }
      add(.user, "Second question")
      add(.assistant, "The second answer.")
      messages.append(
        ChatMessage(
          id: messages.count, role: .assistant, text: "", timestamp: at(messages.count), kind: "agents",
          agentTurns: AgentTurns(id: "stretch", messageCount: 30, senderCount: 3, endedAt: at(200), lastText: "All merged.")))
      var world = FakeBackend.World.preview
      world.transcripts["c-w1"] = Transcript(messages: messages)
      world.agentTurns["stretch"] = (0..<30).flatMap { n in
        [
          ChatMessage(
            id: n * 2, role: .user, text: "Report \(n)", timestamp: at(110 + n), kind: "text", sender: ChatSender(name: "Builder \(n % 3)")),
          ChatMessage(id: n * 2 + 1, role: .assistant, text: "Noted \(n).", timestamp: at(110 + n), kind: "text"),
        ]
      }
      // Longer than the page takes to settle, as from a computer far away.
      world.agentTurnsTake = .milliseconds(500)
      world.chats["s-working"]?[0].status = .idle
      return world
    }

    @Test("The page is held until an opened row is read, and follows its end again once it is closed")
    func theRowsHoldThePage() async throws {
      var (isAway, isShort) = (false, false)
      let rows = RowResizing()
      rows.watch(isAway: Binding(get: { isAway }, set: { isAway = $0 })) { isShort }
      rows.willResize(isReading: true)
      try await Task.sleep(for: .milliseconds(250))
      #expect(isAway, "still reading")
      isShort = true
      rows.didRead()
      try await Task.sleep(for: .milliseconds(250))
      #expect(isAway, "what was read goes past the end")
      isShort = false
      rows.willResize()
      try await Task.sleep(for: .milliseconds(250))
      #expect(!isAway, "closed, the end shows again")
    }

    @Test("A box of messages between agents opens in place, and the jump buttons go over it @chat.AC572501 @chat.AC572502")
    func theBoxOpensInPlaceAndTheJumpsPassIt() async throws {
      try await SessionPageHost.open("s-working", width: 1400, height: 900, world: Self.world(), { ChatsView(session: $0, model: $1) }) { page in
        try await Task.sleep(for: .seconds(1))
        let root = try #require(page.window.contentView)
        let scroller = try #require(LongChatScrollTests.transcriptScroller(in: root))
        let document = try #require(scroller.documentView)
        @MainActor func toEnd() -> CGFloat { document.frame.height - scroller.documentVisibleRect.maxY }
        #expect(toEnd() < 40, "the chat opens at its end")

        let (opened, top) = (document.frame.height, scroller.contentView.bounds.minY)
        #expect(try await page.pressButton("30 messages from 3 other agents"))
        for _ in 0..<100 where document.frame.height < opened + 1000 { try await Task.sleep(for: .milliseconds(20)) }
        try await Task.sleep(for: .milliseconds(300))
        #expect(document.frame.height > opened + 1000, "what is inside shows")
        #expect(abs(scroller.contentView.bounds.minY - top) < 2, "the box stays where it was pressed")

        // From the end, over the opened box to the second question, then to the first, which was not drawn yet.
        scroller.contentView.scroll(to: NSPoint(x: 0, y: document.frame.height - scroller.contentView.bounds.height))
        scroller.reflectScrolledClipView(scroller.contentView)
        try await Task.sleep(for: .milliseconds(100))
        #expect(try await page.pressButton("Your message before this one"))
        try await Task.sleep(for: .milliseconds(400))
        let second = scroller.contentView.bounds.minY
        #expect(abs(second - top) < scroller.contentView.bounds.height && toEnd() > 1000, "the second question: \(Int(second)), the box at \(Int(top))")
        #expect(try await page.pressButton("Your message before this one"))
        for _ in 0..<100 where scroller.contentView.bounds.minY > 40 { try await Task.sleep(for: .milliseconds(20)) }
        #expect(scroller.contentView.bounds.minY < 40, "the first question: \(Int(scroller.contentView.bounds.minY))")
        #expect(document.frame.height > opened * 2, "all between is drawn")

        #expect(try await page.pressButton("Your next message"))
        #expect(try await page.pressButton("Your next message"))
        for _ in 0..<100 where toEnd() > 40 { try await Task.sleep(for: .milliseconds(20)) }
        #expect(toEnd() < 40, "after the last one comes the end: \(Int(toEnd())) points to it")
      }
    }
  }
}
