import Foundation
import Testing

@testable import BossCore

@Suite struct ChatOutboxTests {
  func user(_ id: Int, _ text: String) -> ChatMessage { ChatMessage(id: id, role: .user, text: text) }
  func agent(_ id: Int, _ text: String) -> ChatMessage { ChatMessage(id: id, role: .assistant, text: text) }

  @Test func aReplyWaitsUntilTheTranscriptShowsItsTurn() {
    let before = [user(0, "hi"), agent(1, "hello")]
    let outbox = [OutboxEntry(text: "progress?", hasFiles: false, messages: before)]

    #expect(ChatOutbox.reconcile(outbox, with: before) == outbox, "the agent has not recorded it yet")
    #expect(ChatOutbox.reconcile(outbox, with: before + [user(2, " progress? ")]).isEmpty)
  }

  @Test func theSameWordsSentTwiceEachWaitForTheirOwnTurn() {
    let before = [user(0, "ok"), agent(1, "done")]
    let first = OutboxEntry(text: "ok", hasFiles: false, messages: before)
    let second = OutboxEntry(text: "ok", hasFiles: false, messages: before)
    #expect(first.seen == 1, "the earlier ok was already there")

    let one = ChatOutbox.reconcile([first, second], with: before + [user(2, "ok")])
    #expect(one.map(\.id) == [second.id], "the oldest takes the new turn")
    #expect(ChatOutbox.reconcile(one, with: before + [user(2, "ok")]) == one, "reconciling again changes nothing")
    #expect(ChatOutbox.reconcile(one, with: before + [user(2, "ok"), user(3, "ok")]).isEmpty)
  }

  @Test func aReplyWithFilesMatchesATurnEndingInItsWords() {
    let outbox = [OutboxEntry(text: "see this", hasFiles: true, messages: [])]

    #expect(ChatOutbox.reconcile(outbox, with: [agent(0, "see this")]) == outbox, "only the person's turns count")
    #expect(ChatOutbox.reconcile(outbox, with: [user(0, "/tmp/a.png\nsee this")]).isEmpty)
  }
}
