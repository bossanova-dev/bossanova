import Foundation
import Testing

@testable import BossCore

@Suite struct ProofRepliesTests {
  @Test func theMessageIsTheWebsByteForByte() throws {
    // Fixtures/proof-reply.txt is the web's composeMessage output for these same inputs.
    let url = try #require(Bundle.module.url(forResource: "proof-reply", withExtension: "txt", subdirectory: "Fixtures"))
    let expected = try String(contentsOf: url, encoding: .utf8)
    let message = ProofReply.compose(
      quotes: [
        ProofQuote(id: "q1", text: "Line one\nwith </proof-quote-0a1b2c3d> inside", anchor: "Tests", flagged: true, reply: " Why skip this? "),
        ProofQuote(id: "q2", text: "unreplied", anchor: "Review page", reply: "  "),
      ],
      comments: " Also rename it. ", prNumber: 42, headSHA: "abcdef1234567890", nonce: "0a1b2c3d")
    #expect(message == expected)
  }

  @Test func onlyCommentsSendWhenNoQuoteHasAReply() {
    let q = ProofQuote(id: "q", text: "t", anchor: "a")
    #expect(ProofReply.compose(quotes: [q], comments: " ok ", prNumber: 1, headSHA: "", nonce: "00000000") == "ok")
    #expect(ProofReply.compose(quotes: [q], comments: "", prNumber: 1, headSHA: "", nonce: "00000000") == "")
  }

  @Test func everyDeviceRepliesInTheSameChat() {
    // The web's proofChatId for the same session and proof key.
    #expect(ProofReply.chatID(sessionID: "s-123", proofKey: "abcdef1234567") == "1d8a3335-c8c7-5822-8221-461fef69a65a")
  }

  @Test func onlyWellFormedMessagesAreTaken() {
    #expect(ProofFrameMessage.parse(["type": "proof:quote:ready", "v": 1]) == .ready)
    #expect(ProofFrameMessage.parse(["type": "proof:quote:ready", "v": 2]) == nil)
    #expect(ProofFrameMessage.parse(["type": "proof:quote:open", "v": 1, "id": "a b"]) == nil)
    #expect(ProofFrameMessage.parse(["type": "proof:quote", "v": 1, "id": "q1", "text": "   "]) == nil)
    #expect(ProofFrameMessage.parse("proof:quote:ready") == nil)
    #expect(ProofFrameMessage.parse(["type": "proof:quote", "v": 1, "id": String(repeating: "x", count: 33), "text": "t"]) == nil)
  }

  @Test func hiddenCharactersAndMarkupAreFlagged() throws {
    let raw = "Ship\u{200B} it\r\nnow \t\n<b>"
    guard case .quote(let q)? = ProofFrameMessage.parse(["type": "proof:quote", "v": 1, "id": "q1", "text": raw, "anchor": "  Plan\n step "]) else {
      Issue.record("not a quote")
      return
    }
    #expect(q.text == "Ship it\nnow\n<b>")
    #expect(q.anchor == "Plan step")
    #expect(q.flagged)
    guard case .quote(let plain)? = ProofFrameMessage.parse(["type": "proof:quote", "v": 1, "id": "q2", "text": "fine"]) else {
      Issue.record("not a quote")
      return
    }
    #expect(!plain.flagged && plain.anchor == "Review page")
  }

  @Test func anEmptyReplyBoxClosesWhenAnotherOpensAndSentQuotesKeepTheirMarks() {
    var d = ReplyDraft()
    d.highlight(ProofQuote(id: "a", text: "A", anchor: "x"))
    d.highlight(ProofQuote(id: "b", text: "B", anchor: "x"))
    #expect(d.quotes.map(\.id) == ["b"] && d.active == "b")
    d.setReply("b", "fix it")
    d.highlight(ProofQuote(id: "c", text: "C", anchor: "x"))
    #expect(d.quotes.map(\.id) == ["b", "c"])
    let carried = d.replied
    d.setReply("c", "and this")
    d.markSent(carried)
    #expect(d.quotes.map(\.id) == ["c"] && d.sent == ["b"])
    #expect(d.marks == [.init(id: "b", n: nil, state: "sent"), .init(id: "c", n: 1, state: "active")])
    d.markReturned(carried)
    #expect(d.quotes.map(\.id) == ["b", "c"] && d.sent.isEmpty)
  }

  @Test func theSendButtonNamesWhatItSends() {
    #expect(ProofReply.sendLabel(replied: 0, comment: false) == nil)
    #expect(ProofReply.sendLabel(replied: 0, comment: true) == "Send comment")
    #expect(ProofReply.sendLabel(replied: 1, comment: false) == "Send 1 reply")
    #expect(ProofReply.sendLabel(replied: 3, comment: true) == "Send 3 replies and a comment")
    #expect(ProofReply.sendLabel(replied: 0, comment: false, files: 2) == "Send 2 files")
    #expect(ProofReply.sendLabel(replied: 1, comment: true, files: 1) == "Send 1 reply, a comment and 1 file")
  }

  /// Twin of services/web/src/features/sessions/lib/proofReplies.test.ts (quotePreview).
  @Test func aLongQuoteShowsItsStartAndEndAroundACount() {
    let lines = (1...12).map { "line \($0)" }.joined(separator: "\n")
    #expect(ProofReply.preview(lines) == QuotePreview(head: "line 1\nline 2\nline 3", tail: "line 11\nline 12", hidden: "7 lines"))
    #expect(
      ProofReply.preview(String(repeating: "x", count: 1000))
        == QuotePreview(head: String(repeating: "x", count: 300), tail: String(repeating: "x", count: 160), hidden: "540 characters"))
    #expect(ProofReply.preview("one\ntwo\nthree") == nil)
    #expect(ProofReply.preview(String(repeating: "y", count: 700)) == nil)
  }
}
