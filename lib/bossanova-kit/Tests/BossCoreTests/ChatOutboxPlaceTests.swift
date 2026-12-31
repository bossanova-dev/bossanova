import Foundation
import Testing

@testable import BossCore

/// Twin of services/web/src/features/chat/lib/replyPlace.test.ts.
@Suite struct ChatOutboxPlaceTests {
  func said(_ role: ChatMessage.Role, _ text: String, _ minute: Int) -> ChatMessage {
    ChatMessage(id: minute, role: role, text: text, timestamp: "2026-12-28T10:0\(minute):00.000Z")
  }

  var before: [ChatMessage] { [said(.user, "first", 0), said(.assistant, "on it", 1)] }

  func sent(_ text: String) -> OutboxEntry {
    let entry = OutboxEntry(text: text, hasFiles: false, messages: before)
    return ChatOutbox.sent([entry], entry: entry.id)[0]
  }

  /// The conversation as drawn: its rows' words, with each reply still waiting in brackets.
  func drawn(_ outbox: [OutboxEntry], _ messages: [ChatMessage]) -> [String] {
    let blocks = TranscriptFolding.blocks(messages, role: .person)
    let placed = ChatOutbox.placed(ChatOutbox.reconcile(outbox, with: messages), among: blocks)
    return blocks.flatMap { block -> [String] in
      let words =
        switch block {
        case .user(_, let text), .prose(_, let text, _): text
        default: block.id
        }
      return (placed.above[block.id] ?? []).map { "[\($0.text)]" } + [words]
    } + placed.atEnd.map { "[\($0.text)]" }
  }

  @Test("A reply recorded in other words goes above what is said after it @chat.AC556501")
  func aLostReplyIsOvertaken() {
    let more = before + [said(.assistant, "still on it", 2)]
    #expect(drawn([sent("lost")], more).last == "[lost]", "nothing was said after it yet")
    #expect(drawn([sent("lost")], more + [said(.user, "next", 3)]).suffix(2) == ["[lost]", "next"])
  }

  @Test func aReplyStaysAfterTheOneSentJustBeforeIt() {
    #expect(drawn([sent("one"), sent("two")], before + [said(.user, "one", 2)]).suffix(2) == ["one", "[two]"])
  }

  @Test func aReplyNotYetTypedStaysAtTheEnd() {
    let sending = OutboxEntry(text: "sending", hasFiles: false, messages: before)
    #expect(drawn([sending], before + [said(.user, "next", 3)]).last == "[sending]")
  }

  @Test("A long message's first path still in quotes is its reply, and its file @chat.AC556502")
  func aQuotedPathIsRead() {
    let turn = "'/tmp/bossd-chat-uploads-502/upload-1.csv' /tmp/bossd-chat-uploads-502/upload-2.md research:\n\nposts"
    #expect(RecordedFiles.isTurn(turn, words: "research:\nposts", names: ["posts.csv", "report.md"]))
    #expect(RecordedFiles(turn).files.map(\.name) == ["upload-1.csv", "upload-2.md"])
  }
}
